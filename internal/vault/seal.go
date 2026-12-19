package vault

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// The vault file is one JSON object: the parameters of the key
// derivation, a nonce, and the entries as AES-256-GCM ciphertext. The
// key comes from ASSISTANTS_VAULT_KEY through PBKDF2, so that a short
// key of the operator's choosing is not the AES key itself; the salt is
// made once and kept, a nonce is made for every write.
type sealed struct {
	Version    int    `json:"v"`
	KDF        string `json:"kdf"`
	Iterations int    `json:"iterations"`
	Salt       []byte `json:"salt"`
	Nonce      []byte `json:"nonce"`
	Data       []byte `json:"data"`
}

const (
	kdfName = "pbkdf2-sha256"
	// sealContext is authenticated with every vault: a ciphertext of
	// something else under the same key does not open as a vault.
	sealContext = "assistants-vault-v1"
)

// kdfIterations is paid once per server start (the derived key is
// kept), so it can be what a password hash would use. A variable for
// the tests, which open many vaults.
var kdfIterations = 600_000

// sealer encrypts with one derived key.
type sealer struct {
	aead       cipher.AEAD
	salt       []byte
	iterations int
}

// newSealer derives the key. salt nil makes a new one (a new vault).
func newSealer(key string, salt []byte) (*sealer, error) {
	return deriveSealer(key, salt, kdfIterations)
}

func deriveSealer(key string, salt []byte, iterations int) (*sealer, error) {
	if salt == nil {
		salt = make([]byte, 16)
		if _, err := rand.Read(salt); err != nil {
			return nil, err
		}
	}
	raw, err := pbkdf2.Key(sha256.New, key, salt, iterations, 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &sealer{aead: aead, salt: salt, iterations: iterations}, nil
}

// seal encrypts the entries into the file's bytes.
func (s *sealer) seal(entries []entry) ([]byte, error) {
	plain, err := json.Marshal(entries)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	out := sealed{Version: 1, KDF: kdfName, Iterations: s.iterations, Salt: s.salt, Nonce: nonce,
		Data: s.aead.Seal(nil, nonce, plain, []byte(sealContext))}
	return json.Marshal(out)
}

// unseal opens a vault file. A wrong key and a changed file fail the
// same way: GCM's check says only that the two do not fit.
func unseal(key string, data []byte) (*sealer, []entry, error) {
	var in sealed
	if err := json.Unmarshal(data, &in); err != nil {
		return nil, nil, errors.New("it is not a vault file")
	}
	if in.Version != 1 || in.KDF != kdfName || in.Iterations < 1000 || in.Iterations > 100_000_000 || len(in.Salt) < 8 {
		return nil, nil, errors.New("it is a vault file of a format this server does not read")
	}
	s, err := deriveSealer(key, in.Salt, in.Iterations)
	if err != nil {
		return nil, nil, err
	}
	if len(in.Nonce) != s.aead.NonceSize() {
		return nil, nil, errors.New("it is damaged")
	}
	plain, err := s.aead.Open(nil, in.Nonce, in.Data, []byte(sealContext))
	if err != nil {
		return nil, nil, errors.New("the key does not fit, or the file was changed")
	}
	var entries []entry
	if err := json.Unmarshal(plain, &entries); err != nil {
		return nil, nil, errors.New("its content is damaged")
	}
	return s, entries, nil
}

// localKey reads the key the server made for itself, making it at the
// first start. It lies on the same volume as the vault, so it guards
// only against somebody who gets the vault file without the key file.
func localKey(file string) (string, error) {
	if data, err := os.ReadFile(file); err == nil {
		if key := strings.TrimSpace(string(data)); len(key) >= 32 {
			return key, nil
		}
		return "", errors.New("the vault key file " + file + " is damaged: restore it, or set ASSISTANTS_VAULT_KEY")
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	key := base64.RawURLEncoding.EncodeToString(raw)
	// O_EXCL: two servers starting at once must not each make a key.
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	if _, err := f.WriteString(key + "\n"); err == nil {
		// On the disk before anybody is told the key exists: a short or
		// empty key file after a power loss would be read as damaged.
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(file)
		return "", err
	}
	syncDir(filepath.Dir(file))
	return key, nil
}

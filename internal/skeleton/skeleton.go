// Package skeleton copies the configuration baked into the image onto
// the config volume when the server starts.
//
// The pi configuration (models, extensions) belongs to the release and
// is replaced every time. Skills and prompt templates start as the
// shipped defaults but are the user's to edit, so an upgrade updates
// only the files the user has not touched and never removes one.
package skeleton

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// manifestName records the hash of every default as it was installed.
const manifestName = ".skeleton.json"

// Sync brings dst (the config volume) up to date with src (the image's
// baked configuration).
func Sync(src, dst string) error {
	if err := os.RemoveAll(filepath.Join(dst, "pi")); err != nil {
		return err
	}
	if err := copyTree(filepath.Join(src, "pi"), filepath.Join(dst, "pi"), nil); err != nil {
		return err
	}
	manifest := map[string]string{}
	if data, err := os.ReadFile(filepath.Join(dst, manifestName)); err == nil {
		_ = json.Unmarshal(data, &manifest)
	}
	for _, dir := range []string{"skills", "prompts"} {
		if err := os.MkdirAll(filepath.Join(dst, dir), 0o755); err != nil {
			return err
		}
		keep := func(rel string, baked []byte) bool {
			return keepUserFile(dst, filepath.Join(dir, rel), baked, manifest)
		}
		if err := copyTree(filepath.Join(src, dir), filepath.Join(dst, dir), keep); err != nil {
			return err
		}
	}
	data, _ := json.MarshalIndent(manifest, "", "  ")
	return os.WriteFile(filepath.Join(dst, manifestName), data, 0o644)
}

// keepUserFile decides whether a file stays as it is. It stays when
// the user changed it (its content differs from what the last sync
// installed) or deleted it. The manifest is updated for files that are
// (re)installed.
func keepUserFile(dst, rel string, baked []byte, manifest map[string]string) bool {
	current, err := os.ReadFile(filepath.Join(dst, rel))
	installed, known := manifest[rel]
	if err == nil && (!known || hash(current) != installed) {
		return true
	}
	if known && errors.Is(err, fs.ErrNotExist) {
		// Installed once and gone now: the user deleted it. It stays
		// deleted, or every restart would bring back a skill they
		// removed on purpose.
		return true
	}
	manifest[rel] = hash(baked)
	return false
}

func hash(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// copyTree copies src into dst. keep, when given, may veto a file.
func copyTree(src, dst string, keep func(rel string, data []byte) bool) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil // the image ships no defaults of this kind
			}
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if keep != nil && keep(rel, data) {
			return nil
		}
		// World-readable: the agent container reads these as another uid.
		return os.WriteFile(target, data, 0o644)
	})
}

package daemon

import (
	"crypto/x509"
	"encoding/pem"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"git.buetow.org/assistants/internal/api"
	"git.buetow.org/assistants/internal/journal"
)

func replicationServer(t *testing.T) *api.Server {
	t.Helper()
	dir := t.TempDir()
	j, err := journal.Open(filepath.Join(dir, "journal"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { j.Close() })
	fixture := httptest.NewTLSServer(nil)
	defer fixture.Close()
	key, err := x509.MarshalPKCS8PrivateKey(fixture.TLS.Certificates[0].PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	writePEM := func(name, kind string, data []byte) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: data}), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	cert := writePEM("cert.pem", "CERTIFICATE", fixture.Certificate().Raw)
	t.Setenv("ASSISTANTS_SYNC_CERT", cert)
	t.Setenv("ASSISTANTS_SYNC_KEY", writePEM("key.pem", "PRIVATE KEY", key))
	t.Setenv("ASSISTANTS_SYNC_CA", cert)
	t.Setenv("ASSISTANTS_SYNC_PEER_NAME", "coordinator.test")
	t.Setenv("ASSISTANTS_SYNC_LISTEN", "")
	t.Setenv("ASSISTANTS_SYNC_PEER", "")
	t.Setenv("ASSISTANTS_SYNC_MAIL", "")
	t.Setenv("ASSISTANTS_SYNC_FULL", "")
	t.Setenv("ASSISTANTS_SYNC_AUTO_MODEL", "")
	t.Setenv("ASSISTANTS_SYNC_REVIEW_MODEL", "")
	return &api.Server{Journal: j}
}

func TestReplicationListenerIsPassive(t *testing.T) {
	s := replicationServer(t)
	t.Setenv("ASSISTANTS_SYNC_LISTEN", "127.0.0.1:0")
	stop, err := startReplication(t.Context(), s, make(chan error, 1))
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	if !s.Passive {
		t.Fatal("listener would start a second scheduler")
	}
}

func TestReplicationCoordinator(t *testing.T) {
	s := replicationServer(t)
	t.Setenv("ASSISTANTS_SYNC_PEER", "https://127.0.0.1:1")
	stop, err := startReplication(t.Context(), s, make(chan error, 1))
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	if s.Passive || s.Sync == nil || s.Sync.Local == nil || s.Sync.Remote == nil {
		t.Fatal("coordinator must retain scheduling and connect both replicas")
	}
}

func TestReplicationRejectsBothRoles(t *testing.T) {
	s := replicationServer(t)
	t.Setenv("ASSISTANTS_SYNC_LISTEN", "127.0.0.1:0")
	t.Setenv("ASSISTANTS_SYNC_PEER", "https://127.0.0.1:1")
	stop, err := startReplication(t.Context(), s, make(chan error, 1))
	if err == nil {
		stop()
		t.Fatal("accepted both sync roles")
	}
}

func TestPrivateJournal(t *testing.T) {
	base := t.TempDir()
	shared := filepath.Join(base, "home")
	if err := os.Mkdir(shared, 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(base, "alias")
	if err := os.Symlink(shared, alias); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{base, shared, filepath.Join(shared, "nested"), filepath.Join(alias, "journal")} {
		if privateJournal(dir, shared) == nil {
			t.Fatal(dir)
		}
	}
	if err := privateJournal(filepath.Join(base, "journal"), shared); err != nil {
		t.Fatal(err)
	}
}

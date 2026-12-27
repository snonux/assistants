package daemon

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"git.buetow.org/assistants/internal/api"
	"git.buetow.org/assistants/internal/replica"
)

// The coordinator is the sole scheduler. Losing a connection never promotes
// a peer. Both sides can continue ordinary interactive conversations.
func startReplication(ctx context.Context, s *api.Server, errc chan<- error) (func(), error) {
	listen, peer := os.Getenv("ASSISTANTS_SYNC_LISTEN"), os.Getenv("ASSISTANTS_SYNC_PEER")
	relay := os.Getenv("ASSISTANTS_SYNC_MAIL") == "1"
	hasBridge := os.Getenv("ASSISTANTS_MAIL_CONFIG") != ""
	if relay && (os.Getenv("ASSISTANTS_SYNC_FULL") != "1" || hasBridge != (peer != "") || listen == "" && peer == "") {
		return nil, errors.New("mail relay requires full sync and mail configured only on the coordinator")
	}
	if listen == "" && peer == "" {
		return func() {}, nil
	}
	if listen != "" && peer != "" || s.Journal == nil {
		return nil, errors.New("sync requires a private journal and exactly one role")
	}
	tlsConfig, err := replica.TLS(os.Getenv("ASSISTANTS_SYNC_CERT"), os.Getenv("ASSISTANTS_SYNC_KEY"), os.Getenv("ASSISTANTS_SYNC_CA"), os.Getenv("ASSISTANTS_SYNC_PEER_NAME"))
	if err != nil {
		return nil, err
	}
	s.FullSync = os.Getenv("ASSISTANTS_SYNC_FULL") == "1"
	if s.FullSync && (s.Vault == nil || os.Getenv("ASSISTANTS_VAULT_KEY") == "") {
		return nil, errors.New("full sync requires an explicit shared vault key and browser vault")
	}
	if s.FullSync {
		if s.Shares != nil {
			s.Shares.EnableReplication()
		}
		if err := s.UsageProxy.EnablePeerUsage(); err != nil {
			return nil, err
		}
	}
	node, err := replica.New(s.Journal, api.ReplicaFiles{Server: s})
	if err != nil {
		return nil, err
	}
	endpoint := replicaEndpoint{node: node, tlsConfig: tlsConfig, relay: relay}
	if listen != "" {
		return endpoint.listen(ctx, s, listen, errc)
	}
	return endpoint.coordinate(ctx, s, peer)
}

type replicaEndpoint struct {
	node      *replica.Node
	tlsConfig *tls.Config
	relay     bool
}

func (e replicaEndpoint) listen(ctx context.Context, s *api.Server, addr string, errc chan<- error) (func(), error) {
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	s.Passive = true
	if s.FullSync {
		e.node.Schedules = replica.NewRelay()
		s.ScheduleRelay = e.node.Schedules.CallRaw
	}
	if e.relay {
		e.node.Mail = replica.NewRelay()
		s.MailRelay = e.node.Mail
	}
	server := &http.Server{
		Handler: e.node.Handler(s.Ready), TLSConfig: e.tlsConfig,
		ReadTimeout: 2 * time.Minute, WriteTimeout: 3 * time.Minute, IdleTimeout: 90 * time.Second,
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	go func() {
		if err := server.ServeTLS(l, "", ""); !errors.Is(err, http.ErrServerClosed) {
			errc <- err
		}
	}()
	return func() {
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdown)
	}, nil
}

func (e replicaEndpoint) coordinate(ctx context.Context, s *api.Server, peer string) (func(), error) {
	remote, err := replica.Connect(peer, s.Journal.Origin, e.tlsConfig)
	if err != nil {
		return nil, err
	}
	s.Sync = &replica.Sync{Local: e.node, Remote: remote}
	if model := os.Getenv("ASSISTANTS_SYNC_AUTO_MODEL"); model != "" {
		if s.DirectKey == "" || os.Getenv("ASSISTANTS_SYNC_REVIEW_MODEL") != "" {
			return nil, errors.New("automatic sync requires an OpenRouter key and no draft reviewer")
		}
		s.Sync.Auto = replica.AutoResolver(s.DirectKey, model)
	} else if model := os.Getenv("ASSISTANTS_SYNC_REVIEW_MODEL"); model != "" {
		if s.DirectKey == "" {
			return nil, errors.New("sync review requires an OpenRouter key")
		}
		s.Sync.Review = replica.Reviewer(s.DirectKey, model)
	}
	if s.FullSync {
		go remote.ServeSchedules(ctx, s.CoordinateSchedule)
	}
	if e.relay {
		go remote.ServeMail(ctx, coordinatorMail(s))
	}
	return syncLoop(ctx, s), nil
}

func syncLoop(parent context.Context, s *api.Server) func() {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		timer := time.NewTimer(time.Second)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				if s.Ready() {
					_ = s.Sync.Run(ctx)
				}
				timer.Reset(time.Minute)
			}
		}
	}()
	return func() { cancel(); <-done }
}

// The journal can contain both versions of a private document. Require a
// separate server-only mount, even if a shared directory happens to be 0700.
func privateJournal(dir string, shared ...string) error {
	if !filepath.IsAbs(dir) {
		return errors.New("journal path must be absolute")
	}
	dir = filepath.Clean(dir)
	for _, other := range shared {
		other, err := filepath.Abs(other)
		if err != nil {
			return err
		}
		if strings.HasPrefix(dir+"/", other+"/") || strings.HasPrefix(other+"/", dir+"/") || dir == "/" {
			return errors.New("journal path overlaps shared storage")
		}
	}
	for p := dir; p != "/"; p = filepath.Dir(p) {
		st, err := os.Lstat(p)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !st.IsDir() {
			return errors.New("invalid journal directory or symlink")
		}
	}
	return nil
}

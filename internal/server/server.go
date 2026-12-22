// Package server is the HILP Inbox server: the Agent API, the Client API,
// sign-in (OAuth 2.1 with PKCE), device keys, delivery policy and push.
package server

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jld2015/wavio/internal/model"
	"github.com/jld2015/wavio/internal/webpush"
)

// Config is how a server is set up; cmd/hilpd fills it from the environment.
type Config struct {
	// PublicURL is the server's own https origin, such as https://hilp.example.com.
	PublicURL string
	// Dev allows http:// client ids, redirect URIs and push URLs, and private
	// addresses, for local development and tests. Never in production.
	Dev bool
	// AllowPrivateNetworks lets the server reach push gateways and client
	// metadata on private addresses (a LAN deployment). Off by default.
	AllowPrivateNetworks bool
	// TickEvery is how often held Asks, reminders and expiry are checked.
	TickEvery time.Duration
	// Now replaces the clock in tests.
	Now func() time.Time
	// HTTPClient sends pushes and fetches client metadata; nil means a safe default.
	HTTPClient *http.Client
	Logger     *slog.Logger
}

// Server holds the database and the in-memory parts (wake-ups, login throttle).
type Server struct {
	cfg      Config
	db       *sql.DB
	log      *slog.Logger
	formKey  []byte
	waiters  *notifier
	http     *http.Client
	meta     *metadataCache
	throttle *throttle
	pwSlots  chan struct{}
	pushWG   sync.WaitGroup
	vapid    *webpush.VAPID
}

// New makes a Server on an open database.
func New(db *sql.DB, cfg Config) (*Server, error) {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.TickEvery == 0 {
		cfg.TickEvery = 15 * time.Second
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	cfg.PublicURL = strings.TrimRight(cfg.PublicURL, "/")
	s := &Server{cfg: cfg, db: db, log: cfg.Logger, waiters: newNotifier(), throttle: newThrottle(), pwSlots: make(chan struct{}, passwordChecks)}
	s.http = cfg.HTTPClient
	if s.http == nil {
		s.http = safeHTTPClient(cfg.Dev || cfg.AllowPrivateNetworks)
	}
	s.meta = &metadataCache{entries: map[string]metaEntry{}}
	key, err := s.serverKey("form")
	if err != nil {
		return nil, err
	}
	s.formKey = key
	vk, err := s.serverKey("vapid")
	if err != nil {
		return nil, err
	}
	if s.vapid, err = webpush.LoadVAPID(vk); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Server) serverKey(name string) ([]byte, error) {
	var v []byte
	err := s.db.QueryRow(`SELECT value FROM server_keys WHERE name = ?`, name).Scan(&v)
	if err == nil {
		return v, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	v = make([]byte, 32)
	if name == "vapid" {
		k, err := webpush.NewVAPID()
		if err != nil {
			return nil, err
		}
		v = k.Bytes()
	} else {
		rand.Read(v)
	}
	if _, err := s.db.Exec(`INSERT OR IGNORE INTO server_keys VALUES (?, ?)`, name, v); err != nil {
		return nil, err
	}
	return s.serverKey(name)
}

func (s *Server) now() time.Time { return s.cfg.Now().UTC() }

// Run checks held Asks, reminders and expiry until ctx ends.
func (s *Server) Run(ctx context.Context) {
	t := time.NewTicker(s.cfg.TickEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := s.Tick(ctx); err != nil {
				s.log.Error("tick", "err", err)
			}
		}
	}
}

// WaitPushes waits for pushes in flight (tests use it).
func (s *Server) WaitPushes() { s.pushWG.Wait() }

// Handler returns the HTTP routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/hilp", s.handleDiscovery)
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", s.handleASMetadata)
	mux.HandleFunc("GET /app/client.json", s.handlePWAMetadata)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := s.db.PingContext(r.Context()); err != nil {
			problem(w, 503, "unavailable", "database unavailable")
			return
		}
		w.Write([]byte("ok\n"))
	})

	// Sign-in.
	mux.HandleFunc("GET /oauth/authorize", s.handleAuthorize)
	mux.HandleFunc("POST /oauth/authorize", s.handleAuthorizePost)
	mux.HandleFunc("POST /oauth/token", s.handleToken)
	mux.HandleFunc("POST /oauth/passkey/options", s.handlePasskeyOptions)
	mux.HandleFunc("POST /oauth/revoke", s.handleRevoke)

	// One-time setup links (hilpd setup-link): set a password from a phone.
	mux.HandleFunc("GET /setup/{token}", s.handleSetup)
	mux.HandleFunc("POST /setup/{token}", s.handleSetupPost)

	// Agent API.
	a := func(h agentHandler) http.Handler { return s.versioned(s.agentAuth(h)) }
	mux.Handle("GET /agent/v1/me", a(s.agentMe))
	mux.Handle("PUT /agent/v1/asks/{id}", a(s.agentPutAsk))
	mux.Handle("GET /agent/v1/asks/{id}", a(s.agentGetAsk))
	mux.Handle("POST /agent/v1/asks/{id}/events", a(s.agentPostEvent))
	mux.Handle("GET /agent/v1/changes", a(s.agentChanges))
	mux.Handle("GET /agent/v1/policies", a(s.agentPolicies))
	mux.Handle("GET /agent/v1/principals/{principal}/keys", a(s.agentKeys))

	// Client API.
	c := func(h clientHandler, verified bool) http.Handler { return s.versioned(s.clientAuth(h, verified)) }
	mux.Handle("GET /client/v1/me", c(s.clientMe, false))
	mux.Handle("PUT /client/v1/device/key", c(s.clientEnrollKey, false))
	mux.Handle("GET /client/v1/devices", c(s.clientDevices, true))
	mux.Handle("PATCH /client/v1/devices/{id}", c(s.clientRenameDevice, true))
	mux.Handle("POST /client/v1/devices/{id}/verify", c(s.clientVerifyDevice, true))
	mux.Handle("DELETE /client/v1/devices/{id}", c(s.clientRevokeDevice, false))
	mux.Handle("GET /client/v1/push/vapid", c(s.clientVAPID, false))
	mux.Handle("POST /client/v1/webauthn/register/options", c(s.clientPasskeyOptions, false))
	mux.Handle("POST /client/v1/webauthn/register", c(s.clientRegisterPasskey, false))
	mux.Handle("POST /client/v1/device/verify-self", c(s.clientSelfVerify, false))
	mux.Handle("GET /client/v1/passkeys", c(s.clientPasskeys, true))
	mux.Handle("DELETE /client/v1/passkeys/{id}", c(s.clientRevokePasskey, true))
	mux.Handle("GET /client/v1/sync", c(s.clientSync, true))
	mux.Handle("GET /client/v1/asks", c(s.clientListAsks, true))
	mux.Handle("GET /client/v1/asks/{id}", c(s.clientGetAsk, true))
	mux.Handle("POST /client/v1/asks/{id}/seen", c(s.clientSeen, true))
	mux.Handle("PUT /client/v1/asks/{id}/responses/{rid}", c(s.clientRespond, true))
	mux.Handle("GET /client/v1/settings", c(s.clientGetSettings, true))
	mux.Handle("PUT /client/v1/settings", c(s.clientPutSettings, true))
	mux.Handle("GET /client/v1/agents", c(s.clientAgents, true))
	mux.Handle("PATCH /client/v1/agents/{id}", c(s.clientPatchAgent, true))
	mux.Handle("GET /client/v1/policies", c(s.clientPolicies, true))
	mux.Handle("DELETE /client/v1/policies/{id}", c(s.clientDeletePolicy, true))
	mux.Handle("GET /client/v1/pushers", c(s.clientPushers, true))
	mux.Handle("PUT /client/v1/pushers", c(s.clientPutPusher, true))
	mux.Handle("DELETE /client/v1/pushers/{id}", c(s.clientDeletePusher, true))

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		problem(w, 404, "not_found", "no such endpoint")
	})
	return securityHeaders(mux)
}

func securityHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		h.ServeHTTP(w, r)
	})
}

// versioned requires the HILP-Version header (RFC 9413: fail fast, never guess).
func (s *Server) versioned(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v := r.Header.Get("HILP-Version")
		if v == "" {
			problem(w, 400, "version_required", "send the HILP-Version header; this server speaks "+model.Version)
			return
		}
		if v != model.Version {
			problem(w, 400, "unsupported_version", "this server speaks "+model.Version)
			return
		}
		w.Header().Set("HILP-Version", model.Version)
		h.ServeHTTP(w, r)
	})
}

// problem writes RFC 9457 problem details.
func problem(w http.ResponseWriter, status int, code, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]any{
		"type":   "about:blank",
		"title":  http.StatusText(status),
		"status": status,
		"code":   code,
		"detail": detail,
	})
}

func writeProblem(w http.ResponseWriter, p *model.Problem) { problem(w, p.Status, p.Code, p.Detail) }

func (s *Server) internal(w http.ResponseWriter, err error) {
	s.log.Error("internal error", "err", err)
	problem(w, 500, "internal", "internal error")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.Encode(v)
}

const maxBody = 256 << 10

func readBody(w http.ResponseWriter, r *http.Request) ([]byte, *model.Problem) {
	ct := r.Header.Get("Content-Type")
	if ct != "" && !strings.HasPrefix(ct, "application/json") {
		return nil, &model.Problem{Status: 415, Code: "unsupported_media_type", Detail: "send application/json"}
	}
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		return nil, &model.Problem{Status: 413, Code: "too_large", Detail: "body is larger than 256 KiB"}
	}
	return b, nil
}

func decodeJSON(b []byte, v any) *model.Problem {
	if err := json.Unmarshal(b, v); err != nil {
		return &model.Problem{Status: 400, Code: "bad_json", Detail: err.Error()}
	}
	return nil
}

// ts formats a time for storage: fixed width, so text order is time order.
func ts(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000000Z") }

func parseTS(s string) time.Time {
	t, _ := time.Parse("2006-01-02T15:04:05.000000Z", s)
	return t
}

func nullTS(t *time.Time) any {
	if t == nil {
		return nil
	}
	return ts(*t)
}

// notifier wakes long-polling syncs.
type notifier struct {
	mu sync.Mutex
	ch map[string]chan struct{}
}

func newNotifier() *notifier { return &notifier{ch: map[string]chan struct{}{}} }

func (n *notifier) wait(key string) <-chan struct{} {
	n.mu.Lock()
	defer n.mu.Unlock()
	c, ok := n.ch[key]
	if !ok {
		c = make(chan struct{})
		n.ch[key] = c
	}
	return c
}

func (n *notifier) notify(key string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if c, ok := n.ch[key]; ok {
		close(c)
		delete(n.ch, key)
	}
}

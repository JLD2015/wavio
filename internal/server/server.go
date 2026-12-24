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
	"sync/atomic"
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
	// PushRetries is how long to wait before each new try of a push that
	// failed; nil means the default, 3 more tries.
	PushRetries []time.Duration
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
	stopped  chan struct{} // closed when Run ends: nothing is tried again
	lastTick atomic.Int64  // when the scheduler last ran, in Unix seconds
}

// New makes a Server on an open database.
func New(db *sql.DB, cfg Config) (*Server, error) {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.TickEvery == 0 {
		cfg.TickEvery = 15 * time.Second
	}
	if cfg.PushRetries == nil {
		cfg.PushRetries = []time.Duration{5 * time.Second, 30 * time.Second, 2 * time.Minute}
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	cfg.PublicURL = strings.TrimRight(cfg.PublicURL, "/")
	s := &Server{cfg: cfg, db: db, log: cfg.Logger, waiters: newNotifier(), throttle: newThrottle(), pwSlots: make(chan struct{}, passwordChecks), stopped: make(chan struct{})}
	s.lastTick.Store(time.Now().Unix())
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
	defer close(s.stopped)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := s.Tick(ctx); err != nil {
				s.log.Error("tick", "err", err)
			} else {
				s.lastTick.Store(time.Now().Unix())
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
	mux.HandleFunc("GET /healthz", s.handleHealth)

	// Sign-in.
	mux.HandleFunc("GET /oauth/authorize", s.handleAuthorize)
	mux.HandleFunc("POST /oauth/authorize", s.handleAuthorizePost)
	mux.HandleFunc("POST /oauth/token", s.handleToken)
	mux.HandleFunc("POST /oauth/passkey/options", s.handlePasskeyOptions)
	mux.HandleFunc("POST /oauth/revoke", s.handleRevoke)

	// One-time setup links (hilpd setup-link): set a password from a phone.
	mux.HandleFunc("GET /setup/{token}", s.handleSetup)
	mux.HandleFunc("POST /setup/{token}", s.handleSetupPost)

	// Both APIs speak two versions, and the HILP-Version header says which. A
	// handler that serves both reads it from its context.
	const old, new = model.Version, model.Version2
	type agentAPI map[string]agentHandler
	type clientAPI map[string]clientHandler
	both := func(h agentHandler) agentAPI { return agentAPI{old: h, new: h} }
	a := func(route string, api agentAPI) {
		mux.Handle(route, s.versioned(s.agentAuth(func(w http.ResponseWriter, r *http.Request, ag *agentCtx) {
			if h := api[ag.Version]; h != nil {
				h(w, r, ag)
				return
			}
			problem(w, 404, "not_found", "HILP "+ag.Version+" has no such endpoint")
		})))
	}
	cboth := func(h clientHandler) clientAPI { return clientAPI{old: h, new: h} }
	c := func(route string, api clientAPI, verified bool) {
		mux.Handle(route, s.versioned(s.clientAuth(func(w http.ResponseWriter, r *http.Request, c *clientCtx) {
			if h := api[c.Version]; h != nil {
				h(w, r, c)
				return
			}
			problem(w, 404, "not_found", "HILP "+c.Version+" has no such endpoint")
		}, verified)))
	}

	// Agent API.
	a("GET /agent/v1/me", both(s.agentMe))
	a("PUT /agent/v1/asks/{id}", agentAPI{old: s.agentPutAsk})
	a("POST /agent/v1/asks", agentAPI{new: s.agentCreate})
	a("GET /agent/v1/asks", agentAPI{new: s.agentList})
	a("GET /agent/v1/asks/{id}", agentAPI{old: s.agentGetAsk, new: s.agentGetAsk2})
	a("POST /agent/v1/asks/{id}/events", agentAPI{old: s.agentPostEvent, new: s.agentPostEvent2})
	a("GET /agent/v1/changes", both(s.agentChanges))
	a("GET /agent/v1/policies", agentAPI{old: s.agentPolicies})
	a("PUT /agent/v1/topics/{topic...}", agentAPI{new: s.agentTopic})
	a("GET /agent/v1/principals/{principal}/keys", agentAPI{old: s.agentKeys, new: s.agentKeys2})

	// Client API.
	c("GET /client/v1/me", cboth(s.clientMe), false)
	c("PUT /client/v1/device/key", clientAPI{old: s.clientEnrollKey}, false)
	c("GET /client/v1/devices", cboth(s.clientDevices), true)
	c("PATCH /client/v1/devices/{id}", cboth(s.clientRenameDevice), true)
	c("POST /client/v1/devices/{id}/verify", cboth(s.clientVerifyDevice), true)
	c("DELETE /client/v1/devices/{id}", cboth(s.clientRevokeDevice), false)
	c("GET /client/v1/push/vapid", cboth(s.clientVAPID), false)
	c("POST /client/v1/webauthn/register/options", cboth(s.clientPasskeyOptions), false)
	c("POST /client/v1/webauthn/register", cboth(s.clientRegisterPasskey), false)
	c("POST /client/v1/device/verify-self", cboth(s.clientSelfVerify), false)
	c("GET /client/v1/passkeys", cboth(s.clientPasskeys), true)
	c("DELETE /client/v1/passkeys/{id}", cboth(s.clientRevokePasskey), true)
	c("GET /client/v1/sync", cboth(s.clientSync), true)
	c("GET /client/v1/asks", cboth(s.clientListAsks), true)
	c("GET /client/v1/asks/{id}", cboth(s.clientGetAsk), true)
	c("POST /client/v1/asks/{id}/seen", cboth(s.clientSeen), true)
	c("PUT /client/v1/asks/{id}/responses/{rid}", clientAPI{old: s.clientRespond, new: s.clientRespond2}, true)
	c("PUT /client/v1/tasks/{id}", clientAPI{new: s.clientPutTask}, true)
	c("DELETE /client/v1/tasks/{id}", clientAPI{new: s.clientCancelTask}, true)
	c("GET /client/v1/settings", cboth(s.clientGetSettings), true)
	c("PUT /client/v1/settings", clientAPI{old: s.clientPutSettings, new: s.clientPutSettings2}, true)
	c("GET /client/v1/agents", cboth(s.clientAgents), true)
	c("PATCH /client/v1/agents/{id}", cboth(s.clientPatchAgent), true)
	// The rules saved under 2027-01, so that they can be ended.
	c("GET /client/v1/policies", cboth(s.clientPolicies), true)
	c("DELETE /client/v1/policies/{id}", cboth(s.clientDeletePolicy), true)
	c("GET /client/v1/pushers", cboth(s.clientPushers), true)
	c("PUT /client/v1/pushers", cboth(s.clientPutPusher), true)
	c("DELETE /client/v1/pushers/{id}", cboth(s.clientDeletePusher), true)
	mux.HandleFunc("POST /client/v1/receipts/{token}", s.handleReceipt)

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
		speaks := strings.Join(model.Versions, " and ")
		if v == "" {
			problem(w, 400, "version_required", "send the HILP-Version header; this server speaks "+speaks)
			return
		}
		if !model.In(v, model.Versions) {
			problem(w, 400, "unsupported_version", "this server speaks "+speaks)
			return
		}
		w.Header().Set("HILP-Version", v)
		h.ServeHTTP(w, r)
	})
}

// handleHealth is for an outside watcher: it fails when the scheduler has
// stopped, or when a critical Ask has reached nobody for 10 minutes.
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if err := s.db.PingContext(r.Context()); err != nil {
		problem(w, 503, "unavailable", "database unavailable")
		return
	}
	if time.Since(time.Unix(s.lastTick.Load(), 0)) > 2*time.Minute {
		problem(w, 503, "unavailable", "the scheduler has not run for 2 minutes")
		return
	}
	var n int
	if err := s.db.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM asks WHERE urgency = 'critical' AND state = 'delivered' AND merged_into IS NULL
		AND deferred_until IS NULL AND shown_at IS NULL AND released_at <= ?`, ts(s.now().Add(-10*time.Minute))).Scan(&n); err != nil {
		s.internal(w, err)
		return
	}
	if n > 0 {
		problem(w, 503, "unavailable", "something critical has been waiting for 10 minutes and no device has shown it")
		return
	}
	w.Write([]byte("ok\n"))
}

// problem writes RFC 9457 problem details.
func problem(w http.ResponseWriter, status int, code, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	writeProblemBody(w, status, code, detail, nil)
}

func writeProblemBody(w http.ResponseWriter, status int, code, detail string, extra map[string]any) {
	m := map[string]any{
		"type":   "about:blank",
		"title":  http.StatusText(status),
		"status": status,
		"code":   code,
		"detail": detail,
	}
	for k, v := range extra {
		m[k] = v
	}
	json.NewEncoder(w).Encode(m)
}

func writeProblem(w http.ResponseWriter, p *model.Problem) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(p.Status)
	writeProblemBody(w, p.Status, p.Code, p.Detail, p.Extra)
}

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

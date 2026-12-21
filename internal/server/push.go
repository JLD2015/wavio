package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/jld2015/wavio/internal/webpush"
)

// pushJob is a wake-up for a principal's devices. It never carries the
// content of an Ask: apps fetch that from the server over TLS.
type pushJob struct {
	principal string
	event     string // "ask", "reminder", "closed" or "sync"
	ask       string
	urgency   string
}

type pusher struct {
	ID, Device, Kind, AppID, Pushkey, URL string
	Data                                  json.RawMessage
}

// GatewayNotification is what the server posts to a push gateway, the HILP
// counterpart of Matrix's push gateway API.
type GatewayNotification struct {
	Notification struct {
		Event   string          `json:"event"`
		Ask     string          `json:"ask,omitempty"`
		Urgency string          `json:"urgency"`
		Counts  map[string]int  `json:"counts"`
		Server  string          `json:"server"`
		Devices []GatewayDevice `json:"devices"`
	} `json:"notification"`
}

type GatewayDevice struct {
	AppID   string          `json:"app_id"`
	Pushkey string          `json:"pushkey"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (s *Server) push(j pushJob) {
	s.pushWG.Add(1)
	go func() {
		defer s.pushWG.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := s.sendPush(ctx, j); err != nil {
			s.log.Warn("push", "principal", j.principal, "err", err)
		}
	}()
}

func (s *Server) openCount(ctx context.Context, principal string) int {
	var n int
	s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM asks WHERE principal = ? AND merged_into IS NULL AND state IN ('delivered','seen','input_required')`, principal).Scan(&n)
	return n
}

func (s *Server) sendPush(ctx context.Context, j pushJob) error {
	rows, err := s.db.QueryContext(ctx, `SELECT p.id, p.device, p.kind, p.app_id, p.pushkey, p.url, p.data FROM pushers p
		JOIN devices d ON d.id = p.device WHERE p.principal = ? AND d.status = 'verified'`, j.principal)
	if err != nil {
		return err
	}
	var ps []pusher
	for rows.Next() {
		var p pusher
		var data string
		rows.Scan(&p.ID, &p.Device, &p.Kind, &p.AppID, &p.Pushkey, &p.URL, &data)
		p.Data = json.RawMessage(data)
		ps = append(ps, p)
	}
	rows.Close()
	if len(ps) == 0 {
		return nil
	}
	count := s.openCount(ctx, j.principal)
	byGateway := map[string][]pusher{}
	for _, p := range ps {
		switch p.Kind {
		case "gateway":
			byGateway[p.URL] = append(byGateway[p.URL], p)
		case "unifiedpush":
			s.sendUnifiedPush(ctx, p, j, count)
		case "webpush":
			s.sendWebPush(ctx, p, j, count)
		}
	}
	for url, group := range byGateway {
		var n GatewayNotification
		n.Notification.Event, n.Notification.Ask, n.Notification.Urgency = j.event, j.ask, j.urgency
		n.Notification.Counts = map[string]int{"open": count}
		n.Notification.Server = s.cfg.PublicURL
		for _, p := range group {
			n.Notification.Devices = append(n.Notification.Devices, GatewayDevice{AppID: p.AppID, Pushkey: p.Pushkey, Data: p.Data})
		}
		body, _ := json.Marshal(n)
		req, _ := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := s.http.Do(req)
		if err != nil {
			s.log.Warn("push gateway", "url", url, "err", err)
			continue
		}
		var res struct {
			Rejected []string `json:"rejected"`
		}
		json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&res)
		resp.Body.Close()
		for _, key := range res.Rejected {
			for _, p := range group {
				if p.Pushkey == key {
					s.db.ExecContext(ctx, `DELETE FROM pushers WHERE id = ?`, p.ID)
				}
			}
		}
	}
	return nil
}

// sendWebPush wakes the PWA through the browser's push service, encrypted
// to the browser (RFC 8291) and signed with the server's VAPID key. Silent
// "sync" pushes are not sent: Safari requires a notification for every push.
func (s *Server) sendWebPush(ctx context.Context, p pusher, j pushJob, count int) {
	if j.event == "sync" {
		return
	}
	var keys struct{ P256dh, Auth string }
	json.Unmarshal(p.Data, &keys)
	msg := map[string]any{"event": j.event, "ask": j.ask, "urgency": j.urgency, "counts": map[string]int{"open": count}, "server": s.cfg.PublicURL}
	// A "closed" push carries the preview too: the app replaces the Ask's
	// notification with one saying it is no longer needed (sw.js, closeAsk).
	if p := s.preview(ctx, j); p != nil {
		msg["agent"], msg["kind"] = p.Agent, p.Kind
		if p.Title != "" {
			msg["title"] = p.Title
		}
	}
	body, _ := json.Marshal(msg)
	urgency := map[string]string{"low": "low", "normal": "normal", "critical": "high"}[j.urgency]
	err := webpush.Send(ctx, s.http, s.vapid, s.cfg.PublicURL, webpush.Subscription{Endpoint: p.URL, P256dh: keys.P256dh, Auth: keys.Auth}, body, urgency, 24*time.Hour)
	host := ""
	if u, perr := url.Parse(p.URL); perr == nil {
		host = u.Host // the push service, never the subscription's secret path
	}
	switch {
	case errors.Is(err, webpush.ErrGone):
		s.db.ExecContext(ctx, `DELETE FROM pushers WHERE id = ?`, p.ID)
		s.log.Info("webpush gone, subscription removed", "service", host, "pusher", p.ID)
	case err != nil:
		s.log.Warn("webpush", "service", host, "pusher", p.ID, "ask", j.ask, "err", err)
	default:
		s.log.Info("webpush sent", "service", host, "pusher", p.ID, "ask", j.ask, "event", j.event, "urgency", urgency)
	}
}

// preview is what a notification may show about an Ask, when the person
// chose title previews (lock_screen "title"): the agent's name, the Ask's
// kind and, unless the Ask is private, its title. Web Push payloads are
// encrypted to the browser (RFC 8291), so the push service can't read them;
// the limits here are for the lock screen, which anyone nearby can.
type preview struct {
	Agent string // the agent's display name
	Kind  string // question, approval, request, notice or alert
	Title string // empty when the Ask is private
}

func (s *Server) preview(ctx context.Context, j pushJob) *preview {
	if j.ask == "" {
		return nil
	}
	a, err := loadAsk(ctx, s.db, j.ask)
	if err != nil {
		return nil
	}
	st, err := s.loadSettings(ctx, a.Principal)
	if err != nil || st.LockScreen != "title" {
		return nil
	}
	v, err := s.view(ctx, s.db, a, false, true)
	if err != nil {
		return nil
	}
	p := &preview{Agent: v.AgentInfo.Name, Kind: v.Kind}
	if privateAsk(v) {
		return p
	}
	p.Title = v.Title
	if v.FollowUp != nil && a.State == "input_required" {
		p.Title = v.FollowUp.Title
	}
	return p
}

// privateAsk reports whether an Ask's title stays off the lock screen: it
// has a sensitive fact, or it approves an action (a payment, an order, an
// unlock), whose title names amounts and accounts. Its notification still
// names the agent and says what kind of answer is wanted.
func privateAsk(v *AskView) bool {
	for _, f := range v.Facts {
		if f.Sensitive {
			return true
		}
	}
	return v.Action != nil || v.Assurance == "A2"
}

// sendUnifiedPush posts the wake-up straight to a UnifiedPush or Web Push
// endpoint (RFC 8030); no publisher credentials are needed.
func (s *Server) sendUnifiedPush(ctx context.Context, p pusher, j pushJob, count int) {
	body, _ := json.Marshal(map[string]any{"event": j.event, "ask": j.ask, "urgency": j.urgency, "counts": map[string]int{"open": count}, "server": s.cfg.PublicURL})
	req, _ := http.NewRequestWithContext(ctx, "POST", p.URL, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("TTL", "86400")
	req.Header.Set("Urgency", map[string]string{"low": "low", "normal": "normal", "critical": "high"}[j.urgency])
	resp, err := s.http.Do(req)
	if err != nil {
		s.log.Warn("unifiedpush", "err", err)
		return
	}
	resp.Body.Close()
	if resp.StatusCode == 404 || resp.StatusCode == 410 {
		s.db.ExecContext(ctx, `DELETE FROM pushers WHERE id = ?`, p.ID)
	}
}

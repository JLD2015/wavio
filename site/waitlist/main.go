// Command waitlist is the small service behind the website's "Join the waitlist" form.
// It appends each new address to a file, one JSON object per line, and does nothing else:
// no third party sees the addresses. Run it on localhost behind the web server:
//
//	WAITLIST_FILE=/var/lib/wavio-site/waitlist.jsonl WAITLIST_ADDR=127.0.0.1:8788 waitlist
//
// POST /api/waitlist with a form or JSON body {"email": "..."} answers 204.
package main

import (
	"bufio"
	"encoding/json"
	"log"
	"net/http"
	"net/mail"
	"os"
	"strings"
	"sync"
	"time"
)

type entry struct {
	Email string `json:"email"`
	At    string `json:"at"`
}

type list struct {
	mu   sync.Mutex
	path string
	seen map[string]bool
	hits map[string][]time.Time // recent requests per client address
}

func open(path string) (*list, error) {
	l := &list{path: path, seen: map[string]bool{}, hits: map[string][]time.Time{}}
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return l, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var e entry
		if json.Unmarshal(sc.Bytes(), &e) == nil && e.Email != "" {
			l.seen[e.Email] = true
		}
	}
	return l, sc.Err()
}

// allow limits one client to 5 requests in 10 minutes.
func (l *list) allow(client string, now time.Time) bool {
	recent := l.hits[client][:0]
	for _, t := range l.hits[client] {
		if now.Sub(t) < 10*time.Minute {
			recent = append(recent, t)
		}
	}
	if len(recent) >= 5 {
		l.hits[client] = recent
		return false
	}
	l.hits[client] = append(recent, now)
	if len(l.hits) > 10000 {
		l.hits = map[string][]time.Time{}
	}
	return true
}

func (l *list) add(email string, now time.Time) error {
	if l.seen[email] {
		return nil
	}
	f, err := os.OpenFile(l.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	b, _ := json.Marshal(entry{Email: email, At: now.UTC().Format(time.RFC3339)})
	if _, err = f.Write(append(b, '\n')); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	l.seen[email] = true
	return nil
}

func clean(s string) (string, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) < 3 || len(s) > 254 || strings.ContainsAny(s, " \t\r\n<>,;\"") {
		return "", false
	}
	a, err := mail.ParseAddress(s)
	if err != nil || a.Address != s {
		return "", false
	}
	at := strings.LastIndex(s, "@")
	if !strings.Contains(s[at+1:], ".") {
		return "", false
	}
	return s, true
}

func (l *list) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var email, trap string
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		var body struct{ Email, Website string }
		if json.NewDecoder(r.Body).Decode(&body) != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		email, trap = body.Email, body.Website
	} else {
		if r.ParseForm() != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		email, trap = r.PostForm.Get("email"), r.PostForm.Get("website")
	}
	client := r.Header.Get("X-Forwarded-For")
	if i := strings.LastIndex(client, ","); i >= 0 {
		client = strings.TrimSpace(client[i+1:])
	}
	if client == "" {
		client = r.RemoteAddr
	}
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.allow(client, now) {
		http.Error(w, "too many requests", http.StatusTooManyRequests)
		return
	}
	if trap != "" { // a field people never see: only a bot fills it in
		w.WriteHeader(http.StatusNoContent)
		return
	}
	addr, ok := clean(email)
	if !ok {
		http.Error(w, "that does not look like an email address", http.StatusUnprocessableEntity)
		return
	}
	if err := l.add(addr, now); err != nil {
		log.Printf("waitlist: %v", err)
		http.Error(w, "could not save", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func env(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func main() {
	l, err := open(env("WAITLIST_FILE", "waitlist.jsonl"))
	if err != nil {
		log.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/api/waitlist", l)
	srv := &http.Server{Addr: env("WAITLIST_ADDR", "127.0.0.1:8788"), Handler: mux,
		ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second}
	log.Printf("waitlist: listening on %s, %d addresses", srv.Addr, len(l.seen))
	log.Fatal(srv.ListenAndServe())
}

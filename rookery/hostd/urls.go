//go:build linux

package hostd

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aiviarium/sparrow/go/session"
)

// URLs a program on the host asks to open (rookery.host Urls): rookeryd
// matches each against the host's rules and either opens it on the shared
// desktop or records it for the user. A sign-in is the usual one to record:
// the user finishes it on their own machine, with a tunnel back for a
// loopback callback when it needs one.

const (
	// openMax is how many URLs may wait for the user at once.
	openMax = 50
	// openTTL is how long a URL waits for the user.
	openTTL = time.Hour
)

// openRule is one rule of open-rules.json.
type openRule struct {
	Match string `json:"match"`
	To    string `json:"to"`
}

// openRules is the host's open-rules.json.
type openRules struct {
	Rules []openRule `json:"rules"`
}

// openRuleMatcher is a compiled rule.
type openRuleMatcher struct {
	re   *regexp.Regexp
	user bool
}

// defaultOpenRules send a sign-in to the user when no rule of the host's
// own matches.
var defaultOpenRules = compileOpenRules([]openRule{
	{Match: `(?i)/oauth2?/`, To: "user"},
	{Match: `(?i)/authorize`, To: "user"},
	{Match: `(?i)/device`, To: "user"},
	{Match: `(?i)/login/device`, To: "user"},
	{Match: `(?i)[?&](redirect_uri|redirect_url)=`, To: "user"},
	{Match: `^https://accounts\.google\.com/`, To: "user"},
	{Match: `^https://github\.com/login`, To: "user"},
	{Match: `^https://login\.microsoftonline\.com/`, To: "user"},
	{Match: `^https://(console\.)?anthropic\.com/.*(login|oauth)`, To: "user"},
	{Match: `^https://auth\.openai\.com/`, To: "user"},
})

func compileOpenRules(rules []openRule) []openRuleMatcher {
	out := make([]openRuleMatcher, 0, len(rules))
	for _, r := range rules {
		re, err := regexp.Compile(r.Match)
		if err != nil {
			continue
		}
		switch r.To {
		case "user":
			out = append(out, openRuleMatcher{re: re, user: true})
		case "desktop":
			out = append(out, openRuleMatcher{re: re})
		}
	}
	return out
}

// openRequest is a URL waiting for the user.
type openRequest struct {
	id           uint64
	url          string
	program      string
	pid          uint32
	account      string
	at           time.Time
	callbackPort uint16
}

// urlStore is rookeryd's URLs and their rules. A rule is read from the
// host's open-rules.json, which an apply writes; the defaults apply when
// the file is absent or no rule matches.
type urlStore struct {
	log  *slog.Logger
	path string
	now  func() time.Time

	mu       sync.Mutex
	loaded   bool
	fromFile bool
	mtime    time.Time
	size     int64
	rules    []openRuleMatcher
	requests []*openRequest // newest first
	watchers map[chan openRequest]struct{}
	nextID   uint64
	max      int
	ttl      time.Duration
}

func newURLs(path string, log *slog.Logger, now func() time.Time) *urlStore {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if now == nil {
		now = time.Now
	}
	return &urlStore{log: log, path: path, now: now, watchers: map[chan openRequest]struct{}{}, max: openMax, ttl: openTTL}
}

// reload rereads open-rules.json when it changed (and at the first call).
// The caller holds s.mu.
func (s *urlStore) reload() {
	st, err := os.Stat(s.path)
	if s.path == "" || err != nil {
		if !s.loaded || s.fromFile {
			s.fromFile, s.rules = false, nil
		}
		s.loaded = true
		return
	}
	if s.loaded && s.fromFile && st.ModTime().Equal(s.mtime) && st.Size() == s.size {
		return
	}
	s.mtime, s.size, s.fromFile = st.ModTime(), st.Size(), true
	b, err := os.ReadFile(s.path)
	if err != nil {
		s.log.Warn("cannot read the browser's open rules", "path", s.path, "err", err)
		s.rules = nil
		return
	}
	var cfg openRules
	if err := json.Unmarshal(b, &cfg); err != nil {
		s.log.Warn("cannot read the browser's open rules", "path", s.path, "err", err)
		s.rules = nil
		return
	}
	rules := make([]openRuleMatcher, 0, len(cfg.Rules))
	for _, r := range cfg.Rules {
		re, err := regexp.Compile(r.Match)
		if err != nil {
			s.log.Warn("skipping a browser open rule with a bad match", "match", r.Match, "err", err)
			continue
		}
		switch r.To {
		case "user":
			rules = append(rules, openRuleMatcher{re: re, user: true})
		case "desktop":
			rules = append(rules, openRuleMatcher{re: re})
		default:
			s.log.Warn("skipping a browser open rule with an unknown destination", "match", r.Match, "to", r.To)
		}
	}
	s.rules = rules
}

// routesToUser reports where a URL goes: the first rule that matches, the
// host's own first and then the defaults.
func (s *urlStore) routesToUser(raw string) bool {
	for _, r := range s.rules {
		if r.re.MatchString(raw) {
			return r.user
		}
	}
	for _, r := range defaultOpenRules {
		if r.re.MatchString(raw) {
			return true
		}
	}
	return false
}

// forget drops the requests older than the TTL. The caller holds s.mu.
func (s *urlStore) forget() {
	if len(s.requests) == 0 {
		return
	}
	cut := s.now().Add(-s.ttl)
	keep := s.requests[:0]
	for _, r := range s.requests {
		if r.at.After(cut) {
			keep = append(keep, r)
		}
	}
	for i := len(keep); i < len(s.requests); i++ {
		s.requests[i] = nil
	}
	s.requests = keep
}

// trim keeps the newest max requests. The caller holds s.mu.
func (s *urlStore) trim() {
	for i := s.max; i < len(s.requests); i++ {
		s.requests[i] = nil
	}
	if len(s.requests) > s.max {
		s.requests = s.requests[:s.max]
	}
}

// open routes a URL and records it when it goes to the user, answering
// whether it did and its number. toUser sends it to the user whatever the
// rules say.
func (s *urlStore) open(raw, program string, pid uint32, account string, toUser bool) (bool, uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reload()
	s.forget()
	if !toUser && !s.routesToUser(raw) {
		return false, 0
	}
	s.nextID++
	r := openRequest{id: s.nextID, url: raw, program: program, pid: pid, account: account, at: s.now(), callbackPort: callbackPort(raw)}
	s.requests = append([]*openRequest{&r}, s.requests...)
	s.trim()
	for ch := range s.watchers {
		select {
		case ch <- r:
		default: // a watcher that does not read hears the next one
		}
	}
	return true, r.id
}

// pending is the URLs that wait for the user, the newest first.
func (s *urlStore) pending() []openRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reload()
	s.forget()
	out := make([]openRequest, len(s.requests))
	for i, r := range s.requests {
		out[i] = *r
	}
	return out
}

// watch answers the pending requests now, then each new one, until done
// is called.
func (s *urlStore) watch() ([]openRequest, chan openRequest, func()) {
	s.mu.Lock()
	s.reload()
	s.forget()
	now := make([]openRequest, len(s.requests))
	for i, r := range s.requests {
		now[i] = *r
	}
	ch := make(chan openRequest, openMax)
	s.watchers[ch] = struct{}{}
	s.mu.Unlock()
	return now, ch, func() {
		s.mu.Lock()
		delete(s.watchers, ch)
		s.mu.Unlock()
	}
}

// dismiss forgets a request waiting for the user.
func (s *urlStore) dismiss(id uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reload()
	s.forget()
	for i, r := range s.requests {
		if r.id == id {
			s.requests = append(s.requests[:i:i], s.requests[i+1:]...)
			return nil
		}
	}
	return fmt.Errorf("%w: no browser URL %d waits for the user", errNotFound, id)
}

// callbackPort is the port a sign-in answer comes back to, when the URL's
// redirect_uri, redirect_url or callback query parameter points at a
// loopback address; zero when it does not.
func callbackPort(raw string) uint16 {
	u, err := url.Parse(raw)
	if err != nil {
		return 0
	}
	q := u.Query()
	for _, key := range []string{"redirect_uri", "redirect_url", "callback"} {
		v := q.Get(key)
		if v == "" {
			continue
		}
		r, err := url.Parse(v)
		if err != nil {
			continue
		}
		if h := r.Hostname(); h != "localhost" && h != "127.0.0.1" {
			continue
		}
		p := r.Port()
		if p == "" {
			continue
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			continue
		}
		return uint16(n)
	}
	return 0
}

// ---- the methods

func (d *Daemon) urlOpen(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	if !c.Local {
		return nil, fmt.Errorf("%w: browser URLs are routed on the host's own socket: run box open on the host", errDenied)
	}
	f, err := d.input(call, "OpenUrl")
	if err != nil {
		return nil, err
	}
	raw, _ := f["url"].(string)
	if raw == "" {
		return nil, fmt.Errorf("%w: box open needs a URL", errInvalid)
	}
	program, _ := f["program"].(string)
	pid, _ := f["pid"].(uint64)
	toUser, _ := f["toUser"].(bool)
	user, id := d.urls.open(raw, program, uint32(pid), strings.TrimPrefix(c.Principal, "local:"), toUser)
	m := map[string]any{}
	if user {
		m["routed"] = d.t.Enum("OpenRoute.user")
		m["id"] = id
	} else {
		m["routed"] = d.t.Enum("OpenRoute.desktop")
	}
	return d.t.MustStruct("OpenResult", m), nil
}

func (d *Daemon) urlPending(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	reqs := d.urls.pending()
	out := make([]any, 0, len(reqs))
	for _, r := range reqs {
		out = append(out, d.urlValue(r))
	}
	return out, nil
}

func (d *Daemon) urlWatch(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	now, ch, done := d.urls.watch()
	defer done()
	for _, r := range now {
		if err := call.Send(ctx, d.urlValue(r)); err != nil {
			return nil, err
		}
	}
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case r := <-ch:
			if err := call.Send(ctx, d.urlValue(r)); err != nil {
				return nil, err
			}
		}
	}
}

func (d *Daemon) urlDismiss(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	id, _ := in.(uint64)
	if err := d.urls.dismiss(id); err != nil {
		return nil, err
	}
	return nil, nil
}

// urlValue is one request as the facet's OpenRequest.
func (d *Daemon) urlValue(r openRequest) any {
	m := map[string]any{"id": r.id, "url": r.url, "account": r.account, "at": r.at}
	if r.program != "" {
		m["program"] = r.program
	}
	if r.pid != 0 {
		m["pid"] = uint64(r.pid)
	}
	if r.callbackPort != 0 {
		m["callbackPort"] = uint64(r.callbackPort)
	}
	return d.t.MustStruct("OpenRequest", m)
}

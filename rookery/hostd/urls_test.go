//go:build linux

package hostd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type openClock struct{ at time.Time }

func (c *openClock) now() time.Time { return c.at }

func testURLs(t *testing.T, rules string) (*urlStore, *openClock, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "open-rules.json")
	if rules != "" {
		if err := os.WriteFile(path, []byte(rules), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c := &openClock{at: time.Unix(1_800_000_000, 0)}
	return newURLs(path, nil, c.now), c, path
}

func TestOpenRules(t *testing.T) {
	s, _, _ := testURLs(t, "")
	for raw, user := range map[string]bool{
		"https://example.com/docs":                                                                false,
		"https://example.com/oauth2/token":                                                        true,
		"https://example.com/authorize?client_id=x":                                               true,
		"https://github.com/login/oauth/authorize":                                                true,
		"https://accounts.google.com/o/oauth2/v2/auth":                                            true,
		"https://login.microsoftonline.com/common/oauth2/v2.0":                                    true,
		"https://console.anthropic.com/oauth/authorize":                                           true,
		"https://auth.openai.com/authorize?redirect_uri=http%3A%2F%2Flocalhost%3A8080%2Fcallback": true,
	} {
		if got, _ := s.open(raw, "", 0, "agent", false); got != user {
			t.Errorf("%s went to the user: %v, want %v", raw, got, user)
		}
	}
}

func TestOpenRulesFromTheHostWin(t *testing.T) {
	s, _, _ := testURLs(t, `{"rules":[{"match":"^https://example\\.com/","to":"user"},{"match":"github","to":"desktop"},{"match":"[","to":"desktop"},{"match":"x","to":"nowhere"}]}`)
	for raw, user := range map[string]bool{
		"https://example.com/docs":       true,  // the host's first rule
		"https://github.com/login":       false, // the host's desktop rule wins over a default
		"https://accounts.google.com/o/": true,  // no host rule matches: the defaults apply
	} {
		if got, _ := s.open(raw, "", 0, "agent", false); got != user {
			t.Errorf("%s went to the user: %v, want %v", raw, got, user)
		}
	}
}

func TestOpenRulesRereadWhenTheFileChanges(t *testing.T) {
	s, _, path := testURLs(t, `{"rules":[{"match":"example","to":"desktop"}]}`)
	if user, _ := s.open("https://example.com/oauth2/", "", 0, "agent", false); user {
		t.Fatal("the host's desktop rule did not apply")
	}
	if err := os.WriteFile(path, []byte(`{"rules":[{"match":"example","to":"user"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	if user, _ := s.open("https://example.com/plain", "", 0, "agent", false); !user {
		t.Fatal("the changed rule was not read")
	}
}

func TestOpenToUserWhateverTheRulesSay(t *testing.T) {
	s, _, _ := testURLs(t, `{"rules":[{"match":".","to":"desktop"}]}`)
	if user, _ := s.open("https://example.com/plain", "", 0, "agent", true); !user {
		t.Fatal("to_user was ignored")
	}
}

func TestCallbackPort(t *testing.T) {
	for raw, want := range map[string]uint16{
		"https://example.com/oauth2/authorize?redirect_uri=http%3A%2F%2Flocalhost%3A8080%2Fcallback": 8080,
		"https://example.com/authorize?redirect_url=http://127.0.0.1:1234/cb":                        1234,
		"https://example.com/callback?callback=https%3A%2F%2F127.0.0.1%3A9000":                       9000,
		"https://example.com/oauth2/authorize?redirect_uri=http%3A%2F%2Fexample.com%3A8080%2Fcb":     0,
		"https://example.com/oauth2/authorize?redirect_uri=http%3A%2F%2Flocalhost%2Fcb":              0,
		"https://example.com/oauth2/authorize?redirect_uri=http%3A%2F%2Flocalhost%3A0%2Fcb":          0,
		"https://example.com/plain": 0,
	} {
		if got := callbackPort(raw); got != want {
			t.Errorf("callbackPort(%q) = %d, want %d", raw, got, want)
		}
	}
}

func TestOpenIsForLocalCallersOnly(t *testing.T) {
	d := &Daemon{urls: newURLs("", nil, nil)}
	_, err := d.urlOpen(context.Background(), nil, &caller{Local: false, Principal: "user:ada"})
	if !errors.Is(err, errDenied) {
		t.Fatalf("a hub caller opened a URL: %v", err)
	}
}

func TestOpenPendingAndWatch(t *testing.T) {
	s, _, _ := testURLs(t, "")
	now, ch, done := s.watch()
	defer done()
	if len(now) != 0 {
		t.Fatalf("the snapshot before anything: %+v", now)
	}
	user, id := s.open("https://github.com/login/oauth/authorize?redirect_uri=http%3A%2F%2Flocalhost%3A7777%2Fcb", "chrome", 42, "agent", false)
	if !user || id != 1 {
		t.Fatalf("open: %v %d", user, id)
	}
	select {
	case r := <-ch:
		if r.id != 1 || r.program != "chrome" || r.pid != 42 || r.account != "agent" || r.callbackPort != 7777 {
			t.Fatalf("watched request: %+v", r)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the watcher heard nothing")
	}
	s.open("https://example.com/oauth2/", "", 0, "agent", false)
	now, _, done = s.watch()
	defer done()
	if len(now) != 2 || now[0].url != "https://example.com/oauth2/" || now[1].id != 1 {
		t.Fatalf("the snapshot: %+v", now)
	}
}

func TestOpenDismiss(t *testing.T) {
	s, _, _ := testURLs(t, "")
	_, id := s.open("https://github.com/login", "", 0, "agent", false)
	if err := s.dismiss(id); err != nil {
		t.Fatalf("dismiss: %v", err)
	}
	if len(s.pending()) != 0 {
		t.Fatal("the dismissed request still waits")
	}
	if err := s.dismiss(id); !errors.Is(err, errNotFound) {
		t.Fatalf("dismissing twice: %v", err)
	}
}

func TestOpenCapAndExpiry(t *testing.T) {
	s, clock, _ := testURLs(t, "")
	for i := 0; i < openMax+5; i++ {
		s.open("https://github.com/login", "", 0, "agent", false)
	}
	p := s.pending()
	if len(p) != openMax || p[0].id != openMax+5 || p[len(p)-1].id != 6 {
		t.Fatalf("the cap kept %d, first %d and last %d", len(p), p[0].id, p[len(p)-1].id)
	}
	clock.at = clock.at.Add(openTTL + time.Minute)
	if p := s.pending(); len(p) != 0 {
		t.Fatalf("a request older than the TTL waits: %+v", p)
	}
	s.open("https://github.com/login", "", 0, "agent", false)
	if p := s.pending(); len(p) != 1 {
		t.Fatalf("after the expiry: %+v", p)
	}
}

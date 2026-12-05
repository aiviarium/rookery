// Package logring keeps the last warnings and errors a logger wrote, so
// rookery.server can answer them without a shell on the server.
// Attributes that may hold a secret are kept as [redacted].
package logring

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"
)

// Entry is one warning or error.
type Entry struct {
	At      time.Time
	Level   slog.Level
	Message string
	Attrs   map[string]string
}

// Ring holds the last entries, up to its size.
type Ring struct {
	mu   sync.Mutex
	buf  []Entry
	next int
	full bool
}

// New makes a ring of n entries.
func New(n int) *Ring { return &Ring{buf: make([]Entry, n)} }

// Entries are the entries, newest first.
func (r *Ring) Entries() []Entry {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := r.next
	if r.full {
		n = len(r.buf)
	}
	out := make([]Entry, 0, n)
	for i := 1; i <= n; i++ {
		out = append(out, r.buf[(r.next-i+len(r.buf))%len(r.buf)])
	}
	return out
}

func (r *Ring) add(e Entry) {
	r.mu.Lock()
	r.buf[r.next] = e
	r.next = (r.next + 1) % len(r.buf)
	if r.next == 0 {
		r.full = true
	}
	r.mu.Unlock()
}

// Handler passes records on to next and keeps those at warn and above,
// whatever next's level.
func (r *Ring) Handler(next slog.Handler) slog.Handler { return &handler{r: r, next: next} }

type handler struct {
	r     *Ring
	next  slog.Handler
	group string
	attrs []slog.Attr
}

func (h *handler) Enabled(ctx context.Context, l slog.Level) bool {
	return l >= slog.LevelWarn || h.next.Enabled(ctx, l)
}

func (h *handler) Handle(ctx context.Context, rec slog.Record) error {
	if rec.Level >= slog.LevelWarn {
		attrs := map[string]string{}
		for _, a := range h.attrs {
			put(attrs, "", a)
		}
		rec.Attrs(func(a slog.Attr) bool {
			put(attrs, h.group, a)
			return true
		})
		h.r.add(Entry{At: rec.Time, Level: rec.Level, Message: rec.Message, Attrs: attrs})
	}
	if h.next.Enabled(ctx, rec.Level) {
		return h.next.Handle(ctx, rec)
	}
	return nil
}

func (h *handler) WithAttrs(as []slog.Attr) slog.Handler {
	c := *h
	c.next = h.next.WithAttrs(as)
	c.attrs = append([]slog.Attr(nil), h.attrs...)
	for _, a := range as {
		if h.group != "" {
			a.Key = h.group + "." + a.Key
		}
		c.attrs = append(c.attrs, a)
	}
	return &c
}

func (h *handler) WithGroup(name string) slog.Handler {
	c := *h
	c.next = h.next.WithGroup(name)
	c.group = name
	if h.group != "" {
		c.group = h.group + "." + name
	}
	return &c
}

func put(m map[string]string, prefix string, a slog.Attr) {
	key := a.Key
	if prefix != "" {
		key = prefix + "." + key
	}
	v := a.Value.Resolve()
	if v.Kind() == slog.KindGroup {
		for _, g := range v.Group() {
			put(m, key, g)
		}
		return
	}
	if Secret(key) {
		m[key] = "[redacted]"
		return
	}
	m[key] = v.String()
}

// Secret reports whether an attribute's key names something that may
// hold a secret, such as a token, password or key.
func Secret(key string) bool {
	k := strings.ToLower(key)
	if i := strings.LastIndexByte(k, '.'); i >= 0 {
		k = k[i+1:]
	}
	for _, w := range []string{"secret", "token", "password", "passwd", "credential", "cookie", "authorization", "key"} {
		if strings.Contains(k, w) {
			return true
		}
	}
	return false
}

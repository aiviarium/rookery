package logring

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestKeepsWarningsNewestFirstAndRedacts(t *testing.T) {
	var out bytes.Buffer
	r := New(2)
	log := slog.New(r.Handler(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelError}))).With("host", "studio")
	log.Info("ignored")
	log.Warn("first")
	log.WithGroup("hub").Warn("second", "token", "made-up-token", "addr", "192.0.2.7")
	log.Error("third", "err", "boom")

	es := r.Entries()
	if len(es) != 2 || es[0].Message != "third" || es[1].Message != "second" {
		t.Fatalf("entries = %+v", es)
	}
	if es[1].Attrs["hub.token"] != "[redacted]" || es[1].Attrs["hub.addr"] != "192.0.2.7" || es[1].Attrs["host"] != "studio" {
		t.Fatalf("attrs = %v", es[1].Attrs)
	}
	if s := out.String(); strings.Contains(s, "second") || !strings.Contains(s, "third") {
		t.Fatalf("next handler wrote %q", s)
	}
}

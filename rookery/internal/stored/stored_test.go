package stored_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/internal/platformfake"
	"github.com/aiviarium/rookery/rookery/internal/stored"
)

type inner struct {
	Port uint16 `json:"port"`
	Hint string `json:"hint,omitempty"`
}

type record struct {
	ID      [16]byte       `json:"id"`
	Name    string         `json:"name"`
	Count   int            `json:"count"`
	Ratio   float64        `json:"ratio"`
	At      time.Time      `json:"at"`
	Seen    *time.Time     `json:"seen,omitempty"`
	Data    []byte         `json:"data"`
	Inner   []inner        `json:"inner"`
	Ptr     *inner         `json:"ptr,omitempty"`
	Args    map[string]any `json:"args"`
	Skipped string         `json:"-"`
}

func TestRoundTrip(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	r := stored.Records{Storage: platformfake.New().Open().Storage(), Namespace: "test"}
	at := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	in := record{ID: [16]byte{1, 2}, Name: "n", Count: -3, Ratio: 0.5, At: at, Data: []byte{9},
		Inner: []inner{{Port: 22}, {Port: 80, Hint: "web"}}, Ptr: &inner{Port: 1},
		Args:    map[string]any{"size": int64(10), "whole": 2.0, "id": api.UUID{3}, "at": at, "list": []any{int64(1), "x"}, "nested": map[string]any{"b": true}},
		Skipped: "gone"}
	if err := r.Put(ctx, "a/1", in, nil); err != nil {
		t.Fatal(err)
	}
	var out record
	e, err := r.Get(ctx, "a/1", &out)
	if err != nil || e == nil {
		t.Fatal(e, err)
	}
	in.Skipped = ""
	if !reflect.DeepEqual(in, out) {
		t.Fatalf("\n got %#v\nwant %#v", out, in)
	}
	// The stored value is structured: a map by field name, no JSON text.
	m, _ := e.Value.(map[string]any)
	if m["count"] != int64(-3) || m["id"] != (api.UUID{1, 2}) || m["seen"] != nil || m["Skipped"] != nil {
		t.Fatalf("stored: %#v", m)
	}
	if _, has := m["ptr"]; !has {
		t.Fatal("a set pointer is left out")
	}
	if e, err := r.Get(ctx, "nope", &out); e != nil || err != nil {
		t.Fatal(e, err)
	}
	if err := r.Put(ctx, "a/2", record{Name: "m"}, nil); err != nil {
		t.Fatal(err)
	}
	all, err := stored.List[record](ctx, r, "a/")
	if err != nil || len(all) != 2 || all[0].Name != "n" || all[1].Name != "m" {
		t.Fatalf("%+v %v", all, err)
	}
	if err := stored.Decode(map[string]any{"count": "x"}, &out); err == nil {
		t.Fatal("a string decodes into an int")
	}
	if err := stored.Decode(map[string]any{"inner": []any{map[string]any{"port": int64(70000)}}}, &out); err == nil {
		t.Fatal("an overflow decodes")
	}
}

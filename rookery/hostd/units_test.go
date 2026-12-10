//go:build linux

package hostd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
)

// TestUnitsFailureReason: Units.list says why it could not list units:
// host.no_systemd on a host without systemd, and host.units_unavailable
// with what systemd said (rookery.hosts.units_failure_reason).
func TestUnitsFailureReason(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "systemctl")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho 'Failed to connect to bus: no such file' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	types := sval.New(conform.Facet(interfaces.Host, "host.test"))
	d := &Daemon{layout: Layout{Single: false}, t: types}
	if _, err := d.listUnits(context.Background(), nil, nil); err == nil {
		t.Fatal("units listed with a failing systemctl")
	} else if detail, ok := types.DetailOf(err); !ok || detail.Reason != "host.units_unavailable" || !detail.Retryable ||
		!strings.Contains(detail.Message, "Failed to connect to bus") {
		t.Fatalf("the failure is %+v (%v)", detail, err)
	}

	single := &Daemon{layout: Layout{Single: true}, t: types}
	_, err := single.listUnits(context.Background(), nil, nil)
	if detail, ok := types.DetailOf(err); !ok || detail.Reason != "host.no_systemd" {
		t.Fatalf("single mode's failure is %+v (%v)", detail, err)
	}
}

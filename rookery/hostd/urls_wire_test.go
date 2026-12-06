//go:build linux

package hostd_test

import (
	"testing"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
)

// A URL is routed on the host's own socket only; what waits for the user
// is for everyone who may use the host.
func TestUrlsOverTheHub(t *testing.T) {
	h := start(t)
	req := h.t.MustStruct("OpenUrl", map[string]any{"url": "https://github.com/login"})
	if _, err := h.call("Urls.open", req); session.Code(err) != status.PermissionDenied {
		t.Fatalf("open over the hub: %v", err)
	}
	res, err := h.call("Urls.pending", nil)
	if err != nil {
		t.Fatalf("pending: %v", err)
	}
	if l, ok := res.([]any); !ok || len(l) != 0 {
		t.Fatalf("pending over the hub: %v", res)
	}
}

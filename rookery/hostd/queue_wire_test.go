//go:build linux

package hostd_test

import (
	"testing"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
)

// A place in the queue is given on the host's own socket only; the
// state of the queue is for everyone who may use the host.
func TestQueueOverTheHub(t *testing.T) {
	h := start(t)
	req := h.t.MustStruct("QueueRequest", map[string]any{"tier": "heavy", "timeoutMs": uint64(60000), "command": "make", "pid": uint64(1)})
	if _, err := h.call("Queue.acquire", req); session.Code(err) != status.PermissionDenied {
		t.Fatalf("acquire over the hub: %v", err)
	}
	f := h.fields(t, "QueueState", h.must(t, "Queue.list", nil))
	if tiers, _ := f["tiers"].([]any); len(tiers) == 0 {
		t.Fatalf("no tiers: %v", f)
	}
}

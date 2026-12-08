package cli

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/install"
)

type recorder struct{ calls []string }

func (r *recorder) Run(_ context.Context, _ io.Reader, name string, args ...string) ([]byte, error) {
	r.calls = append(r.calls, name+" "+strings.Join(args, " "))
	return nil, nil
}

// A restore in a Docker install's container starts the hub again with
// rookery serve, so that it reads the restored files.
func TestSupervisedRestoreRestartsTheHubWithServe(t *testing.T) {
	r := &recorder{}
	h := hubWithServe{r}
	for _, args := range [][]string{{"stop", install.ServeUnit}, {"start", install.ServeUnit}, {"is-active", install.ServeUnit}} {
		if _, err := h.Run(context.Background(), nil, "systemctl", args...); err != nil {
			t.Fatal(err)
		}
	}
	want := "systemctl stop " + install.ServeUnit + "|systemctl restart " + install.HubUnit + "|systemctl start " + install.ServeUnit + "|systemctl is-active " + install.ServeUnit
	if got := strings.Join(r.calls, "|"); got != want {
		t.Errorf("the calls are %s, want %s", got, want)
	}
}

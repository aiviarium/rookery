package hubserver_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/transport"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/hubclient"
	"github.com/aiviarium/rookery/rookery/hubctl"
	"github.com/aiviarium/rookery/rookery/hubserver"
	"github.com/aiviarium/rookery/rookery/internal/platformfake"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/serve"
)

// TestServeOverRealTransports runs `rookery hub` and `rookery serve` as the
// install does, over loopback WebTransport and WebSocket, with the
// bootstrap from the static file. It is the in-process twin of the e2e.
func TestServeOverRealTransports(t *testing.T) {
	for _, tc := range []struct {
		name    string
		breakIt func(e *config.Endpoints)
	}{
		{"webtransport", nil},
		{"websocket fallback", func(e *config.Endpoints) { e.WebTransport = []string{"https://127.0.0.1:1/sparrow/wt"} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			cred := filepath.Join(dir, "bootstrap")
			if err := os.WriteFile(cred, []byte("bootstrap-secret\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			hubDir := filepath.Join(dir, "hub")
			cfg := &config.Hub{Listen: []string{"127.0.0.1:0"},
				Bootstrap: config.Bootstrap{Principal: "user:bootstrap", CredentialFile: cred}}
			if err := os.MkdirAll(hubDir, 0o700); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			ready := make(chan config.Endpoints, 1)
			hubDone := make(chan error, 1)
			go func() {
				hubDone <- hubserver.Run(ctx, hubDir, cfg, testenv.Logger(t), func(e config.Endpoints) { ready <- e })
			}()
			var eps config.Endpoints
			select {
			case eps = <-ready:
			case err := <-hubDone:
				t.Fatal(err)
			case <-ctx.Done():
				t.Fatal("hub not ready")
			}
			dial := hubclient.Local(hubDir)
			if tc.breakIt != nil {
				tc.breakIt(&eps)
				dial = func(ctx context.Context) (transport.Conn, error) { return hubclient.DialEndpoints(ctx, &eps, nil) }
			}
			s := serve.New(serve.Options{Platform: platformfake.New().Open(), Modules: serve.Modules(), Dial: dial, BootstrapCredential: "bootstrap-secret",
				Hub: hubctl.Options{ConfirmWithin: 3 * time.Second, MinInterval: 50 * time.Millisecond, Timeout: 5 * time.Second}, Log: testenv.Logger(t)})
			sctx, scancel := context.WithCancel(ctx)
			serveDone := make(chan error, 1)
			go func() { serveDone <- s.Run(sctx) }()
			select {
			case <-s.Ready():
			case err := <-serveDone:
				t.Fatal(err)
			case <-ctx.Done():
				t.Fatal("rookery serve did not link to the hub")
			}
			if st := s.Status(); !st.Leader || !st.Linked || st.Revision == 0 {
				t.Fatalf("status %+v", st)
			}
			scancel()
			<-serveDone
			cancel()
			if err := <-hubDone; err != nil {
				t.Fatal(err)
			}
		})
	}
}

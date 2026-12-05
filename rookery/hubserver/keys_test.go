package hubserver_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/hub"
	"github.com/aiviarium/sparrow/go/keyauth"
	"github.com/aiviarium/sparrow/go/node"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/hubclient"
	"github.com/aiviarium/rookery/rookery/hubserver"
	"github.com/aiviarium/rookery/rookery/internal/testenv"
	"github.com/aiviarium/rookery/rookery/internal/tlspin"
)

// signIn runs a hub whose bootstrap administrators are the keys, with
// classical as hub.classicalKeys, and signs in with key.
func signIn(t *testing.T, classical string, admins []*keyauth.Key, key *keyauth.Key) error {
	t.Helper()
	dir := t.TempDir()
	hubDir := filepath.Join(dir, "hub")
	if err := os.MkdirAll(hubDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cred := filepath.Join(dir, "bootstrap")
	if err := os.WriteFile(cred, []byte("bootstrap-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var fps []string
	for _, k := range admins {
		fps = append(fps, k.Fingerprint())
	}
	cfg := &config.Hub{Listen: []string{"127.0.0.1:0"}, ClassicalKeys: classical,
		Bootstrap: config.Bootstrap{Principal: "user:bootstrap", CredentialFile: cred, Keys: fps}}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	ready := make(chan config.Endpoints, 1)
	done := make(chan error, 1)
	go func() {
		done <- hubserver.Run(ctx, hubDir, cfg, testenv.Logger(t), func(e config.Endpoints) { ready <- e })
	}()
	var eps config.Endpoints
	select {
	case eps = <-ready:
	case err := <-done:
		t.Fatal(err)
	case <-ctx.Done():
		t.Fatal("hub not ready")
	}
	defer func() {
		cancel()
		<-done
	}()
	pin, err := tlspin.Parse(eps.Pin)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := hubclient.Dial(ctx, eps.Web[0], pin, nil)
	if err != nil {
		t.Fatal(err)
	}
	n := node.New(node.Options{Auth: key.Auth(keyauth.Audience(eps.WebTransport[0]), time.Now())})
	if err := n.Connect(ctx, conn, false); err != nil {
		return err
	}
	defer n.Close()
	if n.Session().PeerFacet("sparrow.hub.admin") == nil {
		t.Errorf("%s does not reach sparrow.hub.admin", key.Principal())
	}
	return nil
}

// A hybrid key in bootstrap.keys signs in as an administrator, and so
// does a classical one until hub.classicalKeys is "refuse", which turns
// away only the classical key.
func TestBootstrapKeys(t *testing.T) {
	classic, err := keyauth.GenerateType(keyauth.Ed25519)
	if err != nil {
		t.Fatal(err)
	}
	hybrid, err := keyauth.GenerateType(keyauth.MLDSA65Ed25519)
	if err != nil {
		t.Fatal(err)
	}
	both := []*keyauth.Key{classic, hybrid}
	for _, c := range []struct {
		name, mode string
		key        *keyauth.Key
		refused    bool
	}{
		{"hybrid by default", "", hybrid, false},
		{"classical by default", "", classic, false},
		{"hybrid when classical keys are refused", "refuse", hybrid, false},
		{"classical refused", "refuse", classic, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := signIn(t, c.mode, both, c.key)
			switch {
			case c.refused && (err == nil || !strings.Contains(err.Error(), hub.RefusedClassicalKey)):
				t.Fatalf("sign-in: %v, want %q", err, hub.RefusedClassicalKey)
			case !c.refused && err != nil:
				t.Fatal(err)
			}
		})
	}
}

func TestClassicalKeysValue(t *testing.T) {
	dir := t.TempDir()
	cred := filepath.Join(dir, "bootstrap")
	if err := os.WriteFile(cred, []byte("s\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"", "accept", "refuse"} {
		o, err := hubserver.Options(&config.Hub{ClassicalKeys: v, Bootstrap: config.Bootstrap{CredentialFile: cred}}, nil, testenv.Logger(t))
		if err != nil || o.ClassicalKeys != v {
			t.Errorf("%q: %v, %q", v, err, o.ClassicalKeys)
		}
	}
}

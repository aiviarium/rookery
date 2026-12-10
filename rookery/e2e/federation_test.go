//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/hubclient"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
)

// linkHubs runs another team's `sparrow hub` in a host's container, which
// mounts the server's hub on the edge with a key of its own
// (sparrow.hub.mounts). Nothing in the server's hub changes but
// Rookery's grants: the admin shares a space with the key, and someone of
// the other hub lists it through that hub's HTTP bridge
// (rookery.hub.ownership.guests_and_programs). A peer link needs a node in
// the server's hub document, which only its bootstrap administrator adds,
// so it has no place here.
func linkHubs(t *testing.T, ctx context.Context, bin, pin string) {
	box := hostBoxes[1]
	const port, guestToken = "7543", "e2e-guest-token"
	in := func(stdin []byte, script string) string {
		t.Helper()
		o, err := run(t, time.Minute, stdin, "incus", "exec", box.name, "--", "sh", "-c", script)
		if err != nil {
			t.Fatalf("in %s: %v\n%s", box.name, err, o)
		}
		return o
	}
	incus(t, "file", "push", "--mode", "0755", sparrowBinary(t, bin), box.name+"/usr/local/bin/sparrow")
	cfg, _ := json.Marshal(map[string]any{
		"listen": []map[string]any{{"addr": box.addr + ":" + port}}, "selfSigned": true, "web": true, "dataDir": "/root/hub-b/data",
		"bootstrap": []map[string]any{{"principal": "user:b-admin", "credentialFile": "/root/hub-b/admin.token"}},
		"tokens":    []map[string]any{{"token": guestToken, "principal": "user:g1"}},
	})
	// The key's seed is the mount's secret.
	in(cfg, `set -e; mkdir -p /root/hub-b && cd /root/hub-b && cat > b.json && head -c 24 /dev/urandom | base64 > admin.token
sparrow key new mount.key >/dev/null
systemd-run --unit rk-hub-b -p WorkingDirectory=/root/hub-b /usr/local/bin/sparrow hub -config b.json -addr-file addrs.json >/dev/null`)
	program := ""
	for _, f := range strings.Fields(in(nil, "sparrow key show /root/hub-b/mount.key")) {
		if strings.HasPrefix(f, "key:") {
			program = f
		}
	}
	var b struct{ WebSocket, Web, CertHash string }
	deadline := time.Now().Add(30 * time.Second)
	for b.Web == "" {
		o, _ := run(t, 10*time.Second, nil, "incus", "exec", box.name, "--", "cat", "/root/hub-b/addrs.json")
		_ = json.Unmarshal([]byte(o), &b)
		if b.Web == "" && time.Now().After(deadline) {
			t.Fatalf("the other hub wrote no addresses within 30 s:\n%s", in(nil, "journalctl -n 30 --no-pager -u rk-hub-b"))
		}
		time.Sleep(500 * time.Millisecond)
	}
	doc, _ := json.Marshal(map[string]any{
		"nodes": map[string]any{
			"office": map[string]any{"link": map[string]any{"mount": map[string]any{"key": map[string]any{"url": edgeHub + "/sparrow/wt", "pin": pin, "secret": "office-key"}}}},
		},
		"grants": []map[string]any{{"principal": "user:g1", "target": "office/rookery.spaces", "level": "use"}},
		"host":   map[string]any{"protocols": []string{"http"}},
	})
	admin := "sparrow admin -url " + b.WebSocket + " -cert-hash " + b.CertHash + " -token-file /root/hub-b/admin.token"
	// The secret is the seed's bytes, which the key file holds in hex.
	seed := strings.Fields(in(nil, "cat /root/hub-b/mount.key"))
	if len(seed) < 2 || program == "" {
		t.Fatalf("the mount's key: %q %q", seed, program)
	}
	raw, err := hex.DecodeString(seed[1])
	if err != nil {
		t.Fatal(err)
	}
	in(raw, "cd /root/hub-b && cat > mount.seed && "+admin+" set-secret office-key @mount.seed >/dev/null")
	in(doc, "cd /root/hub-b && cat > doc.json && "+admin+" commit doc.json >/dev/null")

	// The admin shares a space with the key, through the hub.
	n := asPerson(t, ctx)
	defer n.Close()
	st := sval.New(n.Session().PeerFacet("rookery.spaces"))
	res, err := n.Call(ctx, "rookery.spaces", "Spaces.create", st.MustStruct("CreateSpace", map[string]any{"name": "Launch", "kind": "project"}))
	if err != nil {
		t.Fatalf("create a space: %v", err)
	}
	sp, err := st.Fields("SpaceInfo", res)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := sp["id"].(value.UUID)
	at := sval.New(n.Session().PeerFacet("rookery.access"))
	if _, err := n.Call(ctx, "rookery.access", "Access.grant", at.MustStruct("GrantRequest", map[string]any{
		"resource": "space://" + hex.EncodeToString(id[:]), "principal": program, "level": at.Enum("Level.view")})); err != nil {
		t.Fatalf("share the space with the other hub's key: %v", err)
	}

	// Someone of the other hub sees it there, once the mount is up.
	bridge := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true,
		VerifyConnection: func(cs tls.ConnectionState) error {
			if sum := sha256.Sum256(cs.PeerCertificates[0].Raw); hex.EncodeToString(sum[:]) != b.CertHash {
				return errors.New("not the other hub's certificate")
			}
			return nil
		}}}}
	deadline = time.Now().Add(time.Minute)
	for {
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, b.Web+"/sparrow/call/office/rookery.spaces/list", strings.NewReader("{}"))
		req.Header.Set("Authorization", "Bearer "+guestToken)
		req.Header.Set("Content-Type", "application/json")
		var body []byte
		r, err := bridge.Do(req)
		if err == nil {
			body, _ = io.ReadAll(r.Body)
			r.Body.Close()
			if r.StatusCode == http.StatusOK && bytes.Contains(body, []byte(`"Launch"`)) {
				return
			}
			err = fmt.Errorf("%s: %s", r.Status, body)
		}
		if time.Now().After(deadline) {
			t.Fatalf("the other hub's guest does not see the space through the mount within a minute: %v\n%s", err, in(nil, "journalctl -n 30 --no-pager -u rk-hub-b"))
		}
		time.Sleep(time.Second)
	}
}

// asPerson is a session at the hub as the person the CLI signed in.
func asPerson(t *testing.T, ctx context.Context) *node.Node {
	t.Helper()
	c, _, err := config.LoadClient()
	if err != nil {
		t.Fatal(err)
	}
	h, err := hubclient.New(*c)
	if err != nil {
		t.Fatal(err)
	}
	n, err := h.Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

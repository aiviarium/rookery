//go:build linux

package cli

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
)

func TestBoxOpenToUser(t *testing.T) {
	e, dir := hostEnv(t)
	t.Setenv("ROOKERY_SOCKET", filepath.Join(dir, "rookeryd.sock"))
	code, out, errOut := run(t, e, "box", "open", "--user", "https://github.com/login")
	if code != 0 || out != "" || !strings.Contains(errOut, "box: sent the sign-in to the user (request 1); finish it there.") {
		t.Fatalf("box open: %d %q %s", code, out, errOut)
	}
	h, err := openHost(context.Background(), e, "anvil")
	if err != nil {
		t.Fatal(err)
	}
	defer h.n.Close()
	res, err := h.call(context.Background(), "Urls.pending", nil)
	if err != nil {
		t.Fatal(err)
	}
	l, _ := res.([]any)
	if len(l) != 1 {
		t.Fatalf("pending: %v", res)
	}
	f := h.fields("OpenRequest", l[0])
	if sval.String(f, "url") != "https://github.com/login" || sval.String(f, "account") == "" {
		t.Fatalf("request: %v", f)
	}
	if sval.String(f, "program") == "" {
		t.Fatal("the request does not say which program asked")
	}
}

func TestBoxOpenNeedsOneURL(t *testing.T) {
	if code, _, errOut := run(t, &Env{}, "box", "open"); code == 0 || !strings.Contains(errOut, "box open [--user] URL") {
		t.Fatalf("no URL: %d %s", code, errOut)
	}
}

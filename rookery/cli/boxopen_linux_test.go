//go:build linux

package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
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

// fakeBrowser puts a program named name on PATH and answers its path.
func fakeBrowser(t *testing.T, name string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	return path
}

func TestDesktopBrowserPrefersChrome(t *testing.T) {
	chrome := fakeBrowser(t, "google-chrome")
	argv, ok := desktopBrowser("https://example.com/page")
	if !ok || len(argv) < 2 || argv[len(argv)-1] != "https://example.com/page" || argv[len(argv)-2] != chrome {
		t.Fatalf("desktopBrowser = %q, %v", argv, ok)
	}
}

func TestDesktopBrowserFallsBackToFirefox(t *testing.T) {
	firefox := fakeBrowser(t, "firefox")
	argv, ok := desktopBrowser("https://example.com/page")
	if !ok || len(argv) < 2 || argv[len(argv)-2] != firefox {
		t.Fatalf("desktopBrowser = %q, %v", argv, ok)
	}
}

func TestDesktopBrowserHasNoXdgOpenFallback(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if argv, ok := desktopBrowser("https://example.com/page"); ok || argv != nil {
		t.Fatalf("with no browser installed: %q, %v", argv, ok)
	}
}

func TestDesktopCommandMarksTheBrowser(t *testing.T) {
	fakeBrowser(t, "google-chrome")
	cmd, ok := desktopCommand("https://example.com/page")
	if !ok {
		t.Fatal("no desktop command")
	}
	found := false
	for _, kv := range cmd.Env {
		if kv == openGuard+"=1" {
			found = true
		}
	}
	if !found {
		t.Fatalf("the browser's environment does not carry %s=1: %q", openGuard, cmd.Env)
	}
}

func TestBoxOpenRefusesWhenABrowserStartedIt(t *testing.T) {
	t.Setenv(openGuard, "1")
	code, out, errOut := run(t, &Env{}, "box", "open", "https://example.com/page")
	if code != 1 || out != "" || !strings.Contains(errOut, "box: no desktop browser (google-chrome or firefox) to open URL; open it yourself") {
		t.Fatalf("guarded box open: %d %q %s", code, out, errOut)
	}
}

func TestBoxOpenWithoutABrowser(t *testing.T) {
	e, dir := hostEnv(t)
	t.Setenv("ROOKERY_SOCKET", filepath.Join(dir, "rookeryd.sock"))
	t.Setenv(openGuard, "")
	t.Setenv("PATH", t.TempDir())
	code, out, errOut := run(t, e, "box", "open", "https://example.com/page")
	if code != 1 || out != "" || !strings.Contains(errOut, "box: no desktop browser (google-chrome or firefox) to open URL; open it yourself") {
		t.Fatalf("no browser: %d %q %s", code, out, errOut)
	}
}

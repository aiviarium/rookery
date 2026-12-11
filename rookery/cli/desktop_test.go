package cli

import (
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
)

func TestForwardWithoutPorts(t *testing.T) {
	e, _ := hostEnv(t)
	if code, out, errOut := run(t, e, "forward", "anvil"); code != 0 || !strings.Contains(out, "declares no ports") {
		t.Fatalf("forward: %d %q %s", code, out, errOut)
	}
	if code, _, errOut := run(t, e, "forward", "anvil", "3389"); code == 0 || !strings.Contains(errOut, "no feature on anvil declares port 3389") {
		t.Fatalf("forward 3389: %d %s", code, errOut)
	}
	if code, _, errOut := run(t, e, "desktop", "anvil"); code == 0 || !strings.Contains(errOut, "workstation/remote-desktop") {
		t.Fatalf("desktop: %d %s", code, errOut)
	}
}

func TestRDPClient(t *testing.T) {
	has := func(names ...string) func(string) (string, error) {
		return func(n string) (string, error) {
			for _, x := range names {
				if x == n {
					return "/usr/bin/" + n, nil
				}
			}
			return "", errors.New("not found")
		}
	}
	c, err := findRDPClient("linux", "127.0.0.1:4000", "agent", "pw", "/tmp/a.rdp", has("remmina", "xfreerdp", "sdl-freerdp3"))
	if err != nil || c.name != "sdl-freerdp3" || !c.waits {
		t.Fatalf("FreeRDP 3 first: %+v %v", c, err)
	}
	args := strings.Join(c.cmd.Args, " ")
	for _, a := range []string{"/v:127.0.0.1:4000", "/u:agent", "/p:pw", "/dynamic-resolution", "+clipboard", "/sound"} {
		if !strings.Contains(args, a) {
			t.Errorf("%s lacks %s", args, a)
		}
	}
	if c, err := findRDPClient("linux", "127.0.0.1:4000", "agent", "pw", "/tmp/a.rdp", has("remmina")); err != nil || c.name != "remmina" || c.note == "" {
		t.Fatalf("remmina: %+v %v", c, err)
	}
	if _, err := findRDPClient("linux", "127.0.0.1:4000", "agent", "pw", "/tmp/a.rdp", has()); err == nil {
		t.Fatal("a client without any installed")
	}
	if c, _ := findRDPClient("darwin", "127.0.0.1:4000", "agent", "pw", "/tmp/a.rdp", has()); c.cmd.Args[0] != "open" || c.waits {
		t.Fatalf("macOS: %+v", c)
	}
	if c, _ := findRDPClient("windows", "127.0.0.1:4000", "agent", "pw", "/tmp/a.rdp", has()); c.cmd.Args[0] != "mstsc" || !c.waits {
		t.Fatalf("Windows: %+v", c)
	}
	f := RDPFile("127.0.0.1:4000", "agent")
	for _, l := range []string{"full address:s:127.0.0.1:4000\r\n", "username:s:agent\r\n", "dynamic resolution:i:1\r\n", "redirectclipboard:i:1\r\n"} {
		if !strings.Contains(f, l) {
			t.Errorf("the .rdp file lacks %q", l)
		}
	}
	if strings.Contains(f, "pw") {
		t.Error("the .rdp file holds the password")
	}
}

// Flags after the words, as the usage lines show them, are read as flags.
func TestHostArgTakesFlagsAfterWords(t *testing.T) {
	fs := flags(&Env{Stderr: io.Discard}, "forward")
	listen := fs.String("listen", "127.0.0.1:0", "")
	name, err := hostArg(fs, []string{"anvil", "rdp", "--listen", "127.0.0.1:5000"}, "forward HOST")
	if err != nil || name != "anvil" || *listen != "127.0.0.1:5000" || !slices.Equal(fs.Args(), []string{"rdp"}) {
		t.Fatalf("got %q %q %v, %v", name, *listen, fs.Args(), err)
	}
}

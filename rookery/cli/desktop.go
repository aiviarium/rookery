package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/forward"
)

// Port forwards and the remote desktop: a local port joined to a port on
// a host's loopback that a feature declares, through the hub, with no
// mesh on this machine.

// DesktopCredential is where workstation/remote-desktop keeps its
// username and password, below the agent's home.
const DesktopCredential = ".config/rookery/remote-desktop"

// findPort picks a declared port by number or name.
func findPort(ps []forward.Port, want string) (forward.Port, bool) {
	for _, p := range ps {
		if strconv.FormatUint(p.Port, 10) == want || p.Name == want {
			return p, true
		}
	}
	return forward.Port{}, false
}

func printPorts(e *Env, name string, ps []forward.Port) error {
	if len(ps) == 0 {
		fmt.Fprintf(e.Stdout, "%s declares no ports: apply a feature that does, such as workstation/remote-desktop.\n", name)
		return nil
	}
	tw := tabwriter.NewWriter(e.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "PORT\tNAME\tPROTOCOL\tFEATURE\tLABEL")
	for _, p := range ps {
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%s\n", p.Port, p.Name, p.Protocol, p.Feature, p.Label)
	}
	return tw.Flush()
}

// listen opens the local end of a forward, on the loopback unless addr
// says otherwise.
func listen(addr string) (net.Listener, error) {
	if !strings.Contains(addr, ":") {
		addr = "127.0.0.1:" + addr
	}
	return net.Listen("tcp", addr)
}

func runForward(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "forward")
	local := fs.String("listen", "127.0.0.1:0", "the local address, or a port on 127.0.0.1")
	name, err := hostArg(fs, args, "forward HOST [PORT|NAME]")
	if err != nil {
		return err
	}
	h, err := openHost(ctx, e, name)
	if err != nil {
		return err
	}
	defer h.n.Close()
	ps, err := forward.Ports(ctx, h.n, h.facet)
	if err != nil {
		return callError("list the host's ports", err)
	}
	if fs.NArg() == 0 {
		return printPorts(e, name, ps)
	}
	p, ok := findPort(ps, fs.Arg(0))
	if !ok {
		return fmt.Errorf("no feature on %s declares port %s; `rookery forward %s` lists those that do", name, fs.Arg(0), name)
	}
	ln, err := listen(*local)
	if err != nil {
		return err
	}
	fmt.Fprintf(e.Stderr, "Forwarding %s to port %d on %s (%s), through the hub. Stop with Ctrl-C.\n", ln.Addr(), p.Port, name, p.Label)
	if p.Protocol == "http" {
		fmt.Fprintf(e.Stderr, "Open http://%s/ in a browser.\n", ln.Addr())
	}
	return forward.Serve(ctx, ln, h.n, h.facet, p.Port, func(err error) {
		fmt.Fprintf(e.Stderr, "a connection failed: %v\n", callError("forward", err))
	})
}

// credential reads the remote desktop's username and password from the
// agent's home, through Files.read, which acts as the agent.
func (h *hostConn) credential(ctx context.Context) (user, password string, err error) {
	st, err := h.call(ctx, "Host.status", nil)
	if err != nil {
		return "", "", err
	}
	roots := sval.List(h.fields("HostStatus", st), "roots")
	if len(roots) == 0 {
		return "", "", errors.New("the host has no agent's home to read the password from")
	}
	file := path.Join(sval.String(h.fields("FileRoot", roots[0]), "path"), DesktopCredential)
	cctx, cancel := context.WithTimeout(ctx, CallTimeout)
	defer cancel()
	cc, err := h.n.Open(cctx, h.facet, "Files.read", h.t.MustStruct("ReadRequest", map[string]any{"path": file}), nil)
	if err != nil {
		return "", "", callError("read the password", err)
	}
	res, err := cc.Response(cctx)
	if err != nil {
		if session.Code(err) == status.NotFound {
			return "", "", fmt.Errorf("%s is missing: apply the host's profile again, which makes it", file)
		}
		return "", "", callError("read the password", err)
	}
	tok, _ := h.fields("FileData", res)["data"].(value.Token)
	sc := bufio.NewScanner(cc.Reader(uint64(tok)))
	for sc.Scan() {
		k, v, _ := strings.Cut(sc.Text(), "=")
		switch k {
		case "username":
			user = v
		case "password":
			password = v
		}
	}
	if err := sc.Err(); err != nil {
		return "", "", err
	}
	if user == "" || password == "" {
		return "", "", fmt.Errorf("%s holds no username and password", file)
	}
	return user, password, nil
}

// RDPFile is a .rdp file for a forward: the clients of Windows and macOS
// open it, and FreeRDP and Remmina read it too.
func RDPFile(addr, user string) string {
	return strings.Join([]string{
		"full address:s:" + addr,
		"username:s:" + user,
		// The certificate is xrdp's own, and the hub already checked
		// who is at the other end.
		"authentication level:i:0",
		"prompt for credentials:i:0",
		"screen mode id:i:1",
		"dynamic resolution:i:1",
		"smart sizing:i:0",
		"redirectclipboard:i:1",
		"audiomode:i:0",
		"autoreconnection enabled:i:1",
		"",
	}, "\r\n")
}

// rdpClient is how this system opens an RDP connection to addr.
type rdpClient struct {
	name string
	cmd  *exec.Cmd
	// waits: the forward lasts as long as the program runs.
	waits bool
	// note says what the person still has to do.
	note string
}

// freeRDP are FreeRDP's programs, newest first.
var freeRDP = []string{"sdl-freerdp3", "xfreerdp3", "wlfreerdp3", "xfreerdp", "wlfreerdp", "sdl-freerdp"}

// findRDPClient picks the system's RDP client. lookPath is exec.LookPath
// but for tests.
func findRDPClient(goos, addr, user, password, rdpFile string, lookPath func(string) (string, error)) (*rdpClient, error) {
	switch goos {
	case "windows":
		// mstsc takes the password from the credential manager.
		host, _, _ := net.SplitHostPort(addr)
		note := ""
		if p, err := lookPath("cmdkey"); err == nil {
			_ = exec.Command(p, "/generic:TERMSRV/"+host, "/user:"+user, "/pass:"+password).Run()
		} else {
			note = "Log in with the password above."
		}
		return &rdpClient{name: "mstsc", cmd: exec.Command("mstsc", rdpFile), waits: true, note: note}, nil
	case "darwin":
		// Windows App (or Microsoft Remote Desktop) opens .rdp files.
		note := "Log in with the password above."
		if p, err := lookPath("pbcopy"); err == nil {
			c := exec.Command(p)
			c.Stdin = strings.NewReader(password)
			if c.Run() == nil {
				note = "The password is on the clipboard: paste it when Windows App asks."
			}
		}
		return &rdpClient{name: "Windows App", cmd: exec.Command("open", rdpFile), note: note}, nil
	}
	for _, n := range freeRDP {
		if p, err := lookPath(n); err == nil {
			return &rdpClient{name: n, cmd: exec.Command(p, "/v:"+addr, "/u:"+user, "/p:"+password, "/cert:ignore",
				"/dynamic-resolution", "+clipboard", "/sound", "+auto-reconnect", "/size:1600x900"), waits: true}, nil
		}
	}
	if p, err := lookPath("remmina"); err == nil {
		return &rdpClient{name: "remmina", cmd: exec.Command(p, "-c", rdpFile), waits: true, note: "Log in with the password above."}, nil
	}
	return nil, errors.New("no RDP client found: install FreeRDP (xfreerdp3 or sdl-freerdp3) or Remmina")
}

func runDesktop(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "desktop")
	local := fs.String("listen", "127.0.0.1:0", "the local address, or a port on 127.0.0.1")
	printOnly := fs.Bool("print", false, "only forward, and print how to connect; start no client")
	name, err := hostArg(fs, args, "desktop HOST")
	if err != nil {
		return err
	}
	h, err := openHost(ctx, e, name)
	if err != nil {
		return err
	}
	defer h.n.Close()
	ps, err := forward.Ports(ctx, h.n, h.facet)
	if err != nil {
		return callError("list the host's ports", err)
	}
	var p forward.Port
	for _, x := range ps {
		if x.Protocol == "rdp" {
			p = x
			break
		}
	}
	if p.Port == 0 {
		return fmt.Errorf("%s has no remote desktop: add workstation/remote-desktop to its profile and apply it", name)
	}
	user, password, err := h.credential(ctx)
	if err != nil {
		return err
	}
	ln, err := listen(*local)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	served := make(chan error, 1)
	go func() {
		served <- forward.Serve(ctx, ln, h.n, h.facet, p.Port, func(err error) {
			fmt.Fprintf(e.Stderr, "a connection failed: %v\n", callError("forward", err))
		})
	}()
	addr := ln.Addr().String()
	dir, err := os.MkdirTemp("", "rookery-desktop-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	rdp := filepath.Join(dir, name+".rdp")
	if err := os.WriteFile(rdp, []byte(RDPFile(addr, user)), 0o600); err != nil {
		return err
	}
	fmt.Fprintf(e.Stderr, "The remote desktop of %s is at %s, through the hub. Stop with Ctrl-C.\n", name, addr)
	var c *rdpClient
	if !*printOnly {
		c, err = findRDPClient(runtime.GOOS, addr, user, password, rdp, exec.LookPath)
		if err != nil {
			fmt.Fprintf(e.Stderr, "%v.\n", err)
		}
	}
	if c == nil || c.note != "" {
		fmt.Fprintf(e.Stdout, "Address   %s\nUsername  %s\nPassword  %s\nRDP file  %s\n", addr, user, password, rdp)
	}
	if c == nil {
		return <-served
	}
	if c.note != "" {
		fmt.Fprintln(e.Stderr, c.note)
	}
	fmt.Fprintf(e.Stderr, "Starting %s.\n", c.name)
	c.cmd.Stdout, c.cmd.Stderr = e.Stderr, e.Stderr
	if err := c.cmd.Start(); err != nil {
		return fmt.Errorf("start %s: %w", c.name, err)
	}
	if !c.waits {
		return <-served
	}
	done := make(chan error, 1)
	go func() { done <- c.cmd.Wait() }()
	select {
	case err := <-done:
		cancel()
		if err != nil {
			fmt.Fprintf(e.Stderr, "%s ended: %v\n", c.name, err)
		}
		return nil
	case err := <-served:
		return err
	}
}

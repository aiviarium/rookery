// Package incus is the Incus provisioner: Incus containers and virtual
// machines, made through the Incus REST API on its unix socket (or at an
// HTTPS address with a client certificate), with no SSH. Engine is the
// part of the API it uses; Client speaks it to a real Incus, and
// machine/incus/fakeincus is a fake of it that the contract tests
// (machine/enginetest) hold to the same cases.
package incus

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// DefaultSocket is where Incus listens locally. Some systems put it at
// /run/incus/unix.socket instead, which LocalSocket finds.
const DefaultSocket = "/var/lib/incus/unix.socket"

// LocalSocket is the local socket: $INCUS_SOCKET, or the first of
// DefaultSocket and /run/incus/unix.socket that is there.
func LocalSocket() string {
	if s := os.Getenv("INCUS_SOCKET"); s != "" {
		return s
	}
	for _, s := range []string{DefaultSocket, "/run/incus/unix.socket"} {
		if _, err := os.Stat(s); err == nil {
			return s
		}
	}
	return DefaultSocket
}

// Instance types.
const (
	Container      = "container"
	VirtualMachine = "virtual-machine"
)

// ErrNotFound is an instance, profile or image Incus does not have.
var ErrNotFound = errors.New("not found")

// Instance is an instance as Incus lists it.
type Instance struct {
	Name        string            `json:"name"`
	Type        string            `json:"type"`
	Status      string            `json:"status"` // Running, Stopped, …
	Description string            `json:"description"`
	Config      map[string]string `json:"config"`
	Profiles    []string          `json:"profiles"`
}

// Running reports whether it runs.
func (i Instance) Running() bool { return i.Status == "Running" }

// State is an instance's state: whether it runs, and its addresses.
type State struct {
	Status string
	// Addresses are its global IPv4 addresses, by interface, lo left out.
	Addresses []string
}

// Source is the image an instance starts from: a local alias, or an alias
// on a simplestreams server such as images.linuxcontainers.org.
type Source struct {
	Alias    string `json:"alias,omitempty"`
	Server   string `json:"server,omitempty"`
	Protocol string `json:"protocol,omitempty"`
}

// NewInstance is an instance to make.
type NewInstance struct {
	Name        string
	Type        string
	Description string
	Source      Source
	Config      map[string]string
	Devices     map[string]map[string]string
	Profiles    []string
}

// Profile is a profile.
type Profile struct {
	Name        string                       `json:"name"`
	Description string                       `json:"description"`
	Config      map[string]string            `json:"config"`
	Devices     map[string]map[string]string `json:"devices"`
}

// Image is a local image.
type Image struct {
	Fingerprint string
	Aliases     []string
	Type        string // container or virtual-machine
	Description string
	Properties  map[string]string
}

// Server is what Incus says of itself.
type Server struct {
	Version string
	Drivers []string // lxc, qemu
	Project string
}

// Pool is a storage pool.
type Pool struct{ Name, Driver, Source string }

// ExecIO is a command's input and output.
type ExecIO struct {
	Env    map[string]string
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
}

// Engine is the part of the Incus API the provisioner uses.
type Engine interface {
	Server(ctx context.Context) (Server, error)
	Instances(ctx context.Context) ([]Instance, error)
	Instance(ctx context.Context, name string) (Instance, error)
	Create(ctx context.Context, n NewInstance) error
	// SetState starts or stops an instance (action start or stop).
	SetState(ctx context.Context, name, action string, force bool) error
	Delete(ctx context.Context, name string) error
	State(ctx context.Context, name string) (State, error)
	Exec(ctx context.Context, name string, cmd []string, io ExecIO) (int, error)
	Push(ctx context.Context, name, path string, mode os.FileMode, data io.Reader) error
	Profile(ctx context.Context, name string) (Profile, error)
	CreateProfile(ctx context.Context, p Profile) error
	Images(ctx context.Context) ([]Image, error)
	Pools(ctx context.Context) ([]Pool, error)
	// Console is the instance's console log.
	Console(ctx context.Context, name string) (string, error)
}

// Options say where Incus is.
type Options struct {
	// Socket is the unix socket (default DefaultSocket), unless Server is
	// set.
	Socket string
	// Server is an HTTPS address of the API, such as
	// https://192.0.2.10:8443, reached with the client certificate.
	Server     string
	ClientCert []byte
	ClientKey  []byte
	// ServerCert pins the server's certificate; nil trusts the system's
	// roots.
	ServerCert []byte
	Project    string
	// Timeout bounds every call but Exec (default 2 min).
	Timeout time.Duration
}

// Client speaks the Incus REST API.
type Client struct {
	o    Options
	base string
	hc   *http.Client
	// ws is the client the websockets of exec use: no overall timeout.
	ws *http.Client
}

// New makes a client. It does not dial yet.
func New(o Options) (*Client, error) {
	if o.Timeout == 0 {
		o.Timeout = 2 * time.Minute
	}
	if o.Project == "" {
		o.Project = "default"
	}
	tr := &http.Transport{ResponseHeaderTimeout: o.Timeout, MaxIdleConns: 4, IdleConnTimeout: 30 * time.Second}
	base := "http://incus"
	if o.Server != "" {
		u, err := url.Parse(o.Server)
		if err != nil || u.Scheme != "https" || u.Host == "" {
			return nil, fmt.Errorf("the Incus server %q is no https:// address", o.Server)
		}
		tc := &tls.Config{MinVersion: tls.VersionTLS12}
		if len(o.ClientCert) > 0 {
			kp, err := tls.X509KeyPair(o.ClientCert, o.ClientKey)
			if err != nil {
				return nil, fmt.Errorf("the client certificate for Incus: %w", err)
			}
			tc.Certificates = []tls.Certificate{kp}
		}
		if len(o.ServerCert) > 0 {
			pool := x509.NewCertPool()
			if !pool.AppendCertsFromPEM(o.ServerCert) {
				return nil, errors.New("the Incus server's certificate is no PEM certificate")
			}
			tc.RootCAs = pool
			// Incus's own certificate names no host; the pin is the check.
			tc.InsecureSkipVerify = true //nolint:gosec // checked against the pinned certificate below
			tc.VerifyPeerCertificate = func(raw [][]byte, _ [][]*x509.Certificate) error {
				for _, c := range raw {
					cert, err := x509.ParseCertificate(c)
					if err != nil {
						return err
					}
					if _, err := cert.Verify(x509.VerifyOptions{Roots: pool}); err == nil {
						return nil
					}
				}
				return errors.New("the Incus server's certificate is not the pinned one")
			}
		}
		tr.TLSClientConfig = tc
		base = strings.TrimRight(o.Server, "/")
	} else {
		if o.Socket == "" {
			o.Socket = LocalSocket()
		}
		sock := o.Socket
		tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sock)
		}
	}
	return &Client{o: o, base: base, hc: &http.Client{Transport: tr, Timeout: o.Timeout}, ws: &http.Client{Transport: tr}}, nil
}

// Where says where the client reaches Incus, for messages.
func (c *Client) Where() string {
	if c.o.Server != "" {
		return c.o.Server
	}
	return c.o.Socket
}

type envelope struct {
	Type       string          `json:"type"`
	StatusCode int             `json:"status_code"`
	Error      string          `json:"error"`
	ErrorCode  int             `json:"error_code"`
	Operation  string          `json:"operation"`
	Metadata   json.RawMessage `json:"metadata"`
}

type apiError struct {
	code int
	msg  string
}

func (e *apiError) Error() string { return e.msg }
func (e *apiError) Is(t error) bool {
	return t == ErrNotFound && e.code == http.StatusNotFound
}

func (c *Client) url(path string, q url.Values) string {
	if q == nil {
		q = url.Values{}
	}
	q.Set("project", c.o.Project)
	return c.base + path + "?" + q.Encode()
}

// do sends a request and reads its envelope; an async answer is waited
// for.
func (c *Client) do(ctx context.Context, method, path string, q url.Values, body any, hdr http.Header, out any) error {
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case io.Reader:
		rd = b
	default:
		j, err := json.Marshal(b)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(j)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.url(path, q), rd)
	if err != nil {
		return err
	}
	for k, v := range hdr {
		req.Header[k] = v
	}
	if rd != nil && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return c.unreachable(err)
	}
	defer resp.Body.Close()
	var env envelope
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(&env); err != nil {
		return fmt.Errorf("incus %s %s: %d, and no answer: %w", method, path, resp.StatusCode, err)
	}
	if env.Type == "error" || resp.StatusCode >= 400 {
		code := env.ErrorCode
		if code == 0 {
			code = resp.StatusCode
		}
		return &apiError{code: code, msg: "incus: " + env.Error}
	}
	if env.Type == "async" {
		return c.wait(ctx, env.Operation, out)
	}
	if out != nil && len(env.Metadata) > 0 {
		return json.Unmarshal(env.Metadata, out)
	}
	return nil
}

func (c *Client) unreachable(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return fmt.Errorf("the Incus server does not answer at %s: %w", c.Where(), err)
}

type operation struct {
	ID         string          `json:"id"`
	Status     string          `json:"status"`
	StatusCode int             `json:"status_code"`
	Err        string          `json:"err"`
	Metadata   json.RawMessage `json:"metadata"`
}

// wait waits for an operation, in steps of at most 30 s, until ctx ends.
func (c *Client) wait(ctx context.Context, op string, out any) error {
	path := strings.TrimPrefix(op, "/1.0")
	if i := strings.IndexByte(path, '?'); i >= 0 {
		path = path[:i]
	}
	for {
		var o operation
		q := url.Values{"timeout": {"30"}}
		wctx, cancel := context.WithTimeout(ctx, 40*time.Second)
		req, err := http.NewRequestWithContext(wctx, http.MethodGet, c.url("/1.0"+path+"/wait", q), nil)
		if err != nil {
			cancel()
			return err
		}
		resp, err := c.ws.Do(req)
		if err != nil {
			cancel()
			return c.unreachable(err)
		}
		var env envelope
		err = json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&env)
		resp.Body.Close()
		cancel()
		if err != nil {
			return fmt.Errorf("incus: waiting for %s: %w", op, err)
		}
		if env.Type == "error" {
			return &apiError{code: env.ErrorCode, msg: "incus: " + env.Error}
		}
		if err := json.Unmarshal(env.Metadata, &o); err != nil {
			return err
		}
		switch o.Status {
		case "Success":
			if out != nil && len(o.Metadata) > 0 && string(o.Metadata) != "null" {
				return json.Unmarshal(o.Metadata, out)
			}
			return nil
		case "Failure", "Cancelled":
			return &apiError{code: o.StatusCode, msg: "incus: " + o.Err}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
	}
}

// Server is what Incus says of itself.
func (c *Client) Server(ctx context.Context) (Server, error) {
	var m struct {
		Environment struct {
			ServerVersion string `json:"server_version"`
			Driver        string `json:"driver"`
			Project       string `json:"project"`
		} `json:"environment"`
		Auth string `json:"auth"`
	}
	if err := c.do(ctx, http.MethodGet, "/1.0", nil, nil, nil, &m); err != nil {
		return Server{}, err
	}
	if m.Auth != "" && m.Auth != "trusted" {
		return Server{}, fmt.Errorf("the Incus server at %s does not trust this client (%s): add its certificate with incus config trust add-certificate", c.Where(), m.Auth)
	}
	s := Server{Version: m.Environment.ServerVersion, Project: c.o.Project}
	for _, d := range strings.Split(m.Environment.Driver, "|") {
		if d = strings.TrimSpace(d); d != "" {
			s.Drivers = append(s.Drivers, d)
		}
	}
	return s, nil
}

// Instances lists the project's instances.
func (c *Client) Instances(ctx context.Context) ([]Instance, error) {
	var out []Instance
	err := c.do(ctx, http.MethodGet, "/1.0/instances", url.Values{"recursion": {"1"}}, nil, nil, &out)
	return out, err
}

// Instance is one instance.
func (c *Client) Instance(ctx context.Context, name string) (Instance, error) {
	var out Instance
	err := c.do(ctx, http.MethodGet, "/1.0/instances/"+url.PathEscape(name), nil, nil, nil, &out)
	return out, err
}

// Create makes an instance, stopped.
func (c *Client) Create(ctx context.Context, n NewInstance) error {
	src := map[string]any{"type": "image", "alias": n.Source.Alias}
	if n.Source.Server != "" {
		src["server"], src["mode"] = n.Source.Server, "pull"
		src["protocol"] = n.Source.Protocol
		if n.Source.Protocol == "" {
			src["protocol"] = "simplestreams"
		}
	}
	body := map[string]any{"name": n.Name, "type": n.Type, "source": src, "config": n.Config, "devices": n.Devices,
		"profiles": n.Profiles, "description": n.Description}
	if n.Config == nil {
		body["config"] = map[string]string{}
	}
	if n.Devices == nil {
		body["devices"] = map[string]any{}
	}
	return c.do(ctx, http.MethodPost, "/1.0/instances", nil, body, nil, nil)
}

// SetState starts or stops an instance.
func (c *Client) SetState(ctx context.Context, name, action string, force bool) error {
	return c.do(ctx, http.MethodPut, "/1.0/instances/"+url.PathEscape(name)+"/state", nil,
		map[string]any{"action": action, "timeout": 30, "force": force}, nil, nil)
}

// Delete removes a stopped instance.
func (c *Client) Delete(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodDelete, "/1.0/instances/"+url.PathEscape(name), nil, nil, nil, nil)
}

// State is an instance's state.
func (c *Client) State(ctx context.Context, name string) (State, error) {
	var m struct {
		Status  string `json:"status"`
		Network map[string]struct {
			Addresses []struct {
				Family  string `json:"family"`
				Address string `json:"address"`
				Scope   string `json:"scope"`
			} `json:"addresses"`
		} `json:"network"`
	}
	if err := c.do(ctx, http.MethodGet, "/1.0/instances/"+url.PathEscape(name)+"/state", nil, nil, nil, &m); err != nil {
		return State{}, err
	}
	st := State{Status: m.Status}
	names := make([]string, 0, len(m.Network))
	for n := range m.Network {
		names = append(names, n)
	}
	sortStrings(names)
	for _, n := range names {
		if n == "lo" || strings.HasPrefix(n, "nebula") || strings.HasPrefix(n, "docker") || strings.HasPrefix(n, "incusbr") {
			continue
		}
		for _, a := range m.Network[n].Addresses {
			if a.Family == "inet" && a.Scope == "global" {
				st.Addresses = append(st.Addresses, a.Address)
			}
		}
	}
	return st, nil
}

// Push writes a file into an instance, as root.
func (c *Client) Push(ctx context.Context, name, path string, mode os.FileMode, data io.Reader) error {
	h := http.Header{}
	h.Set("Content-Type", "application/octet-stream")
	h.Set("X-Incus-type", "file")
	h.Set("X-Incus-mode", fmt.Sprintf("%04o", mode.Perm()))
	h.Set("X-Incus-uid", "0")
	h.Set("X-Incus-gid", "0")
	h.Set("X-Incus-write", "overwrite")
	return c.do(ctx, http.MethodPost, "/1.0/instances/"+url.PathEscape(name)+"/files", url.Values{"path": {path}}, data, h, nil)
}

// Profile is one profile.
func (c *Client) Profile(ctx context.Context, name string) (Profile, error) {
	var p Profile
	err := c.do(ctx, http.MethodGet, "/1.0/profiles/"+url.PathEscape(name), nil, nil, nil, &p)
	return p, err
}

// CreateProfile makes a profile.
func (c *Client) CreateProfile(ctx context.Context, p Profile) error {
	if p.Config == nil {
		p.Config = map[string]string{}
	}
	return c.do(ctx, http.MethodPost, "/1.0/profiles", nil, p, nil, nil)
}

// Images are the project's images.
func (c *Client) Images(ctx context.Context) ([]Image, error) {
	var raw []struct {
		Fingerprint string            `json:"fingerprint"`
		Type        string            `json:"type"`
		Properties  map[string]string `json:"properties"`
		Aliases     []struct {
			Name string `json:"name"`
		} `json:"aliases"`
	}
	if err := c.do(ctx, http.MethodGet, "/1.0/images", url.Values{"recursion": {"1"}}, nil, nil, &raw); err != nil {
		return nil, err
	}
	out := make([]Image, 0, len(raw))
	for _, r := range raw {
		im := Image{Fingerprint: r.Fingerprint, Type: r.Type, Properties: r.Properties, Description: r.Properties["description"]}
		for _, a := range r.Aliases {
			im.Aliases = append(im.Aliases, a.Name)
		}
		out = append(out, im)
	}
	return out, nil
}

// Pools are the storage pools.
func (c *Client) Pools(ctx context.Context) ([]Pool, error) {
	var raw []struct {
		Name   string            `json:"name"`
		Driver string            `json:"driver"`
		Config map[string]string `json:"config"`
	}
	if err := c.do(ctx, http.MethodGet, "/1.0/storage-pools", url.Values{"recursion": {"1"}}, nil, nil, &raw); err != nil {
		return nil, err
	}
	out := make([]Pool, 0, len(raw))
	for _, r := range raw {
		out = append(out, Pool{Name: r.Name, Driver: r.Driver, Source: r.Config["source"]})
	}
	return out, nil
}

// Console is the instance's console log.
func (c *Client) Console(ctx context.Context, name string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url("/1.0/instances/"+url.PathEscape(name)+"/console", nil), nil)
	if err != nil {
		return "", err
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return "", c.unreachable(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode == http.StatusNotFound {
		return "", &apiError{code: 404, msg: "incus: no instance " + name}
	}
	if resp.StatusCode >= 400 {
		var env envelope
		if json.Unmarshal(b, &env) == nil && env.Error != "" {
			return "", &apiError{code: resp.StatusCode, msg: "incus: " + env.Error}
		}
		return "", &apiError{code: resp.StatusCode, msg: "incus: " + strings.TrimSpace(string(b))}
	}
	return string(b), nil
}

// Exec runs a command in an instance, with websockets for its standard
// input, output and error, and answers its exit status.
func (c *Client) Exec(ctx context.Context, name string, cmd []string, x ExecIO) (int, error) {
	env := x.Env
	if env == nil {
		env = map[string]string{}
	}
	if _, ok := env["PATH"]; !ok {
		env["PATH"] = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
	}
	body := map[string]any{"command": cmd, "environment": env, "wait-for-websocket": true, "interactive": false,
		"record-output": false, "width": 0, "height": 0}
	j, _ := json.Marshal(body)
	cctx, cancel := context.WithTimeout(ctx, c.o.Timeout)
	req, err := http.NewRequestWithContext(cctx, http.MethodPost, c.url("/1.0/instances/"+url.PathEscape(name)+"/exec", nil), bytes.NewReader(j))
	if err != nil {
		cancel()
		return -1, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.hc.Do(req)
	if err != nil {
		cancel()
		return -1, c.unreachable(err)
	}
	var e envelope
	err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&e)
	resp.Body.Close()
	cancel()
	if err != nil {
		return -1, err
	}
	if e.Type == "error" {
		return -1, &apiError{code: e.ErrorCode, msg: "incus: " + e.Error}
	}
	var op struct {
		ID       string `json:"id"`
		Metadata struct {
			Fds map[string]string `json:"fds"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(e.Metadata, &op); err != nil {
		return -1, err
	}
	opPath := "/1.0/operations/" + op.ID
	dial := func(fd string) (*websocket.Conn, error) {
		u := strings.Replace(c.url(opPath+"/websocket", url.Values{"secret": {op.Metadata.Fds[fd]}}), "http", "ws", 1)
		dctx, dcancel := context.WithTimeout(ctx, 30*time.Second)
		defer dcancel()
		ws, _, err := websocket.Dial(dctx, u, &websocket.DialOptions{HTTPClient: c.ws})
		if err != nil {
			return nil, fmt.Errorf("incus exec: the websocket %s: %w", fd, err)
		}
		ws.SetReadLimit(-1)
		return ws, nil
	}
	// Incus waits for every websocket before it starts the command.
	conns := map[string]*websocket.Conn{}
	for _, fd := range []string{"control", "0", "1", "2"} {
		ws, err := dial(fd)
		if err != nil {
			for _, w := range conns {
				_ = w.CloseNow()
			}
			return -1, err
		}
		conns[fd] = ws
	}
	defer func() {
		for _, w := range conns {
			_ = w.CloseNow()
		}
	}()
	var wg sync.WaitGroup
	read := func(ws *websocket.Conn, w io.Writer) {
		defer wg.Done()
		for {
			_, b, err := ws.Read(ctx)
			if err != nil || len(b) == 0 {
				return
			}
			if w != nil {
				_, _ = w.Write(b)
			}
		}
	}
	wg.Add(2)
	go read(conns["1"], x.Stdout)
	go read(conns["2"], x.Stderr)
	go func() {
		ws := conns["0"]
		if x.Stdin != nil {
			buf := make([]byte, 32<<10)
			for {
				n, err := x.Stdin.Read(buf)
				if n > 0 {
					if werr := ws.Write(ctx, websocket.MessageBinary, buf[:n]); werr != nil {
						return
					}
				}
				if err != nil {
					break
				}
			}
		}
		// The end of standard input.
		_ = ws.Close(websocket.StatusNormalClosure, "")
	}()
	var done struct {
		Return *int `json:"return"`
	}
	werr := c.wait(ctx, opPath, &done)
	wg.Wait()
	if werr != nil {
		return -1, werr
	}
	if done.Return == nil {
		return -1, errors.New("incus exec ended without an exit status")
	}
	return *done.Return, nil
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// IsNotFound reports whether err is ErrNotFound.
func IsNotFound(err error) bool { return errors.Is(err, ErrNotFound) }

var _ = strconv.Itoa

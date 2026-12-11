// Package docker is the Docker provisioner: containers that become
// hosts (a systemd container from the machine image), made through the
// Docker Engine API on its unix socket, with no SSH. Engine is the part
// of the API it uses; Client speaks it to a real engine, and
// machine/docker/fakedocker is a fake of it that the contract tests
// (machine/enginetest) hold to the same cases.
package docker

import (
	"archive/tar"
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"
)

// DefaultSocket is where Docker listens locally.
const DefaultSocket = "/var/run/docker.sock"

// apiVersion is the Engine API version asked for: Docker 25 and later.
const apiVersion = "v1.44"

// ErrNotFound is a container or image the engine does not have.
var ErrNotFound = errors.New("not found")

// Container is a container as the engine lists it.
type Container struct {
	Privileged bool // from Inspect
	ID         string
	Name       string
	Image      string
	State      string // created, running, exited, …
	Labels     map[string]string
	// Addresses are its IPv4 addresses on its networks.
	Addresses []string
	// Ports are its published ports: container port to host port.
	Ports []Port
}

// Port is a published port.
type Port struct {
	Private  uint16
	Public   uint16
	HostIP   string
	Protocol string
}

// Running reports whether it runs.
func (c Container) Running() bool { return c.State == "running" }

// NewContainer is a container to make.
type NewContainer struct {
	Name        string
	Image       string
	Cmd         []string
	Env         []string
	Labels      map[string]string
	Hostname    string
	SecurityOpt []string
	// CgroupnsPrivate gives it a cgroup tree of its own, for systemd.
	CgroupnsPrivate bool
	Tmpfs           []string
	StopSignal      string
	Network         string
	// Runtime is the container runtime's name, such as sysbox-runc; empty
	// uses Docker's default.
	Runtime  string
	NanoCPUs int64
	Memory   int64
	Devices  []string
	CapAdd   []string
	// Restart is the restart policy's name, such as unless-stopped; empty
	// is Docker's default, no.
	Restart string
}

// Engine is the part of the Docker Engine API the provisioner uses.
type Engine interface {
	Version(ctx context.Context) (string, error)
	// Containers lists the containers with all these labels, stopped ones
	// too.
	Containers(ctx context.Context, labels map[string]string) ([]Container, error)
	Inspect(ctx context.Context, name string) (Container, error)
	Create(ctx context.Context, n NewContainer) (string, error)
	Start(ctx context.Context, id string) error
	Stop(ctx context.Context, id string) error
	Remove(ctx context.Context, id string) error
	Exec(ctx context.Context, id string, cmd []string, stdin io.Reader, stdout, stderr io.Writer) (int, error)
	// Copy writes one file into a container.
	Copy(ctx context.Context, id, path string, mode os.FileMode, data []byte) error
	HasImage(ctx context.Context, ref string) (bool, error)
	// Build builds an image from a tar build context, with the stage
	// target, and tags it; log gets the build's output.
	Build(ctx context.Context, tag, target string, context []byte, log io.Writer) error
	// Pull pulls an image, REPO:TAG, from its registry.
	Pull(ctx context.Context, ref string) error
	Logs(ctx context.Context, id string, tail int, follow bool, w io.Writer) error
	// Networks are the networks' names, but Compose projects' own.
	Networks(ctx context.Context) ([]string, error)
}

// Client speaks the Docker Engine API on a unix socket.
type Client struct {
	sock string
	hc   *http.Client
	long *http.Client
}

// NewClient makes a client for the socket (default DefaultSocket).
func NewClient(sock string) *Client {
	if sock == "" {
		sock = DefaultSocket
	}
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", sock)
	}, MaxIdleConns: 4, IdleConnTimeout: 30 * time.Second}
	return &Client{sock: sock, hc: &http.Client{Transport: tr, Timeout: 2 * time.Minute}, long: &http.Client{Transport: tr}}
}

// Where says where the engine is, for messages.
func (c *Client) Where() string { return "unix://" + c.sock }

type apiError struct {
	code int
	msg  string
}

func (e *apiError) Error() string   { return e.msg }
func (e *apiError) Is(t error) bool { return t == ErrNotFound && e.code == http.StatusNotFound }

func (c *Client) req(ctx context.Context, hc *http.Client, method, p string, q url.Values, body io.Reader, ctype string) (*http.Response, error) {
	u := "http://docker/" + apiVersion + p
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, err
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	resp, err := hc.Do(req)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		return nil, fmt.Errorf("the Docker engine does not answer at %s: %w", c.Where(), err)
	}
	if resp.StatusCode >= 400 {
		defer resp.Body.Close()
		var m struct {
			Message string `json:"message"`
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if json.Unmarshal(b, &m) != nil || m.Message == "" {
			m.Message = strings.TrimSpace(string(b))
		}
		return nil, &apiError{code: resp.StatusCode, msg: "docker: " + m.Message}
	}
	return resp, nil
}

func (c *Client) call(ctx context.Context, method, p string, q url.Values, in, out any) error {
	var body io.Reader
	ctype := ""
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body, ctype = bytes.NewReader(b), "application/json"
	}
	resp, err := c.req(ctx, c.hc, method, p, q, body, ctype)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// Version is the engine's version.
func (c *Client) Version(ctx context.Context) (string, error) {
	var v struct{ Version string }
	err := c.call(ctx, http.MethodGet, "/version", nil, nil, &v)
	return v.Version, err
}

type summary struct {
	ID     string            `json:"Id"`
	Names  []string          `json:"Names"`
	Image  string            `json:"Image"`
	State  string            `json:"State"`
	Labels map[string]string `json:"Labels"`
	Ports  []struct {
		IP          string `json:"IP"`
		PrivatePort uint16 `json:"PrivatePort"`
		PublicPort  uint16 `json:"PublicPort"`
		Type        string `json:"Type"`
	} `json:"Ports"`
	NetworkSettings struct {
		Networks map[string]struct {
			IPAddress string `json:"IPAddress"`
		} `json:"Networks"`
	} `json:"NetworkSettings"`
}

func (s summary) container() Container {
	c := Container{ID: s.ID, Image: s.Image, State: s.State, Labels: s.Labels}
	if len(s.Names) > 0 {
		c.Name = strings.TrimPrefix(s.Names[0], "/")
	}
	for _, n := range sortedKeys(s.NetworkSettings.Networks) {
		if a := s.NetworkSettings.Networks[n].IPAddress; a != "" {
			c.Addresses = append(c.Addresses, a)
		}
	}
	for _, p := range s.Ports {
		if p.PublicPort != 0 {
			c.Ports = append(c.Ports, Port{Private: p.PrivatePort, Public: p.PublicPort, HostIP: p.IP, Protocol: p.Type})
		}
	}
	return c
}

// Networks are the networks' names, but those Compose made for a project.
func (c *Client) Networks(ctx context.Context) ([]string, error) {
	var raw []struct {
		Name   string            `json:"Name"`
		Labels map[string]string `json:"Labels"`
	}
	if err := c.call(ctx, http.MethodGet, "/networks", nil, nil, &raw); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(raw))
	for _, r := range raw {
		if r.Labels["com.docker.compose.project"] == "" {
			out = append(out, r.Name)
		}
	}
	return out, nil
}

// Containers lists containers with all these labels.
func (c *Client) Containers(ctx context.Context, labels map[string]string) ([]Container, error) {
	f := map[string][]string{}
	for _, k := range sortedKeys(labels) {
		if labels[k] == "" {
			f["label"] = append(f["label"], k)
		} else {
			f["label"] = append(f["label"], k+"="+labels[k])
		}
	}
	q := url.Values{"all": {"1"}}
	if len(f) > 0 {
		b, _ := json.Marshal(f)
		q.Set("filters", string(b))
	}
	var raw []summary
	if err := c.call(ctx, http.MethodGet, "/containers/json", q, nil, &raw); err != nil {
		return nil, err
	}
	out := make([]Container, 0, len(raw))
	for _, s := range raw {
		out = append(out, s.container())
	}
	return out, nil
}

// Inspect is one container, by name or id.
func (c *Client) Inspect(ctx context.Context, name string) (Container, error) {
	var raw struct {
		ID         string `json:"Id"`
		Name       string `json:"Name"`
		HostConfig struct{ Privileged bool }
		Config     struct {
			Image  string            `json:"Image"`
			Labels map[string]string `json:"Labels"`
		} `json:"Config"`
		State struct {
			Status string `json:"Status"`
		} `json:"State"`
		NetworkSettings struct {
			Networks map[string]struct {
				IPAddress string `json:"IPAddress"`
			} `json:"Networks"`
			Ports map[string][]struct {
				HostIP   string `json:"HostIp"`
				HostPort string `json:"HostPort"`
			} `json:"Ports"`
		} `json:"NetworkSettings"`
	}
	if err := c.call(ctx, http.MethodGet, "/containers/"+url.PathEscape(name)+"/json", nil, nil, &raw); err != nil {
		return Container{}, err
	}
	out := Container{Privileged: raw.HostConfig.Privileged, ID: raw.ID, Name: strings.TrimPrefix(raw.Name, "/"), Image: raw.Config.Image, State: raw.State.Status, Labels: raw.Config.Labels}
	for _, n := range sortedKeys(raw.NetworkSettings.Networks) {
		if a := raw.NetworkSettings.Networks[n].IPAddress; a != "" {
			out.Addresses = append(out.Addresses, a)
		}
	}
	for _, k := range sortedKeys(raw.NetworkSettings.Ports) {
		port, proto, _ := strings.Cut(k, "/")
		var priv uint16
		_, _ = fmt.Sscan(port, &priv)
		for _, b := range raw.NetworkSettings.Ports[k] {
			var pub uint16
			_, _ = fmt.Sscan(b.HostPort, &pub)
			out.Ports = append(out.Ports, Port{Private: priv, Public: pub, HostIP: b.HostIP, Protocol: proto})
		}
	}
	return out, nil
}

// Create makes a container, not started, and answers its id.
func (c *Client) Create(ctx context.Context, n NewContainer) (string, error) {
	hc := map[string]any{"Init": false}
	if len(n.SecurityOpt) > 0 {
		hc["SecurityOpt"] = n.SecurityOpt
	}
	if n.CgroupnsPrivate {
		hc["CgroupnsMode"] = "private"
	}
	if len(n.Tmpfs) > 0 {
		t := map[string]string{}
		for _, p := range n.Tmpfs {
			t[p] = ""
		}
		hc["Tmpfs"] = t
	}
	if n.Network != "" {
		hc["NetworkMode"] = n.Network
	}
	if n.Runtime != "" {
		hc["Runtime"] = n.Runtime
	}
	if n.NanoCPUs > 0 {
		hc["NanoCpus"] = n.NanoCPUs
	}
	if n.Memory > 0 {
		hc["Memory"] = n.Memory
	}
	if len(n.CapAdd) > 0 {
		hc["CapAdd"] = n.CapAdd
	}
	if n.Restart != "" {
		hc["RestartPolicy"] = map[string]string{"Name": n.Restart}
	}
	var devs []map[string]string
	for _, d := range n.Devices {
		devs = append(devs, map[string]string{"PathOnHost": d, "PathInContainer": d, "CgroupPermissions": "rwm"})
	}
	if len(devs) > 0 {
		hc["Devices"] = devs
	}
	body := map[string]any{"Image": n.Image, "Labels": n.Labels, "Hostname": n.Hostname, "Env": n.Env, "HostConfig": hc}
	if len(n.Cmd) > 0 {
		body["Cmd"] = n.Cmd
	}
	if n.StopSignal != "" {
		body["StopSignal"] = n.StopSignal
	}
	var out struct {
		ID string `json:"Id"`
	}
	err := c.call(ctx, http.MethodPost, "/containers/create", url.Values{"name": {n.Name}}, body, &out)
	return out.ID, err
}

// Start starts a container.
func (c *Client) Start(ctx context.Context, id string) error {
	err := c.call(ctx, http.MethodPost, "/containers/"+url.PathEscape(id)+"/start", nil, nil, nil)
	var ae *apiError
	if errors.As(err, &ae) && ae.code == http.StatusNotModified {
		return nil
	}
	return err
}

// Stop stops a container, within 30 s.
func (c *Client) Stop(ctx context.Context, id string) error {
	err := c.call(ctx, http.MethodPost, "/containers/"+url.PathEscape(id)+"/stop", url.Values{"t": {"30"}}, nil, nil)
	var ae *apiError
	if errors.As(err, &ae) && ae.code == http.StatusNotModified {
		return nil
	}
	return err
}

// Remove removes a container and its anonymous volumes, running or not.
func (c *Client) Remove(ctx context.Context, id string) error {
	return c.call(ctx, http.MethodDelete, "/containers/"+url.PathEscape(id), url.Values{"force": {"1"}, "v": {"1"}}, nil, nil)
}

// HasImage reports whether the engine has an image.
func (c *Client) HasImage(ctx context.Context, ref string) (bool, error) {
	err := c.call(ctx, http.MethodGet, "/images/"+ref+"/json", nil, nil, nil)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// Build builds an image from a tar build context. The engine answers a
// stream of JSON messages, and an error is one of them.
func (c *Client) Build(ctx context.Context, tag, target string, context []byte, log io.Writer) error {
	q := url.Values{"t": {tag}, "rm": {"1"}, "forcerm": {"1"}}
	if target != "" {
		q.Set("target", target)
	}
	resp, err := c.req(ctx, c.long, http.MethodPost, "/build", q, bytes.NewReader(context), "application/x-tar")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	dec := json.NewDecoder(resp.Body)
	for {
		var m struct {
			Stream string `json:"stream"`
			Error  string `json:"error"`
		}
		if err := dec.Decode(&m); err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
		if m.Error != "" {
			return fmt.Errorf("building %s: %s", tag, m.Error)
		}
		if m.Stream != "" && log != nil {
			_, _ = io.WriteString(log, m.Stream)
		}
	}
}

// Pull pulls an image. The engine answers a stream of JSON messages of
// the layers' progress, and an error is one of them.
func (c *Client) Pull(ctx context.Context, ref string) error {
	repo, tag := ref, "latest"
	if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		repo, tag = ref[:i], ref[i+1:]
	}
	resp, err := c.req(ctx, c.long, http.MethodPost, "/images/create", url.Values{"fromImage": {repo}, "tag": {tag}}, nil, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	dec := json.NewDecoder(resp.Body)
	for {
		var m struct {
			Error string `json:"error"`
		}
		if err := dec.Decode(&m); err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
		if m.Error != "" {
			return fmt.Errorf("pulling %s: %s", ref, m.Error)
		}
	}
}

// Copy writes one file into a container, as a tar archive of its folder.
func (c *Client) Copy(ctx context.Context, id, p string, mode os.FileMode, data []byte) error {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if err := tw.WriteHeader(&tar.Header{Name: path.Base(p), Mode: int64(mode.Perm()), Size: int64(len(data)), ModTime: time.Now(), Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	if _, err := tw.Write(data); err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	resp, err := c.req(ctx, c.hc, http.MethodPut, "/containers/"+url.PathEscape(id)+"/archive", url.Values{"path": {path.Dir(p)}}, &buf, "application/x-tar")
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

// Logs writes a container's log.
func (c *Client) Logs(ctx context.Context, id string, tail int, follow bool, w io.Writer) error {
	q := url.Values{"stdout": {"1"}, "stderr": {"1"}, "tail": {fmt.Sprint(tail)}}
	if follow {
		q.Set("follow", "1")
	}
	hc := c.hc
	if follow {
		hc = c.long
	}
	resp, err := c.req(ctx, hc, http.MethodGet, "/containers/"+url.PathEscape(id)+"/logs", q, nil, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return demux(resp.Body, w, w)
}

// Exec runs a command in a running container and answers its exit
// status. The exec's stream is hijacked from a connection of its own, so
// that the end of standard input can be sent as a half-close.
func (c *Client) Exec(ctx context.Context, id string, cmd []string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	var made struct {
		ID string `json:"Id"`
	}
	if err := c.call(ctx, http.MethodPost, "/containers/"+url.PathEscape(id)+"/exec", nil, map[string]any{
		"AttachStdin": stdin != nil, "AttachStdout": true, "AttachStderr": true, "Tty": false, "Cmd": cmd}, &made); err != nil {
		return -1, err
	}
	var d net.Dialer
	dctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	conn, err := d.DialContext(dctx, "unix", c.sock)
	cancel()
	if err != nil {
		return -1, fmt.Errorf("the Docker engine does not answer at %s: %w", c.Where(), err)
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	body := `{"Detach":false,"Tty":false}`
	req := "POST /" + apiVersion + "/exec/" + made.ID + "/start HTTP/1.1\r\nHost: docker\r\nContent-Type: application/json\r\n" +
		"Connection: Upgrade\r\nUpgrade: tcp\r\nContent-Length: " + fmt.Sprint(len(body)) + "\r\n\r\n" + body
	if _, err := io.WriteString(conn, req); err != nil {
		return -1, err
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		return -1, fmt.Errorf("docker exec: %w", err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols && resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return -1, fmt.Errorf("docker exec: %s: %s", resp.Status, strings.TrimSpace(string(b)))
	}
	go func() {
		if stdin != nil {
			_, _ = io.Copy(conn, stdin)
		}
		if cw, ok := conn.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		}
	}()
	if err := demux(br, stdout, stderr); err != nil && ctx.Err() == nil {
		return -1, fmt.Errorf("docker exec: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return -1, err
	}
	var st struct {
		Running  bool
		ExitCode int
	}
	for range 50 {
		if err := c.call(ctx, http.MethodGet, "/exec/"+made.ID+"/json", nil, nil, &st); err != nil {
			return -1, err
		}
		if !st.Running {
			return st.ExitCode, nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return -1, errors.New("docker exec: the command's output ended but it still runs")
}

// demux splits Docker's multiplexed stream: an 8-byte header with the
// stream and the length of each frame.
func demux(r io.Reader, stdout, stderr io.Writer) error {
	var h [8]byte
	for {
		if _, err := io.ReadFull(r, h[:]); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		n := binary.BigEndian.Uint32(h[4:])
		w := stdout
		if h[0] == 2 {
			w = stderr
		}
		if w == nil {
			w = io.Discard
		}
		if _, err := io.CopyN(w, r, int64(n)); err != nil {
			return err
		}
	}
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// IsNotFound reports whether err is ErrNotFound.
func IsNotFound(err error) bool { return errors.Is(err, ErrNotFound) }

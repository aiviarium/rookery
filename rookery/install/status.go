package install

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/hubserver"
	"github.com/aiviarium/rookery/rookery/internal/tlspin"
	"github.com/aiviarium/rookery/rookery/localsock"
)

// Component is one part of the server and how it is.
type Component struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	State  string `json:"state"`
	Detail string `json:"detail,omitempty"`
	Fix    string `json:"fix,omitempty"`
}

// ServerStatus is what `rookery server status` shows.
type ServerStatus struct {
	Installed  bool                 `json:"installed"`
	Components []Component          `json:"components"`
	Hub        *hubserver.Config    `json:"-"`
	Endpoints  *hubserver.Endpoints `json:"endpoints,omitempty"`
	Serve      *localsock.Status    `json:"serve,omitempty"`
}

// Healthy reports whether every component is fine.
func (s *ServerStatus) Healthy() bool {
	for _, c := range s.Components {
		if !c.OK {
			return false
		}
	}
	return s.Installed
}

// Status looks at the server. It needs root (or the rookery account) for
// the local socket and the hub's data directory.
func Status(ctx context.Context, sys System) *ServerStatus {
	if sys == nil {
		sys = Exec{}
	}
	i := &Installer{sys: sys}
	s := &ServerStatus{}
	add := func(c Component) { s.Components = append(s.Components, c) }
	hc, err := hubserver.LoadConfig(config.HubFile)
	if err != nil {
		add(Component{Name: "config", State: "missing", Detail: err.Error(), Fix: "run sudo rookery server install"})
		return s
	}
	s.Installed, s.Hub = true, hc
	for _, u := range []string{HubUnit, ServeUnit} {
		out, _ := i.run(ctx, "systemctl", "is-active", u)
		c := Component{Name: u, State: out, OK: out == "active"}
		if !c.OK {
			c.Fix = fmt.Sprintf("journalctl -u %s -n 50; then sudo systemctl restart %s", u, u)
		}
		add(c)
	}
	containers := []string{PostgresName}
	if hc.OIDC != nil && hc.OIDC.CAFile == config.CAFile {
		containers = append(containers, ZitadelName, LoginName, ProxyName)
	}
	if _, err := exec.LookPath("docker"); err != nil {
		add(Component{Name: "docker", State: "missing", Fix: "run sudo rookery server install again"})
	} else {
		for _, name := range containers {
			out, err := i.run(ctx, "docker", "inspect", "-f", "{{.State.Status}}", name)
			if err != nil {
				out = "missing"
			}
			c := Component{Name: name, State: out, OK: out == "running"}
			if !c.OK {
				c.Fix = fmt.Sprintf("docker logs %s; then docker start %s, or run sudo rookery server install again", name, name)
			}
			add(c)
		}
	}
	// The hub, through its endpoints and /healthz.
	if eps, err := hubserver.ReadEndpoints(hc.DataDir); err != nil {
		add(Component{Name: "hub", State: "unknown", Detail: err.Error(), Fix: "run this as root (sudo), or check journalctl -u " + HubUnit})
	} else {
		s.Endpoints = eps
		c := Component{Name: "hub", Detail: eps.Web[0] + ", pin " + eps.Pin}
		if err := hubHealthy(ctx, eps); err != nil {
			c.State, c.Detail, c.Fix = "unreachable", err.Error(), "journalctl -u "+HubUnit+" -n 50"
		} else {
			c.State, c.OK = "answering", true
		}
		add(c)
	}
	// rookery serve, on the local socket.
	if st, err := localsock.GetStatus(ctx, config.SocketPath); err != nil {
		add(Component{Name: "rookery serve", State: "unknown", Detail: err.Error(), Fix: "run this as root (sudo), or check journalctl -u " + ServeUnit})
	} else {
		s.Serve = st
		c := Component{Name: "rookery serve", Detail: fmt.Sprintf("version %s, hub document revision %d, %d commit(s)", st.Version, st.Revision, st.Commits)}
		switch {
		case !st.Leader:
			c.State, c.Fix = "standby", "another rookery serve holds the leader lock; that is fine if one runs elsewhere"
			c.OK = true
		case !st.Linked:
			c.State, c.Fix = "not linked to the hub", "journalctl -u "+ServeUnit+" -n 50"
		default:
			c.State, c.OK = "linked", true
		}
		add(c)
	}
	if hc.OIDC != nil {
		c := Component{Name: "identity", Detail: hc.OIDC.Issuer}
		hcl, err := issuerClient(hc.OIDC.CAFile)
		if err == nil {
			err = get(ctx, hcl, hc.OIDC.Issuer+"/.well-known/openid-configuration")
		}
		if err != nil {
			c.State, c.Detail, c.Fix = "unreachable", err.Error(), "docker logs "+ProxyName+"; docker logs "+ZitadelName
		} else {
			c.State, c.OK = "answering", true
		}
		add(c)
	}
	return s
}

func issuerClient(caFile string) (*http.Client, error) {
	if caFile == config.CAFile {
		return caClient()
	}
	return &http.Client{Timeout: 10 * time.Second}, nil
}

func hubHealthy(ctx context.Context, eps *hubserver.Endpoints) error {
	pin, err := tlspin.Parse(eps.Pin)
	if err != nil {
		return err
	}
	hc := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: tlspin.Config(pin)}}
	// Loopback first: it answers whatever the network does.
	u := eps.Web[0]
	for _, w := range eps.Web {
		if strings.Contains(w, "://127.") || strings.Contains(w, "://localhost") || strings.Contains(w, "://[::1]") {
			u = w
			break
		}
	}
	return get(ctx, hc, u+"/healthz")
}

// Doctor turns the status into problems with fixes, and checks what the
// status does not: the files' modes.
func Doctor(ctx context.Context, sys System) []Problem {
	s := Status(ctx, sys)
	var p []Problem
	for _, c := range s.Components {
		if !c.OK {
			what := c.Name + " is " + c.State
			if c.Detail != "" {
				what += ": " + c.Detail
			}
			p = append(p, Problem{what, c.Fix})
		}
	}
	if !s.Installed {
		return p
	}
	if fi, err := os.Stat(config.SecretsDir(config.DataDir)); err == nil && fi.Mode().Perm()&0o007 != 0 {
		p = append(p, Problem{config.SecretsDir(config.DataDir) + " is open to everyone", "sudo chmod 0750 " + config.SecretsDir(config.DataDir)})
	}
	entries, _ := os.ReadDir(config.SecretsDir(config.DataDir))
	for _, e := range entries {
		path := filepath.Join(config.SecretsDir(config.DataDir), e.Name())
		if fi, err := os.Stat(path); err == nil && !fi.IsDir() && fi.Mode().Perm()&0o077 != 0 && e.Name() != identityCertFile {
			p = append(p, Problem{path + " can be read by others than its owner", "sudo chmod 0600 " + path})
		}
	}
	return p
}

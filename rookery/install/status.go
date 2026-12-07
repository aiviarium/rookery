package install

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/slackhq/nebula/cert"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/hostd"
	"github.com/aiviarium/rookery/rookery/internal/tlspin"
	"github.com/aiviarium/rookery/rookery/localsock"
	"github.com/aiviarium/rookery/rookery/mesh/pki"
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
	Installed  bool              `json:"installed"`
	Components []Component       `json:"components"`
	Endpoints  *config.Endpoints `json:"endpoints,omitempty"`
	Serve      *localsock.Status `json:"serve,omitempty"`
	// DesktopLink adds the hub to the Sparrow desktop app, on its edge.
	DesktopLink string `json:"desktopLink,omitempty"`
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
	sc, err := config.ReadServer(config.ServerFile)
	if err != nil {
		add(Component{Name: "config", State: "missing", Detail: err.Error(), Fix: "run sudo rookery server install"})
		return s
	}
	s.Installed = true
	docker := sc.Install != nil && sc.Install.Docker
	oidc := sc.Hub.OIDC
	units := []string{HubUnit, ServeUnit}
	_, meshErr := os.Stat(meshProfile)
	if meshErr == nil {
		units = append([]string{MeshUnit}, units...)
	}
	if relayLinked() {
		units = append(units, RelayLinkUnit)
	}
	// A server that is a nest of its own runs rookeryd too.
	if _, err := os.Stat(hostd.IdentityFile); err == nil {
		units = append(units, HostdUnit)
	}
	if !docker {
		for _, u := range units {
			out, _ := i.run(ctx, "systemctl", "is-active", u)
			c := Component{Name: u, State: out, OK: out == "active"}
			if !c.OK {
				c.Fix = fmt.Sprintf("journalctl -u %s -n 50; then sudo systemctl restart %s", u, u)
			}
			add(c)
		}
	}
	// The hub, through its endpoints and GET /sparrow/auth.
	if eps, err := config.ReadEndpoints(config.HubDir(sc.DataDir)); err != nil {
		add(Component{Name: "hub", State: "unknown", Detail: err.Error(), Fix: "run this as root (sudo), or check journalctl -u " + HubUnit})
	} else {
		s.Endpoints = eps
		c := Component{Name: "hub", Detail: eps.Web[0] + ", pin " + eps.Pin}
		if eps.Edge != "" {
			c.Detail = eps.Edge + " (and " + eps.Web[0] + " on the mesh), pin " + eps.Pin
		}
		if err := hubHealthy(ctx, eps); err != nil {
			c.State, c.Detail, c.Fix = "unreachable", err.Error(), "journalctl -u "+HubUnit+" -n 50"
		} else {
			c.State, c.OK = "answering", true
		}
		add(c)
	}
	// An earlier release's identity stack is kept as it was, not managed.
	if sc.LegacyIdentity() {
		add(Component{Name: "identity stack", State: "not managed", OK: true,
			Detail: "an earlier release's identity stack runs on as the issuer; Rookery no longer upgrades or backs it up, and rookery.accounts answers unavailable while it does"})
	}
	// The edge, and its certificate from Let's Encrypt.
	if e := sc.Hub.Edge; e != nil {
		c := Component{Name: "edge", State: "listening", OK: true, Detail: strings.Join(e.Listen, ", ") + " as " + e.Name}
		if e.CertFile != "" {
			if b, err := readPEM(e.CertFile); err != nil {
				c.State, c.OK, c.Detail = "no certificate", false, err.Error()
				c.Fix = "check that DNS gives the edge's address for " + e.Name + " and that port 80 reaches it; journalctl -u " + ServeUnit
			} else if crt, err := x509.ParseCertificate(b); err == nil {
				left := time.Until(crt.NotAfter)
				c.Detail += fmt.Sprintf(", Let's Encrypt's certificate valid %d more days", int(left.Hours()/24))
				if left < 7*24*time.Hour {
					c.State, c.OK, c.Fix = "certificate expiring", false, "journalctl -u "+ServeUnit+": rookery serve renews it"
				}
			}
		}
		add(c)
	}
	// The desktop app's link to the edge.
	if s.Endpoints != nil && s.Endpoints.Edge != "" {
		s.DesktopLink = DesktopLink(s.Endpoints.Edge, sc.Hub.Edge.Name, s.Endpoints.Pin)
		add(Component{Name: "desktop link", State: "link", Detail: s.DesktopLink, OK: true})
	}
	// rookery serve, on the local socket.
	if st, err := localsock.GetStatus(ctx, config.SocketPath); err != nil {
		add(Component{Name: "rookery serve", State: "unknown", Detail: err.Error(), Fix: "run this as root (sudo), or check journalctl -u " + ServeUnit})
	} else {
		s.Serve = st
		c := Component{Name: "rookery serve", Detail: fmt.Sprintf("version %s, hub document revision %d, %d commit(s)", st.Version, st.Revision, st.Commits)}
		switch {
		case !st.Linked:
			c.State, c.Fix = "not linked to the hub", "journalctl -u "+ServeUnit+" -n 50"
		default:
			c.State, c.OK = "linked", true
		}
		add(c)
		if r := st.Release; r != nil {
			add(releaseComponent(st.Version, r))
		}
	}
	if meshErr == nil && !docker {
		add(i.meshComponent(ctx))
	}
	if oidc != nil {
		c := Component{Name: "identity", Detail: oidc.Issuer}
		hcl, err := issuerClient(oidc.CAFile)
		if err == nil {
			err = get(ctx, hcl, oidc.Issuer+"/.well-known/openid-configuration")
		}
		if err != nil {
			c.State, c.Detail, c.Fix = "unreachable", err.Error(), "journalctl -u "+ServeUnit+" -n 50"
			if sc.LegacyIdentity() {
				c.Fix = "docker ps shows the earlier release's identity stack, which `rookery server upgrade` leaves running"
			}
		} else {
			c.State, c.OK = "answering", true
		}
		add(c)
	}
	return s
}

// releaseComponent is the version that runs and the newest release. A
// newer one is not a fault, so it is shown and does not make the server
// unhealthy.
func releaseComponent(version string, r *localsock.Release) Component {
	c := Component{Name: "release", State: "current", OK: true, Detail: "version " + version}
	switch {
	case r.Newer:
		c.State = "newer available"
		c.Detail = fmt.Sprintf("version %s runs, %s is out (rookery server upgrade)", version, r.Latest)
	case r.Latest != "":
		c.Detail = fmt.Sprintf("version %s runs, the newest is %s", version, r.Latest)
	}
	if r.Problem != "" {
		c.Detail += "; the last check failed: " + r.Problem
	}
	return c
}

// meshComponent is the control host's certificate and the firewall.
func (i *Installer) meshComponent(ctx context.Context) Component {
	c := Component{Name: "mesh"}
	b, err := os.ReadFile(meshHostCert)
	if err == nil {
		var crt cert.Certificate
		if crt, err = pki.ParseCertificate(b); err == nil {
			left := time.Until(crt.NotAfter())
			c.Detail = fmt.Sprintf("%s, certificate valid %d more days", crt.Networks()[0].Addr(), int(left.Hours()/24))
			c.State, c.OK = "up", true
			if left < 30*24*time.Hour {
				c.State, c.OK = "certificate expiring", false
				c.Fix = "sign a new one with the offline CA: run rookery server install root@ADDRESS again from the machine that holds it"
			}
		}
	}
	if err != nil {
		return Component{Name: "mesh", State: "no certificate", Detail: err.Error(), Fix: "run rookery server install again"}
	}
	if _, err := i.run(ctx, "nft", "list", "table", "inet", FirewallTable); err != nil {
		c.Detail += "; no host firewall"
	} else if i.revertPending(ctx) {
		c.Detail += "; the firewall reverts soon unless confirmed"
		c.State, c.OK, c.Fix = "firewall unconfirmed", false, "from a new SSH connection: sudo rookery server firewall confirm"
	} else {
		c.Detail += "; firewall on"
	}
	return c
}

func issuerClient(caFile string) (*http.Client, error) {
	if caFile == config.CAFile {
		return caClient()
	}
	return &http.Client{Timeout: 10 * time.Second}, nil
}

func hubHealthy(ctx context.Context, eps *config.Endpoints) error {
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
	// A plain Sparrow hub has no health path; GET /sparrow/auth answers without a session.
	return get(ctx, hc, u+"/sparrow/auth")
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

// get answers an error unless the address gives 200.
func get(ctx context.Context, hc *http.Client, u string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %s", u, resp.Status)
	}
	return nil
}

// caClient trusts Rookery's CA only.
func caClient() (*http.Client, error) {
	b, err := os.ReadFile(config.CAFile)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(b) {
		return nil, fmt.Errorf("%s holds no certificate", config.CAFile)
	}
	return &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}, TLSHandshakeTimeout: 10 * time.Second}}, nil
}

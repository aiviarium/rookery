package config

import (
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/aiviarium/sparrow/go/keyauth"
)

// The hub is a plain `sparrow hub` (the rookery-hub unit). Rookery's Hub
// section is the source; `rookery server hub-config` writes the sparrow
// hub's own config from it before each start, and the hub writes where it
// listens to its addrs file, which ReadEndpoints reads.
const (
	// SparrowConfigFile is the sparrow hub's config in the hub's directory.
	SparrowConfigFile = "sparrow.json"
	// AddrsFile is where the sparrow hub writes its endpoints once it
	// listens (-addr-file).
	AddrsFile = "addrs.json"
)

// AssetsDir is the directory of the assets the hub in dir serves: the
// plugins' client halves and their facets' manifests, which rookery serve
// writes there; the hub finds them by the hash of their contents.
func AssetsDir(dir string) string { return filepath.Join(dir, "assets") }

// WebBuildsDir is the directory of the web builds the hub in dir serves
// when Hub.WebDir is not set: rookery serve keeps them there (webbuild),
// and the hub serves the one its current link names.
func WebBuildsDir(dir string) string { return filepath.Join(dir, "web") }

// webBuildsCurrent is the link to the current web build (webbuild.CurrentLink).
const webBuildsCurrent = "current"

// SparrowHub is the part of the sparrow hub's config Rookery writes.
type SparrowHub struct {
	SchemaName    string             `json:"schemaName"`
	Listen        []SparrowListen    `json:"listen"`
	SignInFrom    []string           `json:"signInFrom,omitempty"`
	TLS           SparrowTLS         `json:"tls"`
	SelfSigned    bool               `json:"selfSigned"`
	Hosts         []string           `json:"hosts,omitempty"`
	DataDir       string             `json:"dataDir"`
	Bootstrap     []SparrowBootstrap `json:"bootstrap"`
	Issuers       []SparrowIssuer    `json:"issuers,omitempty"`
	Web           *SparrowWeb        `json:"web,omitempty"`
	PublicURL     string             `json:"publicUrl,omitempty"`
	Keys          bool               `json:"keys"`
	ClassicalKeys string             `json:"classicalKeys,omitempty"`
	Enroll        bool               `json:"enroll,omitempty"`
	Anonymous     bool               `json:"anonymous,omitempty"`
	WebDir        string             `json:"webDir,omitempty"`
	Gateway       SparrowGateway     `json:"gateway"`
}

type SparrowListen struct {
	Addr          string `json:"addr"`
	Host          string `json:"host,omitempty"`
	SignIn        bool   `json:"signIn,omitempty"`
	ProxyProtocol bool   `json:"proxyProtocol,omitempty"`
}

type SparrowTLS struct {
	Cert  string         `json:"cert,omitempty"`
	Key   string         `json:"key,omitempty"`
	Names []SparrowNamed `json:"names,omitempty"`
}

type SparrowNamed struct {
	Name string `json:"name"`
	Cert string `json:"cert"`
}

type SparrowBootstrap struct {
	Principal      string `json:"principal"`
	CredentialFile string `json:"credentialFile,omitempty"`
}

type SparrowIssuer struct {
	ID                            string   `json:"id"`
	Issuer                        string   `json:"issuer"`
	ClientID                      string   `json:"clientId"`
	Audience                      string   `json:"audience,omitempty"`
	Scopes                        []string `json:"scopes,omitempty"`
	IntrospectionURL              string   `json:"introspectionUrl,omitempty"`
	IntrospectionClientID         string   `json:"introspectionClientId,omitempty"`
	IntrospectionClientSecretFile string   `json:"introspectionClientSecretFile,omitempty"`
	CAFile                        string   `json:"caFile,omitempty"`
}

type SparrowWeb struct {
	AssetsDir string `json:"assetsDir"`
}

type SparrowGateway struct {
	Disabled bool `json:"disabled"`
}

// Sparrow is the sparrow hub's config for this Hub section, the hub's
// directory being dir. Listen's addresses that are not loopback come
// first, so the hub advertises the overlay's; the edge's listeners sign
// in, as do sessions its relays forward, and its URL is the public one.
func (c *Hub) Sparrow(dir string) (*SparrowHub, error) {
	s := &SparrowHub{
		SchemaName:    "rookery-hub",
		SelfSigned:    true,
		Hosts:         c.Names,
		DataDir:       dir,
		TLS:           SparrowTLS{Cert: c.CertFile, Key: filepath.Join(dir, HubKeyFile)},
		Bootstrap:     []SparrowBootstrap{{Principal: c.Bootstrap.Principal, CredentialFile: c.Bootstrap.CredentialFile}},
		Keys:          true,
		ClassicalKeys: c.ClassicalKeys,
		Enroll:        c.Enroll,
		Anonymous:     c.Anonymous,
	}
	for _, k := range c.Bootstrap.Keys {
		p := k
		if keyauth.FingerprintOf(k) == "" {
			p = keyauth.Principal(k)
		}
		s.Bootstrap = append(s.Bootstrap, SparrowBootstrap{Principal: p})
	}
	var loopback []SparrowListen
	for _, a := range c.Listen {
		h, _, err := net.SplitHostPort(a)
		if err != nil {
			return nil, fmt.Errorf("hub.listen %q: %w", a, err)
		}
		if isLoopback(h) {
			loopback = append(loopback, SparrowListen{Addr: a})
			continue
		}
		l := SparrowListen{Addr: a}
		if len(c.Names) > 0 {
			l.Host = c.Names[0]
		}
		s.Listen = append(s.Listen, l)
	}
	s.Listen = append(s.Listen, loopback...)
	if e := c.Edge; e != nil {
		for _, a := range e.Listen {
			l := SparrowListen{Addr: a, Host: e.Name, SignIn: true}
			// A relayed server reaches its edge through its relay's link
			// end, which forwards to RelayBind: a loopback listener, and
			// where it writes PROXY headers. The hub takes them only on a
			// literal loopback address
			// (sparrow.reference_server.proxy_protocol_loopback), so the
			// address decides, not a stored setting
			// (rookery.network.relay.relayed_proxy_header).
			if h, _, err := net.SplitHostPort(a); err == nil {
				if ip, err := netip.ParseAddr(h); err == nil && ip.IsLoopback() {
					l.ProxyProtocol = true
				}
			}
			s.Listen = append(s.Listen, l)
		}
		s.SignInFrom = e.Relays
		port := ""
		if len(e.Listen) > 0 {
			_, port, _ = net.SplitHostPort(e.Listen[0])
		} else if len(s.Listen) > 0 {
			// Relays forward to the overlay listener: the edge's URLs
			// have its port.
			_, port, _ = net.SplitHostPort(s.Listen[0].Addr)
		}
		if e.PublicPort != 0 {
			port = strconv.Itoa(e.PublicPort)
		}
		s.PublicURL = "https://" + net.JoinHostPort(e.Name, port)
		if e.CertFile != "" {
			s.TLS.Names = []SparrowNamed{{Name: e.Name, Cert: e.CertFile}}
		}
	}
	if o := c.OIDC; o != nil {
		id, err := o.IssuerID()
		if err != nil {
			return nil, err
		}
		s.Issuers = []SparrowIssuer{{ID: id, Issuer: o.Issuer, ClientID: o.ClientID, Audience: o.Audience, Scopes: o.Scopes,
			IntrospectionURL: o.IntrospectionURL, IntrospectionClientID: o.IntrospectionClientID,
			IntrospectionClientSecretFile: o.IntrospectionClientSecretFile, CAFile: o.CAFile}}
		s.Web = &SparrowWeb{AssetsDir: AssetsDir(dir)}
		s.WebDir = c.WebDir
		if s.WebDir == "" {
			s.WebDir = filepath.Join(WebBuildsDir(dir), webBuildsCurrent)
		}
		s.Gateway.Disabled = c.Gateway != nil && !*c.Gateway
	}
	return s, nil
}

// WriteSparrowConfig writes the sparrow hub's config for c into the hub's
// directory dir, readable only by the hub's account.
func (c *Hub) WriteSparrowConfig(dir string) error {
	s, err := c.Sparrow(dir)
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return WriteFile(filepath.Join(dir, SparrowConfigFile), append(b, '\n'), 0o600)
}

func isLoopback(h string) bool {
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// Endpoints is where the hub is reached and the pin of its certificate,
// from its addrs file. The advertised endpoint is first in each list.
type Endpoints struct {
	WebSocket    []string `json:"websocket"`
	WebTransport []string `json:"webtransport"`
	// Web is the base URL of /sparrow/connect and /sparrow/auth.
	Web []string `json:"web"`
	// Edge is the base URL of the hub's client edge, when it has one. Its
	// endpoints are last in the lists above.
	Edge string `json:"edge,omitempty"`
	// Pin is the hex SHA-256 of the certificate's SubjectPublicKeyInfo. It
	// stays the same across restarts.
	Pin string `json:"pin"`
}

// sparrowAddrs is the sparrow hub's addrs file.
type sparrowAddrs struct {
	WebTransport string `json:"webtransport"`
	WebSocket    string `json:"websocket"`
	Web          string `json:"web"`
	Pin          string `json:"pin"`
	Listeners    []struct {
		WebTransport string `json:"webtransport"`
		WebSocket    string `json:"websocket"`
		Web          string `json:"web"`
	} `json:"listeners"`
}

// ParseEndpoints reads the sparrow hub's addrs file.
func ParseEndpoints(b []byte) (*Endpoints, error) {
	var a sparrowAddrs
	if err := json.Unmarshal(b, &a); err != nil {
		return nil, fmt.Errorf("%s: %w", AddrsFile, err)
	}
	if len(a.Listeners) == 0 || a.Pin == "" {
		return nil, fmt.Errorf("%s lists no endpoint", AddrsFile)
	}
	e := &Endpoints{Pin: a.Pin}
	edge := true
	for _, l := range a.Listeners {
		web := l.Web
		if web == "" {
			web = "https://" + strings.TrimSuffix(strings.TrimPrefix(l.WebSocket, "wss://"), "/sparrow/ws")
		}
		e.WebSocket, e.WebTransport, e.Web = append(e.WebSocket, l.WebSocket), append(e.WebTransport, l.WebTransport), append(e.Web, web)
		edge = edge && l.WebSocket != a.WebSocket
	}
	// The public URL (the edge's) is advertised; Rookery's own clients
	// take the first listener's.
	if a.WebSocket != a.Listeners[0].WebSocket {
		e.Edge = strings.TrimSuffix(strings.TrimPrefix(a.WebSocket, "wss://"), "/sparrow/ws")
		e.Edge = "https://" + e.Edge
		if edge {
			e.WebSocket, e.WebTransport, e.Web = append(e.WebSocket, a.WebSocket), append(e.WebTransport, a.WebTransport), append(e.Web, e.Edge)
		}
	}
	return e, nil
}

// ReadEndpoints reads the addrs file of a hub's directory.
func ReadEndpoints(hubDir string) (*Endpoints, error) {
	b, err := os.ReadFile(filepath.Join(hubDir, AddrsFile))
	if err != nil {
		return nil, err
	}
	return ParseEndpoints(b)
}

// Package services is the facet rookery.services (interface
// rookery.services@1): Docker services on hosts that have docker/engine
// applied, their specs' revisions, deploys as jobs, and the volumes on
// those hosts. Rookery keeps the services and their revisions in the
// platform's storage (store.go), renders a revision to a Compose file
// (render.go), and hands it to the host's rookeryd, whose Docker service
// runs docker compose (hostd/docker.go).
package services

import (
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/aiviarium/sparrow/go/schema"

	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
)

// Spec is a ServiceSpec as Go holds it: the plain form of the interface's
// type, field for field, so it converts both ways through JSON.
type Spec struct {
	Image       string   `json:"image"`
	Digest      string   `json:"digest,omitempty"`
	Command     []string `json:"command"`
	Entrypoint  []string `json:"entrypoint"`
	Env         []EnvVar `json:"env"`
	Ports       []Port   `json:"ports"`
	Mounts      []Mount  `json:"mounts"`
	Files       []File   `json:"files"`
	Restart     string   `json:"restart,omitempty"`
	Health      *Health  `json:"health,omitempty"`
	CPUs        float64  `json:"cpus,omitempty"`
	MemoryBytes uint64   `json:"memoryBytes,omitempty"`
	User        string   `json:"user,omitempty"`
	Workdir     string   `json:"workdir,omitempty"`
	Compose     string   `json:"compose,omitempty"`
}

// EnvVar is a variable of the environment.
type EnvVar struct {
	Name  string   `json:"name"`
	Value EnvValue `json:"value"`
}

// EnvValue is a literal or a secret's name, one of them.
type EnvValue struct {
	Literal *string    `json:"literal,omitempty"`
	Secret  *SecretRef `json:"secret,omitempty"`
}

// SecretRef names a secret of the namespace SecretNamespace.
type SecretRef struct {
	Name string `json:"name"`
}

// Port is a published port.
type Port struct {
	Container uint64 `json:"container"`
	Host      uint64 `json:"host,omitempty"`
	Protocol  string `json:"protocol,omitempty"`
	Bind      string `json:"bind,omitempty"`
}

// Mount is a volume, a host path or a tmpfs.
type Mount struct {
	Kind      string `json:"kind"`
	Target    string `json:"target"`
	Volume    string `json:"volume,omitempty"`
	Source    string `json:"source,omitempty"`
	ReadOnly  bool   `json:"readOnly"`
	SizeBytes uint64 `json:"sizeBytes,omitempty"`
}

// File is a file put in the container.
type File struct {
	Path    string `json:"path"`
	Content string `json:"content"`
	Mode    uint64 `json:"mode,omitempty"`
}

// Health is a health check.
type Health struct {
	Command       []string `json:"command"`
	IntervalMs    uint64   `json:"intervalMs,omitempty"`
	TimeoutMs     uint64   `json:"timeoutMs,omitempty"`
	Retries       uint64   `json:"retries,omitempty"`
	StartPeriodMs uint64   `json:"startPeriodMs,omitempty"`
}

// The values of the spec's enums, by their names in the interface.
const (
	// BindMesh is an earlier release's bind to the mesh, which binds to
	// loopback now, as BindLocal.
	BindMesh   = "mesh"
	BindLocal  = "local"
	BindPublic = "public"

	MountNamed = "named"
	MountBind  = "bind"
	MountTmpfs = "tmpfs"

	RestartNo            = "no"
	RestartOnFailure     = "onFailure"
	RestartUnlessStopped = "unlessStopped"
	RestartAlways        = "always"
)

// SecretNamespace is where a spec's secrets are, in rookery.secrets'
// global scope.
const SecretNamespace = "rookery.services"

// Normalized fills the lists a spec must have, so it encodes as the
// interface's type.
func (s Spec) Normalized() Spec {
	s.Command = orEmpty(s.Command)
	s.Entrypoint = orEmpty(s.Entrypoint)
	if s.Env == nil {
		s.Env = []EnvVar{}
	}
	if s.Ports == nil {
		s.Ports = []Port{}
	}
	if s.Mounts == nil {
		s.Mounts = []Mount{}
	}
	if s.Files == nil {
		s.Files = []File{}
	}
	if s.Health != nil {
		h := *s.Health
		h.Command = orEmpty(h.Command)
		s.Health = &h
	}
	return s
}

func orEmpty(l []string) []string {
	if l == nil {
		return []string{}
	}
	return l
}

// SpecIn reads a ServiceSpec value of the facet's types.
func SpecIn(t *sval.Types, v any) (Spec, error) {
	td := sval.TypeOf(t.Facet(), "ServiceSpec")
	if td == nil {
		return Spec{}, fmt.Errorf("the facet has no ServiceSpec")
	}
	plain := sval.ToPlain(t.Facet(), schema.Named(td.ID), v)
	return SpecFromPlain(plain)
}

// SpecFromPlain reads a spec in its plain form, as JSON gives it.
func SpecFromPlain(plain any) (Spec, error) {
	b, err := json.Marshal(plain)
	if err != nil {
		return Spec{}, err
	}
	var s Spec
	if err := json.Unmarshal(b, &s); err != nil {
		return Spec{}, err
	}
	return s.Normalized(), nil
}

// Plain is the spec's plain form.
func (s Spec) Plain() map[string]any {
	b, _ := json.Marshal(s.Normalized())
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return m
}

// Value is the spec as a ServiceSpec value of the facet's types.
func (s Spec) Value(t *sval.Types) (any, error) {
	td := sval.TypeOf(t.Facet(), "ServiceSpec")
	if td == nil {
		return nil, fmt.Errorf("the facet has no ServiceSpec")
	}
	return sval.FromPlain(t.Facet(), schema.Named(td.ID), s.Plain())
}

// Problem is what is wrong with a spec, at a path of field names.
type Problem struct {
	Path    []string
	Message string
}

func (p Problem) Error() string { return strings.Join(p.Path, ".") + ": " + p.Message }

var (
	envName    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	volumeName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	digestRe   = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	ownerRe    = regexp.MustCompile(`^[0-9]+:[0-9]+$`)
)

// reservedEnv are names a secret may not have: docker compose runs with
// them, and a secret is given to it in its environment.
func reservedEnv(n string) bool {
	switch n {
	case "PATH", "HOME", "USER", "SHELL", "TMPDIR":
		return true
	}
	return strings.HasPrefix(n, "DOCKER_") || strings.HasPrefix(n, "COMPOSE_")
}

// ValidVolumeName reports whether n is a volume name Rookery accepts.
func ValidVolumeName(n string) bool { return volumeName.MatchString(n) }

// ValidOwner reports whether o is uid:gid.
func ValidOwner(o string) bool { return ownerRe.MatchString(o) }

// Check says what is wrong with a spec; nothing when it can be deployed.
func Check(s Spec) []Problem {
	var out []Problem
	bad := func(msg string, p ...string) { out = append(out, Problem{Path: p, Message: msg}) }
	idx := func(i int) string { return strconv.Itoa(i) }
	if strings.TrimSpace(s.Image) == "" && s.Compose == "" {
		bad("a service needs an image", "image")
	}
	if strings.ContainsAny(s.Image, " \t\n") {
		bad("an image has no spaces", "image")
	}
	if s.Digest != "" && !digestRe.MatchString(s.Digest) {
		bad("a digest is sha256: and 64 hex digits", "digest")
	}
	seen := map[string]bool{}
	for i, e := range s.Env {
		switch {
		case !envName.MatchString(e.Name):
			bad("a variable's name is letters, digits and _, not starting with a digit", "env", idx(i), "name")
		case seen[e.Name]:
			bad(e.Name+" is set twice", "env", idx(i), "name")
		case (e.Value.Literal == nil) == (e.Value.Secret == nil):
			bad("a variable has a literal value or a secret", "env", idx(i), "value")
		case e.Value.Secret != nil && e.Value.Secret.Name == "":
			bad("a secret needs its name", "env", idx(i), "value", "secret", "name")
		case e.Value.Secret != nil && reservedEnv(e.Name):
			bad(e.Name+" cannot come from a secret", "env", idx(i), "name")
		}
		seen[e.Name] = true
	}
	published := map[string]bool{}
	for i, p := range s.Ports {
		if p.Container == 0 || p.Container > 65535 {
			bad("a port is 1 to 65535", "ports", idx(i), "container")
		}
		if p.Host > 65535 {
			bad("a port is 1 to 65535", "ports", idx(i), "host")
		}
		switch p.Protocol {
		case "", "tcp", "udp":
		default:
			bad("the protocol is tcp or udp", "ports", idx(i), "protocol")
		}
		switch p.Bind {
		case "", BindMesh, BindLocal, BindPublic:
		default:
			bad("bind is mesh, local or public", "ports", idx(i), "bind")
		}
		k := fmt.Sprintf("%s/%d/%s", orDefault(p.Bind, BindLocal), p.hostPort(), orDefault(p.Protocol, "tcp"))
		if published[k] {
			bad(fmt.Sprintf("host port %d is published twice", p.hostPort()), "ports", idx(i), "host")
		}
		published[k] = true
	}
	targets := map[string]bool{}
	target := func(t string, p ...string) {
		if !path.IsAbs(t) || path.Clean(t) != t || t == "/" {
			bad("a target is an absolute path in the container, such as /data", p...)
			return
		}
		if targets[t] {
			bad(t+" is mounted twice", p...)
		}
		targets[t] = true
	}
	for i, m := range s.Mounts {
		target(m.Target, "mounts", idx(i), "target")
		switch m.Kind {
		case MountNamed:
			if !ValidVolumeName(m.Volume) {
				bad("a volume's name is letters, digits, _, . and -, starting with a letter or digit", "mounts", idx(i), "volume")
			}
		case MountBind:
			if !path.IsAbs(m.Source) || strings.Contains(m.Source, "..") {
				bad("a bind mount's source is an absolute path on the host", "mounts", idx(i), "source")
			}
		case MountTmpfs:
			if m.ReadOnly {
				bad("a tmpfs cannot be read-only", "mounts", idx(i), "readOnly")
			}
		default:
			bad("a mount is named, bind or tmpfs", "mounts", idx(i), "kind")
		}
		if m.Kind != MountTmpfs && m.SizeBytes != 0 {
			bad("only a tmpfs has a size", "mounts", idx(i), "sizeBytes")
		}
	}
	for i, f := range s.Files {
		target(f.Path, "files", idx(i), "path")
		if f.Mode > 0o777 {
			bad("a mode is at most 0777", "files", idx(i), "mode")
		}
	}
	switch s.Restart {
	case "", RestartNo, RestartOnFailure, RestartUnlessStopped, RestartAlways:
	default:
		bad("restart is no, onFailure, unlessStopped or always", "restart")
	}
	if s.Health != nil && len(s.Health.Command) == 0 {
		bad("a health check needs a command", "health", "command")
	}
	if s.CPUs < 0 {
		bad("cpus is more than 0", "cpus")
	}
	if s.MemoryBytes != 0 && s.MemoryBytes < 6<<20 {
		bad("Docker needs at least 6 MiB of memory", "memoryBytes")
	}
	return out
}

func (p Port) hostPort() uint64 {
	if p.Host != 0 {
		return p.Host
	}
	return p.Container
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

// Volumes are the named volumes a spec mounts, in order, once each.
func (s Spec) Volumes() []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range s.Mounts {
		if m.Kind == MountNamed && !seen[m.Volume] {
			seen[m.Volume] = true
			out = append(out, m.Volume)
		}
	}
	return out
}

// Secrets are the secrets a spec names, by variable.
func (s Spec) Secrets() map[string]string {
	out := map[string]string{}
	for _, e := range s.Env {
		if e.Value.Secret != nil {
			out[e.Name] = e.Value.Secret.Name
		}
	}
	return out
}

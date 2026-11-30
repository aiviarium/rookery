package services

import (
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// Labels Rookery puts on what a service makes.
const (
	// ServiceLabel is on a service's containers: its id in hex.
	ServiceLabel = "rookery.service"
	// VolumeLabel is on the volumes Rookery made: their name.
	VolumeLabel = "rookery.volume"
)

// ComposeService is the service's name in the Compose file. It is fixed,
// so renaming a service changes nothing on its host.
const ComposeService = "app"

// Target is what rendering needs of the host.
type Target struct {
	// ID is the service's id in hex.
	ID string
	// MeshAddress is the host's mesh address, for ports bound to the
	// mesh; "" when it has none.
	MeshAddress string
}

// Rendered is a spec made into a Compose project.
type Rendered struct {
	Compose string
	// Files are written beside the Compose file, at paths relative to
	// the project's folder.
	Files []ProjectFile
	// Secrets name, for each variable that takes a secret, the secret.
	Secrets map[string]string
}

// ProjectFile is a file of the project's folder.
type ProjectFile struct {
	Path    string
	Content []byte
	Mode    uint64
}

// DefaultFileMode is a file's mode when the spec gives none.
const DefaultFileMode = 0o644

type composeFile struct {
	Name     string                    `yaml:"name"`
	Services map[string]composeService `yaml:"services"`
	Volumes  map[string]composeVolume  `yaml:"volumes,omitempty"`
}

type composeService struct {
	Image       string            `yaml:"image"`
	Command     []string          `yaml:"command,omitempty"`
	Entrypoint  []string          `yaml:"entrypoint,omitempty"`
	User        quoted            `yaml:"user,omitempty"`
	WorkingDir  string            `yaml:"working_dir,omitempty"`
	Environment *yaml.Node        `yaml:"environment,omitempty"`
	Ports       []composePort     `yaml:"ports,omitempty"`
	Volumes     []composeMount    `yaml:"volumes,omitempty"`
	Restart     string            `yaml:"restart"`
	Healthcheck *composeHealth    `yaml:"healthcheck,omitempty"`
	CPUs        string            `yaml:"cpus,omitempty"`
	MemLimit    uint64            `yaml:"mem_limit,omitempty"`
	Labels      map[string]string `yaml:"labels"`
}

type composePort struct {
	Target    uint64 `yaml:"target"`
	Published string `yaml:"published"`
	HostIP    string `yaml:"host_ip"`
	Protocol  string `yaml:"protocol"`
}

type composeMount struct {
	Type     string        `yaml:"type"`
	Source   string        `yaml:"source,omitempty"`
	Target   string        `yaml:"target"`
	ReadOnly bool          `yaml:"read_only,omitempty"`
	Tmpfs    *composeTmpfs `yaml:"tmpfs,omitempty"`
}

type composeTmpfs struct {
	Size uint64 `yaml:"size"`
}

type composeHealth struct {
	Test        []string `yaml:"test"`
	Interval    string   `yaml:"interval,omitempty"`
	Timeout     string   `yaml:"timeout,omitempty"`
	Retries     uint64   `yaml:"retries,omitempty"`
	StartPeriod string   `yaml:"start_period,omitempty"`
}

type composeVolume struct {
	Name     string `yaml:"name"`
	External bool   `yaml:"external"`
}

// quoted is a string written in double quotes, so that no YAML reader
// takes 101:101 for a number.
type quoted string

func (q quoted) MarshalYAML() (any, error) {
	return &yaml.Node{Kind: yaml.ScalarNode, Value: string(q), Style: yaml.DoubleQuotedStyle}, nil
}

// Project is the Compose project of a service.
func Project(id string) string { return "rookery-" + id }

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9_.-]+`)

// FileName is where a spec's file is kept in the project's folder.
func FileName(i int, p string) string {
	base := unsafeName.ReplaceAllString(path.Base(p), "_")
	return "files/" + strconv.Itoa(i) + "-" + base
}

// Render makes a spec into a Compose project for a host. The spec must
// pass Check. Literal values have their $ doubled, so Compose takes them
// as they are; a secret is ${NAME}, which docker compose fills in from
// its environment.
func Render(s Spec, t Target) (Rendered, error) {
	s = s.Normalized()
	if probs := Check(s); len(probs) > 0 {
		return Rendered{}, probs[0]
	}
	r := Rendered{Secrets: s.Secrets()}
	for i, f := range s.Files {
		mode := f.Mode
		if mode == 0 {
			mode = DefaultFileMode
		}
		r.Files = append(r.Files, ProjectFile{Path: FileName(i, f.Path), Content: []byte(f.Content), Mode: mode})
	}
	if s.Compose != "" {
		r.Compose = s.Compose
		return r, nil
	}
	svc := composeService{
		Image:      s.Image,
		Command:    s.Command,
		Entrypoint: s.Entrypoint,
		User:       quoted(s.User),
		WorkingDir: s.Workdir,
		Restart:    restartPolicy(s.Restart),
		Labels:     map[string]string{ServiceLabel: t.ID},
	}
	if s.Digest != "" {
		svc.Image = imageWithDigest(s.Image, s.Digest)
	}
	if len(s.Env) > 0 {
		env := &yaml.Node{Kind: yaml.MappingNode}
		for _, e := range s.Env {
			v := "${" + e.Name + "}"
			if e.Value.Literal != nil {
				v = strings.ReplaceAll(*e.Value.Literal, "$", "$$")
			}
			env.Content = append(env.Content,
				&yaml.Node{Kind: yaml.ScalarNode, Value: e.Name},
				&yaml.Node{Kind: yaml.ScalarNode, Value: v, Style: yaml.DoubleQuotedStyle})
		}
		svc.Environment = env
	}
	for _, p := range s.Ports {
		addr := ""
		switch orDefault(p.Bind, BindMesh) {
		case BindMesh:
			if t.MeshAddress == "" {
				return Rendered{}, fmt.Errorf("port %d is bound to the mesh, but the host has no mesh address: bind it local or public", p.Container)
			}
			addr = t.MeshAddress
		case BindLocal:
			addr = "127.0.0.1"
		case BindPublic:
			addr = "0.0.0.0"
		}
		svc.Ports = append(svc.Ports, composePort{Target: p.Container, Published: strconv.FormatUint(p.hostPort(), 10),
			HostIP: addr, Protocol: orDefault(p.Protocol, "tcp")})
	}
	vols := map[string]composeVolume{}
	for _, m := range s.Mounts {
		cm := composeMount{Target: m.Target, ReadOnly: m.ReadOnly}
		switch m.Kind {
		case MountNamed:
			cm.Type, cm.Source = "volume", m.Volume
			vols[m.Volume] = composeVolume{Name: m.Volume, External: true}
		case MountBind:
			cm.Type, cm.Source = "bind", m.Source
		case MountTmpfs:
			cm.Type = "tmpfs"
			if m.SizeBytes > 0 {
				cm.Tmpfs = &composeTmpfs{Size: m.SizeBytes}
			}
		}
		svc.Volumes = append(svc.Volumes, cm)
	}
	for i, f := range s.Files {
		svc.Volumes = append(svc.Volumes, composeMount{Type: "bind", Source: "./" + FileName(i, f.Path), Target: f.Path, ReadOnly: true})
	}
	if h := s.Health; h != nil {
		test := append([]string{"CMD"}, h.Command...)
		if len(h.Command) == 1 {
			test = []string{"CMD-SHELL", h.Command[0]}
		}
		svc.Healthcheck = &composeHealth{Test: test, Interval: ms(h.IntervalMs), Timeout: ms(h.TimeoutMs),
			Retries: h.Retries, StartPeriod: ms(h.StartPeriodMs)}
	}
	if s.CPUs > 0 {
		svc.CPUs = strconv.FormatFloat(s.CPUs, 'f', -1, 64)
	}
	svc.MemLimit = s.MemoryBytes
	cf := composeFile{Name: Project(t.ID), Services: map[string]composeService{ComposeService: svc}}
	if len(vols) > 0 {
		cf.Volumes = vols
	}
	var b strings.Builder
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(cf); err != nil {
		return Rendered{}, err
	}
	if err := enc.Close(); err != nil {
		return Rendered{}, err
	}
	r.Compose = "# Rendered by Rookery from service " + t.ID + ". Changes here are replaced by the next deploy.\n" + b.String()
	return r, nil
}

func restartPolicy(s string) string {
	switch s {
	case RestartNo:
		return "no"
	case RestartOnFailure:
		return "on-failure"
	case RestartAlways:
		return "always"
	}
	return "unless-stopped"
}

// imageWithDigest pins an image to a digest, replacing a digest it has.
func imageWithDigest(image, digest string) string {
	if i := strings.Index(image, "@"); i >= 0 {
		image = image[:i]
	}
	return image + "@" + digest
}

func ms(v uint64) string {
	if v == 0 {
		return ""
	}
	return (time.Duration(v) * time.Millisecond).String()
}

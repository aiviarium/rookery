// Package dockerfake is a fake of the docker commands dockerhost runs, in
// memory: docker compose up, pull, start, stop, restart, down and logs,
// docker ps, docker volume ls, inspect, create and rm, and docker system
// df -v. It reads the Compose files it is given, so a test sees the
// containers and mounts a deploy makes.
package dockerfake

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/aiviarium/rookery/rookery/dockerhost"
)

// Fake is a Docker engine.
type Fake struct {
	// Root holds the volumes' folders.
	Root string
	// Fail, if set, fails a command whose arguments joined by spaces
	// contain the key, with the value on stderr.
	Fail map[string]string
	// Unhealthy services, by Compose project, are reported unhealthy.
	Unhealthy map[string]bool

	mu         sync.Mutex
	volumes    map[string]*volume
	containers map[string]*Container
	calls      []dockerhost.Cmd
	n          int
}

type volume struct {
	labels  map[string]string
	created time.Time
	size    uint64
}

// Container is a container the fake holds.
type Container struct {
	Name, ID, Project, Service, Image, State string
	Labels                                   map[string]string
	Mounts                                   []string
	Ports                                    string
	// Env is the environment the command that made it ran with.
	Env []string
}

// New makes a fake whose volumes live under root.
func New(root string) *Fake {
	return &Fake{Root: root, volumes: map[string]*volume{}, containers: map[string]*Container{}, Fail: map[string]string{}, Unhealthy: map[string]bool{}}
}

// Calls are the commands run so far.
func (f *Fake) Calls() []dockerhost.Cmd {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]dockerhost.Cmd{}, f.calls...)
}

// Containers are the containers, by name.
func (f *Fake) Containers() map[string]Container {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]Container{}
	for k, c := range f.containers {
		out[k] = *c
	}
	return out
}

// SetSize sets what a volume is said to hold.
func (f *Fake) SetSize(name string, n uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if v := f.volumes[name]; v != nil {
		v.size = n
	}
}

// AddVolume makes a volume that is not Rookery's.
func (f *Fake) AddVolume(name string, labels map[string]string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.volumes[name] = &volume{labels: labels, created: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	_ = os.MkdirAll(filepath.Join(f.Root, name, "_data"), 0o755)
}

type failure struct {
	code int
	msg  string
}

// Run runs a command.
func (f *Fake) Run(ctx context.Context, c dockerhost.Cmd, stdout, stderr io.Writer) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, c)
	line := strings.Join(c.Args, " ")
	for k, msg := range f.Fail {
		if strings.Contains(line, k) {
			fmt.Fprintln(stderr, msg)
			return 1, nil
		}
	}
	out, fail := f.run(ctx, c, stdout)
	if fail != nil {
		fmt.Fprintln(stderr, fail.msg)
		return fail.code, nil
	}
	_, _ = io.WriteString(stdout, out)
	return 0, nil
}

func errf(format string, a ...any) *failure { return &failure{code: 1, msg: fmt.Sprintf(format, a...)} }

func (f *Fake) run(ctx context.Context, c dockerhost.Cmd, stdout io.Writer) (string, *failure) {
	a := c.Args
	switch {
	case len(a) >= 1 && a[0] == "compose":
		return f.compose(ctx, c, stdout)
	case len(a) >= 1 && a[0] == "ps":
		return f.ps(a[1:]), nil
	case len(a) >= 2 && a[0] == "volume":
		return f.volume(a[1], a[2:])
	case len(a) >= 3 && a[0] == "system" && a[1] == "df":
		return f.df(), nil
	}
	return "", errf("docker: unknown command %q", strings.Join(a, " "))
}

func flagValue(a []string, name string) (string, []string) {
	var rest []string
	val := ""
	for i := 0; i < len(a); i++ {
		if a[i] == name && i+1 < len(a) {
			val = a[i+1]
			i++
			continue
		}
		rest = append(rest, a[i])
	}
	return val, rest
}

type composeDoc struct {
	Services map[string]struct {
		Image   string            `yaml:"image"`
		Labels  map[string]string `yaml:"labels"`
		Volumes []struct {
			Type   string `yaml:"type"`
			Source string `yaml:"source"`
		} `yaml:"volumes"`
		Ports []struct {
			Target    uint64 `yaml:"target"`
			Published string `yaml:"published"`
			HostIP    string `yaml:"host_ip"`
			Protocol  string `yaml:"protocol"`
		} `yaml:"ports"`
	} `yaml:"services"`
	Volumes map[string]struct {
		Name     string `yaml:"name"`
		External bool   `yaml:"external"`
	} `yaml:"volumes"`
}

func (f *Fake) compose(ctx context.Context, c dockerhost.Cmd, stdout io.Writer) (string, *failure) {
	project, a := flagValue(c.Args[1:], "-p")
	file, a := flagValue(a, "-f")
	if project == "" || len(a) == 0 {
		return "", errf("compose: no project or command")
	}
	mine := func() []*Container {
		var out []*Container
		for _, k := range sortedKeys(f.containers) {
			if x := f.containers[k]; x.Project == project {
				out = append(out, x)
			}
		}
		return out
	}
	switch a[0] {
	case "pull":
		return "Pulled\n", nil
	case "up":
		if file == "" {
			return "", errf("no configuration file provided: not found")
		}
		b, err := os.ReadFile(file)
		if err != nil {
			return "", errf("open %s: %v", file, err)
		}
		var doc composeDoc
		if err := yaml.Unmarshal(b, &doc); err != nil {
			return "", errf("yaml: %v", err)
		}
		for _, v := range doc.Volumes {
			if v.External && f.volumes[v.Name] == nil {
				return "", errf("service \"app\" refers to undefined volume %s: external volume %q not found", v.Name, v.Name)
			}
		}
		for _, x := range mine() {
			if _, ok := doc.Services[x.Service]; !ok {
				delete(f.containers, x.Name)
			}
		}
		for _, svc := range sortedKeys(doc.Services) {
			s := doc.Services[svc]
			name := project + "-" + svc + "-1"
			f.n++
			ctr := &Container{Name: name, ID: fmt.Sprintf("%064x", f.n), Project: project, Service: svc, Image: s.Image, State: "running",
				Labels: map[string]string{"com.docker.compose.project": project, "com.docker.compose.service": svc}, Env: c.Env}
			for k, v := range s.Labels {
				ctr.Labels[k] = v
			}
			for _, m := range s.Volumes {
				if m.Type == "volume" {
					ctr.Mounts = append(ctr.Mounts, m.Source)
				}
			}
			var ports []string
			for _, p := range s.Ports {
				ports = append(ports, fmt.Sprintf("%s:%s->%d/%s", p.HostIP, p.Published, p.Target, p.Protocol))
			}
			ctr.Ports = strings.Join(ports, ", ")
			f.containers[name] = ctr
			fmt.Fprintf(stdout, " Container %s  Started\n", name)
		}
		return "", nil
	case "start", "restart":
		for _, x := range mine() {
			x.State = "running"
		}
		return "", nil
	case "stop":
		for _, x := range mine() {
			x.State = "exited"
		}
		return "", nil
	case "down":
		for _, x := range mine() {
			delete(f.containers, x.Name)
		}
		return " Network " + project + "_default  Removed\n", nil
	case "logs":
		follow := false
		for _, x := range a {
			if x == "--follow" {
				follow = true
			}
		}
		var b strings.Builder
		for _, x := range mine() {
			fmt.Fprintf(&b, "%s  | hello from %s\n", x.Name, x.Service)
		}
		if follow {
			_, _ = io.WriteString(stdout, b.String())
			f.mu.Unlock()
			<-ctx.Done()
			f.mu.Lock()
			return "", nil
		}
		return b.String(), nil
	}
	return "", errf("compose: unknown command %s", a[0])
}

func (f *Fake) ps(a []string) string {
	var filters []string
	for i := 0; i < len(a); i++ {
		if a[i] == "--filter" && i+1 < len(a) {
			filters = append(filters, a[i+1])
			i++
		}
	}
	var b strings.Builder
	for _, k := range sortedKeys(f.containers) {
		x := f.containers[k]
		ok := true
		for _, flt := range filters {
			kv, _ := strings.CutPrefix(flt, "label=")
			lk, lv, has := strings.Cut(kv, "=")
			got, present := x.Labels[lk]
			if !present || (has && got != lv) {
				ok = false
			}
		}
		if !ok {
			continue
		}
		status := "Up 2 minutes"
		if x.State == "exited" {
			status = "Exited (0) 1 second ago"
		} else if f.Unhealthy[x.Project] {
			status += " (unhealthy)"
		}
		var labels []string
		for _, lk := range sortedKeys(x.Labels) {
			labels = append(labels, lk+"="+x.Labels[lk])
		}
		line, _ := json.Marshal(map[string]string{"ID": x.ID, "Names": x.Name, "Image": x.Image, "State": x.State, "Status": status,
			"Ports": x.Ports, "Labels": strings.Join(labels, ","), "Mounts": strings.Join(x.Mounts, ",")})
		b.Write(line)
		b.WriteByte('\n')
	}
	return b.String()
}

func (f *Fake) volume(verb string, a []string) (string, *failure) {
	switch verb {
	case "ls":
		label, _ := flagValue(a, "--filter")
		label, _ = strings.CutPrefix(label, "label=")
		var b strings.Builder
		for _, n := range sortedKeys(f.volumes) {
			if _, ok := f.volumes[n].labels[label]; label == "" || ok {
				b.WriteString(n + "\n")
			}
		}
		return b.String(), nil
	case "inspect":
		var out []map[string]any
		for _, n := range a {
			v := f.volumes[n]
			if v == nil {
				return "", errf("Error response from daemon: get %s: no such volume", n)
			}
			out = append(out, map[string]any{"Name": n, "Driver": "local", "Labels": v.labels,
				"Mountpoint": filepath.Join(f.Root, n, "_data"), "CreatedAt": v.created.Format(time.RFC3339)})
		}
		b, _ := json.Marshal(out)
		return string(b) + "\n", nil
	case "create":
		labels := map[string]string{}
		var name string
		for i := 0; i < len(a); i++ {
			switch a[i] {
			case "--label":
				k, v, _ := strings.Cut(a[i+1], "=")
				labels[k] = v
				i++
			case "--driver":
				i++
			default:
				name = a[i]
			}
		}
		if f.volumes[name] == nil {
			f.volumes[name] = &volume{labels: labels, created: time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)}
			_ = os.MkdirAll(filepath.Join(f.Root, name, "_data"), 0o755)
		}
		return name + "\n", nil
	case "rm":
		for _, n := range a {
			if f.volumes[n] == nil {
				return "", errf("Error response from daemon: get %s: no such volume", n)
			}
			for _, x := range f.containers {
				for _, m := range x.Mounts {
					if m == n {
						return "", errf("Error response from daemon: remove %s: volume is in use - [%s]", n, x.ID)
					}
				}
			}
			delete(f.volumes, n)
			_ = os.RemoveAll(filepath.Join(f.Root, n))
		}
		return "", nil
	}
	return "", errf("volume: unknown command %s", verb)
}

func (f *Fake) df() string {
	var b strings.Builder
	b.WriteString("Images space usage:\n\nREPOSITORY   TAG   IMAGE ID   CREATED   SIZE   SHARED SIZE   UNIQUE SIZE   CONTAINERS\n\n")
	b.WriteString("Local Volumes space usage:\n\nVOLUME NAME   LINKS     SIZE\n")
	for _, n := range sortedKeys(f.volumes) {
		links := 0
		for _, x := range f.containers {
			for _, m := range x.Mounts {
				if m == n {
					links++
				}
			}
		}
		fmt.Fprintf(&b, "%s   %d   %dB\n", n, links, f.volumes[n].size)
	}
	b.WriteString("\nBuild cache usage: 0B\n")
	return b.String()
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

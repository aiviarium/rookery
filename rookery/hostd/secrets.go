package hostd

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/aiviarium/sparrow/go/session"
)

// Where rookeryd keeps what Rookery sends, and where it writes it for
// the agent's tools.
const (
	secretsFile    = "secrets.json"
	registriesFile = "registries.json"
	agentSecrets   = ".config/rookery/secrets.env"
	npmrc          = ".npmrc"
	dockerConfig   = ".docker/config.json"
	pipConfig      = ".config/pip/pip.conf"
	managedBegin   = "# rookery: managed, do not edit below"
	managedEnd     = "# rookery: end"
)

type storedSecret struct {
	Value     []byte    `json:"value"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type storedLogin struct {
	Kind      string    `json:"kind"`
	URL       string    `json:"url"`
	Username  string    `json:"username,omitempty"`
	Password  []byte    `json:"password,omitempty"`
	Mirror    bool      `json:"mirror,omitempty"`
	UpdatedAt time.Time `json:"updatedAt"`
}

var secretName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

// loadState reads one of rookeryd's state files.
func (d *Daemon) loadState(name string, v any) error {
	return readJSON(filepath.Join(d.layout.State, name), v)
}

// saveState writes one of rookeryd's state files, readable by root only.
func (d *Daemon) saveState(name string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(d.layout.State, name), b, 0o600)
}

func writeAtomic(p string, b []byte, mode os.FileMode) error {
	tmp := p + ".new"
	if err := os.WriteFile(tmp, b, mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// writeAgentFile writes a file in the agent's home as the agent.
func (d *Daemon) writeAgentFile(rel string, data []byte, mode uint32) error {
	a, err := d.resolve("agent")
	if err != nil {
		return err
	}
	r := root{path: a.Home, writable: true}
	return d.asAgent(func() error {
		dir, name := filepath.Split(rel)
		if err := mkdirsIn(r, dir); err != nil {
			return err
		}
		tmp := filepath.Join(dir, "."+name+".rookery-new")
		f, err := openIn(r, tmp, unix.O_WRONLY|unix.O_CREAT|unix.O_TRUNC|unix.O_NOFOLLOW, mode)
		if err != nil {
			return err
		}
		_, werr := f.Write(data)
		if werr == nil {
			werr = f.Chmod(os.FileMode(mode))
		}
		if cerr := f.Close(); werr == nil {
			werr = cerr
		}
		if werr != nil {
			return werr
		}
		pd, _, err := parentIn(r, rel)
		if err != nil {
			return err
		}
		defer pd.Close()
		return unix.Renameat(int(pd.Fd()), filepath.Base(tmp), int(pd.Fd()), name)
	})
}

// readAgentFile reads a file in the agent's home as the agent; nothing
// there is empty.
func (d *Daemon) readAgentFile(rel string) ([]byte, error) {
	a, err := d.resolve("agent")
	if err != nil {
		return nil, err
	}
	var out []byte
	err = d.asAgent(func() error {
		f, err := openIn(root{path: a.Home}, rel, unix.O_RDONLY|unix.O_NOFOLLOW, 0)
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil {
			return err
		}
		out = make([]byte, st.Size())
		_, err = f.ReadAt(out, 0)
		return err
	})
	return out, err
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// ---- Secrets

func (d *Daemon) secrets() (map[string]storedSecret, error) {
	m := map[string]storedSecret{}
	return m, d.loadState(secretsFile, &m)
}

// writeSecrets stores the secrets and writes them for the agent, as
// export lines its shells and actions source.
func (d *Daemon) writeSecrets(m map[string]storedSecret) error {
	if err := d.saveState(secretsFile, m); err != nil {
		return err
	}
	names := make([]string, 0, len(m))
	for n := range m {
		names = append(names, n)
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString("# Written by rookeryd from the secrets Rookery sends. Changes here are lost.\n")
	for _, n := range names {
		fmt.Fprintf(&b, "export %s=%s\n", n, shellQuote(string(m[n].Value)))
	}
	return d.writeAgentFile(agentSecrets, []byte(b.String()), 0o600)
}

func (d *Daemon) putSecrets(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "SecretPut")
	if err != nil {
		return nil, err
	}
	d.smu.Lock()
	defer d.smu.Unlock()
	m, err := d.secrets()
	if err != nil {
		return nil, err
	}
	replace, _ := f["replace"].(bool)
	if replace {
		m = map[string]storedSecret{}
	}
	now := d.o.Now().UTC()
	for i, x := range listOf(f["secrets"]) {
		s, err := d.t.Fields("HostSecret", x)
		if err != nil {
			return nil, err
		}
		name, _ := s["name"].(string)
		if !secretName.MatchString(name) {
			return nil, d.t.Invalid([]string{"secrets", fmt.Sprint(i), "name"}, fmt.Sprintf("%q is not a secret's name: letters, digits and _", name))
		}
		v, _ := s["value"].([]byte)
		if strings.ContainsRune(string(v), 0) {
			return nil, d.t.Invalid([]string{"secrets", fmt.Sprint(i), "value"}, "a secret holds no NUL bytes")
		}
		m[name] = storedSecret{Value: v, UpdatedAt: now}
	}
	return nil, d.writeSecrets(m)
}

func (d *Daemon) listSecrets(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	d.smu.Lock()
	m, err := d.secrets()
	d.smu.Unlock()
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(m))
	for n := range m {
		names = append(names, n)
	}
	sort.Strings(names)
	out := []any{}
	for _, n := range names {
		sum := sha256.Sum256(m[n].Value)
		out = append(out, d.t.MustStruct("SecretState", map[string]any{"name": n, "sha256": sum[:], "updatedAt": m[n].UpdatedAt}))
	}
	return out, nil
}

func (d *Daemon) removeSecrets(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	d.smu.Lock()
	defer d.smu.Unlock()
	m, err := d.secrets()
	if err != nil {
		return nil, err
	}
	for _, n := range strList(in) {
		delete(m, n)
	}
	return nil, d.writeSecrets(m)
}

func listOf(v any) []any { l, _ := v.([]any); return l }

// ---- Registries

func (d *Daemon) logins() (map[string]storedLogin, error) {
	m := map[string]storedLogin{}
	return m, d.loadState(registriesFile, &m)
}

func (d *Daemon) putRegistries(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "RegistryPut")
	if err != nil {
		return nil, err
	}
	d.smu.Lock()
	defer d.smu.Unlock()
	m, err := d.logins()
	if err != nil {
		return nil, err
	}
	if r, _ := f["replace"].(bool); r {
		m = map[string]storedLogin{}
	}
	now := d.o.Now().UTC()
	for i, x := range listOf(f["logins"]) {
		l, err := d.t.Fields("RegistryLogin", x)
		if err != nil {
			return nil, err
		}
		name, _ := l["name"].(string)
		url, _ := l["url"].(string)
		at := func(k string) []string { return []string{"logins", fmt.Sprint(i), k} }
		if name == "" || strings.ContainsAny(name, "\n\x00") {
			return nil, d.t.Invalid(at("name"), "a registry has a name")
		}
		if url == "" || strings.ContainsAny(url, " \n\x00") {
			return nil, d.t.Invalid(at("url"), "a registry has an address")
		}
		kind := d.t.EnumName(l["kind"])
		if kind == "" {
			continue // a kind this host does not know
		}
		user, _ := l["username"].(string)
		pw, _ := l["password"].([]byte)
		mirror, _ := l["mirror"].(bool)
		m[name] = storedLogin{Kind: kind, URL: url, Username: user, Password: pw, Mirror: mirror, UpdatedAt: now}
	}
	return nil, d.writeLogins(m)
}

func (d *Daemon) listRegistries(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	d.smu.Lock()
	m, err := d.logins()
	d.smu.Unlock()
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(m))
	for n := range m {
		names = append(names, n)
	}
	sort.Strings(names)
	out := []any{}
	for _, n := range names {
		l := m[n]
		f := map[string]any{"name": n, "kind": d.t.Enum("RegistryKind." + l.Kind), "url": l.URL, "updatedAt": l.UpdatedAt}
		if l.Username != "" {
			f["username"] = l.Username
		}
		out = append(out, d.t.MustStruct("RegistryState", f))
	}
	return out, nil
}

func (d *Daemon) removeRegistries(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	d.smu.Lock()
	defer d.smu.Unlock()
	m, err := d.logins()
	if err != nil {
		return nil, err
	}
	for _, n := range strList(in) {
		delete(m, n)
	}
	return nil, d.writeLogins(m)
}

// writeLogins stores the logins and writes them where docker, npm and pip
// look for them.
func (d *Daemon) writeLogins(m map[string]storedLogin) error {
	if err := d.saveState(registriesFile, m); err != nil {
		return err
	}
	names := make([]string, 0, len(m))
	for n := range m {
		names = append(names, n)
	}
	sort.Strings(names)
	var npm, pip strings.Builder
	auths := map[string]any{}
	var mirrors []any
	for _, n := range names {
		l := m[n]
		host := strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(l.URL, "https://"), "http://"), "/")
		switch l.Kind {
		case "docker":
			if l.Username != "" || len(l.Password) > 0 {
				auths[host] = map[string]any{"auth": base64.StdEncoding.EncodeToString([]byte(l.Username + ":" + string(l.Password)))}
			}
			if l.Mirror {
				mirrors = append(mirrors, l.URL)
			}
		case "npm":
			url := strings.TrimSuffix(l.URL, "/") + "/"
			if l.Mirror {
				fmt.Fprintf(&npm, "registry=%s\n", url)
			}
			key := "//" + strings.TrimPrefix(strings.TrimPrefix(url, "https://"), "http://")
			if len(l.Password) > 0 && l.Username == "" {
				fmt.Fprintf(&npm, "%s:_authToken=%s\n", key, l.Password)
			} else if len(l.Password) > 0 {
				fmt.Fprintf(&npm, "%s:username=%s\n%s:_password=%s\n", key, l.Username, key, base64.StdEncoding.EncodeToString(l.Password))
			}
		case "pypi":
			if l.Mirror {
				url := l.URL
				if l.Username != "" {
					scheme, rest, _ := strings.Cut(url, "://")
					url = scheme + "://" + l.Username + ":" + string(l.Password) + "@" + rest
				}
				fmt.Fprintf(&pip, "[global]\nindex-url = %s\n", url)
			}
		}
	}
	if err := d.managedBlock(npmrc, npm.String()); err != nil {
		return err
	}
	if pip.Len() > 0 {
		if err := d.writeAgentFile(pipConfig, []byte(pip.String()), 0o600); err != nil {
			return err
		}
	}
	return d.mergeDocker(auths, mirrors)
}

// managedBlock replaces rookery's block of a file of the agent's,
// keeping what the agent wrote around it.
func (d *Daemon) managedBlock(rel, body string) error {
	old, err := d.readAgentFile(rel)
	if err != nil {
		return err
	}
	var keep []string
	in := false
	for _, l := range strings.Split(strings.TrimRight(string(old), "\n"), "\n") {
		switch {
		case l == managedBegin:
			in = true
		case l == managedEnd:
			in = false
		case !in && (l != "" || len(keep) > 0):
			keep = append(keep, l)
		}
	}
	out := strings.Join(keep, "\n")
	if out != "" {
		out += "\n"
	}
	if body != "" {
		out += managedBegin + "\n" + body + managedEnd + "\n"
	}
	if out == "" && len(old) == 0 {
		return nil
	}
	return d.writeAgentFile(rel, []byte(out), 0o600)
}

// mergeDocker sets the auths rookery manages in docker's config, keeping
// the others.
func (d *Daemon) mergeDocker(auths map[string]any, mirrors []any) error {
	old, err := d.readAgentFile(dockerConfig)
	if err != nil {
		return err
	}
	cfg := map[string]any{}
	if len(old) > 0 {
		if err := json.Unmarshal(old, &cfg); err != nil {
			return fmt.Errorf("%w: ~/%s is not JSON: %v", errPrecondition, dockerConfig, err)
		}
	}
	had, _ := cfg["rookery"].(map[string]any)
	cur, _ := cfg["auths"].(map[string]any)
	if cur == nil {
		cur = map[string]any{}
	}
	if had != nil {
		for _, h := range listOf(had["auths"]) {
			if s, ok := h.(string); ok {
				delete(cur, s)
			}
		}
	}
	var mine []any
	for h, a := range auths {
		cur[h] = a
		mine = append(mine, h)
	}
	if len(auths) == 0 && len(old) == 0 {
		return nil
	}
	cfg["auths"] = cur
	cfg["rookery"] = map[string]any{"auths": mine, "mirrors": mirrors}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	return d.writeAgentFile(dockerConfig, append(b, '\n'), 0o600)
}

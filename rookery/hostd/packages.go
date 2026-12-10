//go:build linux

package hostd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"

	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
)

// packagesTimeout bounds one program the packages facet runs.
const packagesTimeout = 30 * time.Second

// PackagesFacet is the name of a host's rookery.packages@1 facet, which
// searches the packages its package managers know.
func PackagesFacet(node string) string { return node + ".packages" }

// packagesFacet serves apt, npm and pipx as the agent.
type packagesFacet struct {
	name   string
	t      *sval.Types
	run    func(ctx context.Context, argv []string, env map[string]string) ([]byte, error)
	find   func(program string) string
	client *http.Client
	// The registries npm and pipx read; tests point them at a server.
	npmBase  string
	pypiBase string
	wire     func(error) error
}

// packagesCommand runs programs and finds them as the agent.
type packagesCommand struct{ d *Daemon }

// agentPath is the PATH the daemon gives a program run as the agent.
func agentPath() string { return "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin" }

// lookPath finds a program on path, as exec.LookPath would with that PATH.
func lookPath(prog, path string) string {
	if strings.Contains(prog, "/") {
		if st, err := os.Stat(prog); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return prog
		}
		return ""
	}
	for _, dir := range filepath.SplitList(path) {
		p := filepath.Join(dir, prog)
		if st, err := os.Stat(p); err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return p
		}
	}
	return ""
}

// Find answers a program's path on the agent's PATH, or in mise's shims.
func (h packagesCommand) Find(program string) string {
	if p := lookPath(program, agentPath()); p != "" {
		return p
	}
	a, err := h.d.resolve("agent")
	if err != nil {
		return ""
	}
	if p := lookPath(program, filepath.Join(a.Home, ".local/share/mise/shims")); p != "" {
		return p
	}
	return ""
}

// Run runs a program as the agent, found on the PATH the daemon gives the
// agent, and answers what it wrote to its standard output.
func (h packagesCommand) Run(ctx context.Context, argv []string, env map[string]string) ([]byte, error) {
	if len(argv) == 0 {
		return nil, fmt.Errorf("%w: no program", errInvalid)
	}
	prog := argv[0]
	if !strings.Contains(prog, "/") {
		if prog = lookPath(prog, agentPath()); prog == "" {
			return nil, fmt.Errorf("%w: %s is not on the agent's PATH", errUnavailable, argv[0])
		}
	}
	a, err := h.d.resolve("agent")
	if err != nil {
		return nil, err
	}
	c, err := h.d.command(a, "agent", append([]string{prog}, argv[1:]...), "", env)
	if err != nil {
		return nil, err
	}
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	ctx, cancel := context.WithTimeout(ctx, packagesTimeout)
	defer cancel()
	if err := c.Start(); err != nil {
		return nil, fmt.Errorf("running %s: %w", argv[0], err)
	}
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = c.Process.Kill()
		case <-done:
		}
	}()
	err = c.Wait()
	close(done)
	if ctx.Err() != nil {
		return out.Bytes(), ctx.Err()
	}
	if err != nil {
		return out.Bytes(), fmt.Errorf("%s: %s", argv[0], failure(err, errb.String()))
	}
	return out.Bytes(), nil
}

// failure is a program's error, with the last of what it said.
func failure(err error, stderr string) string {
	msg := strings.TrimSpace(stderr)
	if msg == "" {
		if ee, ok := err.(*exec.ExitError); ok {
			return fmt.Sprintf("exit status %d", ee.ExitCode())
		}
		return err.Error()
	}
	if len(msg) > 4096 {
		msg = msg[len(msg)-4096:]
	}
	return msg
}

// packagesFacet builds the host's packages facet.
func (d *Daemon) packagesFacet() (*node.Facet, error) {
	f := newPackagesFacet(PackagesFacet(d.Node()), packagesCommand{d}.Run, packagesCommand{d}.Find)
	f.wire = d.wire
	return f.facet()
}

func newPackagesFacet(name string, run func(context.Context, []string, map[string]string) ([]byte, error), find func(string) string) *packagesFacet {
	return &packagesFacet{
		name: name, t: sval.New(conform.Facet(interfaces.Packages, name)),
		run: run, find: find,
		client:  &http.Client{Timeout: 10 * time.Second},
		npmBase: "https://registry.npmjs.org", pypiBase: "https://pypi.org",
		wire: func(err error) error { return err },
	}
}

func (f *packagesFacet) facet() (*node.Facet, error) {
	return conform.Bind(interfaces.Packages, f.name, map[string]session.Handler{
		"Packages.search": session.HandlerFunc(f.searchHandler),
		"Packages.show":   session.HandlerFunc(f.showHandler),
	})
}

func (f *packagesFacet) searchHandler(ctx context.Context, call *session.ServerCall) (any, error) {
	v, err := call.Input()
	if err != nil {
		return nil, err
	}
	in, err := f.t.Fields("SearchInput", v)
	if err != nil {
		return nil, err
	}
	items, err := f.search(ctx, searchInput{Source: sval.String(in, "source"), Text: sval.String(in, "text"), Limit: int(intOf(in, "limit"))})
	if err != nil {
		return nil, f.wire(err)
	}
	return f.listValue(items), nil
}

func (f *packagesFacet) showHandler(ctx context.Context, call *session.ServerCall) (any, error) {
	v, err := call.Input()
	if err != nil {
		return nil, err
	}
	in, err := f.t.Fields("ShowInput", v)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(sval.List(in, "ids")))
	for _, id := range sval.List(in, "ids") {
		if s, ok := id.(string); ok {
			ids = append(ids, s)
		}
	}
	items, err := f.show(ctx, ids)
	if err != nil {
		return nil, f.wire(err)
	}
	return f.listValue(items), nil
}

// packageItem is one package a source answered.
type packageItem struct {
	ID, Name, Description string
	Size                  int64
	Installed             bool
}

// searchInput is what to search for, in one source.
type searchInput struct {
	Source, Text string
	Limit        int
}

// listValue is a PackageList of the interface.
func (f *packagesFacet) listValue(items []packageItem) any {
	out := make([]any, len(items))
	for i, p := range items {
		m := map[string]any{"id": p.ID, "name": p.Name, "description": p.Description, "installed": p.Installed}
		if p.Size > 0 {
			m["size"] = p.Size
		}
		out[i] = f.t.MustStruct("Package", m)
	}
	return f.t.MustStruct("PackageList", map[string]any{"items": out})
}

// search searches one source. A source whose program is not installed
// answers nothing.
func (f *packagesFacet) search(ctx context.Context, in searchInput) ([]packageItem, error) {
	if err := validText(in.Text); err != nil {
		return nil, err
	}
	limit := in.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 50 {
		limit = 50
	}
	switch in.Source {
	case "apt":
		return f.aptSearch(ctx, in.Text, limit)
	case "npm":
		return f.npmSearch(ctx, in.Text, limit)
	case "pipx":
		return f.pipxSearch(ctx, in.Text)
	}
	return nil, fmt.Errorf("%w: %q is not a package source: apt, npm or pipx", errInvalid, in.Source)
}

// show looks up packages by id, in the order they are asked for.
func (f *packagesFacet) show(ctx context.Context, ids []string) ([]packageItem, error) {
	refs := make([]packageRef, len(ids))
	for i, id := range ids {
		r, err := parseID(id)
		if err != nil {
			return nil, err
		}
		refs[i] = r
	}
	at := map[string]packageItem{}
	var aptNames []string
	for _, r := range refs {
		if r.Source == "apt" {
			aptNames = append(aptNames, r.Name)
		}
	}
	if len(aptNames) > 0 {
		items, err := f.aptItems(ctx, aptNames)
		if err != nil {
			return nil, err
		}
		for _, p := range items {
			at[p.ID] = p
		}
	}
	for _, r := range refs {
		if r.Source == "apt" {
			continue
		}
		var items []packageItem
		var err error
		switch r.Source {
		case "npm":
			items, err = f.npmSearch(ctx, r.Name, 50)
		case "pipx":
			items, err = f.pipxLookup(ctx, r.Name)
		}
		if err != nil {
			return nil, err
		}
		for _, p := range items {
			if p.ID == r.Source+":"+r.Name {
				at[p.ID] = p
				break
			}
		}
	}
	out := make([]packageItem, 0, len(refs))
	seen := make(map[string]bool, len(refs))
	for _, r := range refs {
		id := r.Source + ":" + r.Name
		if seen[id] {
			continue
		}
		seen[id] = true
		if p, ok := at[id]; ok {
			out = append(out, p)
		}
	}
	return out, nil
}

// packageRef is a package id split into its source and name.
type packageRef struct{ Source, Name string }

func parseID(id string) (packageRef, error) {
	r := packageRef{Source: "apt", Name: id}
	if i := strings.IndexByte(id, ':'); i >= 0 {
		r = packageRef{Source: id[:i], Name: id[i+1:]}
	}
	if r.Name == "" {
		return packageRef{}, fmt.Errorf("%w: %q has no package name", errInvalid, id)
	}
	switch r.Source {
	case "apt", "npm", "pipx":
		return r, nil
	}
	return packageRef{}, fmt.Errorf("%w: %q is not a package source: apt, npm or pipx", errInvalid, r.Source)
}

// validText refuses what the programs or the registry should not get.
func validText(text string) error {
	if utf8.RuneCountInString(text) > 100 {
		return fmt.Errorf("%w: search text is longer than 100 characters", errInvalid)
	}
	for _, r := range text {
		if unicode.IsControl(r) {
			return fmt.Errorf("%w: search text holds a control character", errInvalid)
		}
	}
	return nil
}

// aptSearch lists the names apt-cache finds, then reads them in one call.
func (f *packagesFacet) aptSearch(ctx context.Context, text string, limit int) ([]packageItem, error) {
	prog := f.find("apt-cache")
	if prog == "" {
		return nil, nil
	}
	out, err := f.run(ctx, []string{prog, "search", "--names-only", "--", text}, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: apt-cache search: %v", errUnavailable, err)
	}
	var names []string
	seen := map[string]bool{}
	for _, line := range strings.Split(string(out), "\n") {
		name, _, _ := strings.Cut(line, " - ")
		name = strings.TrimSpace(name)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		names = append(names, name)
		if len(names) == limit {
			break
		}
	}
	return f.aptItems(ctx, names)
}

// aptItems reads exact package names with apt-cache show, and what dpkg
// says is installed.
func (f *packagesFacet) aptItems(ctx context.Context, names []string) ([]packageItem, error) {
	if len(names) == 0 {
		return nil, nil
	}
	prog := f.find("apt-cache")
	if prog == "" {
		return nil, nil
	}
	argv := append([]string{prog, "show", "--no-all-versions", "--"}, names...)
	out, err := f.run(ctx, argv, nil)
	if err != nil && len(out) == 0 {
		return nil, fmt.Errorf("%w: apt-cache show: %v", errUnavailable, err)
	}
	shown := parseShow(out)
	installed := f.dpkgInstalled(ctx, names)
	items := make([]packageItem, 0, len(names))
	for _, name := range names {
		s, ok := shown[name]
		if !ok {
			continue
		}
		items = append(items, packageItem{ID: "apt:" + name, Name: name, Description: s.description,
			Size: s.size, Installed: installed[name]})
	}
	return items, nil
}

// shown is what apt-cache show says about a package.
type shown struct {
	description string
	size        int64
}

// parseShow reads apt-cache show's stanzas by package name.
func parseShow(out []byte) map[string]shown {
	all := map[string]shown{}
	var name, description, descriptionEn string
	var size int64
	flush := func() {
		if name == "" {
			return
		}
		if descriptionEn != "" {
			description = descriptionEn
		}
		all[name] = shown{description: description, size: size}
		name, description, descriptionEn, size = "", "", "", 0
	}
	for _, line := range strings.Split(string(out), "\n") {
		if line == "" {
			flush()
			continue
		}
		if strings.HasPrefix(line, " ") {
			continue
		}
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		val = strings.TrimSpace(val)
		switch key {
		case "Package":
			name = val
		case "Description":
			description = val
		case "Description-en":
			descriptionEn = val
		case "Installed-Size":
			if n, err := strconv.ParseInt(val, 10, 64); err == nil {
				size = n * 1024
			}
		}
	}
	flush()
	return all
}

// dpkgInstalled reads which names dpkg has installed. A name dpkg does
// not know is not installed.
func (f *packagesFacet) dpkgInstalled(ctx context.Context, names []string) map[string]bool {
	prog := f.find("dpkg-query")
	if prog == "" || len(names) == 0 {
		return nil
	}
	argv := append([]string{prog, "-W", "-f=${Package} ${Status}\n", "--"}, names...)
	out, err := f.run(ctx, argv, nil)
	if err != nil && len(out) == 0 {
		return nil
	}
	installed := map[string]bool{}
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 4 && fields[1] == "install" && fields[2] == "ok" && fields[3] == "installed" {
			installed[fields[0]] = true
		}
	}
	return installed
}

// npmSearch searches the npm registry.
func (f *packagesFacet) npmSearch(ctx context.Context, text string, limit int) ([]packageItem, error) {
	if f.find("npm") == "" {
		return nil, nil
	}
	u := strings.TrimSuffix(f.npmBase, "/") + "/-/v1/search?text=" + url.QueryEscape(text) + "&size=" + strconv.Itoa(limit)
	body, err := f.get(ctx, u)
	if err != nil {
		return nil, fmt.Errorf("%w: npm registry: %v", errUnavailable, err)
	}
	var res struct {
		Objects []struct {
			Package struct {
				Name        string `json:"name"`
				Description string `json:"description"`
			} `json:"package"`
		} `json:"objects"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, fmt.Errorf("%w: npm registry: %v", errUnavailable, err)
	}
	installed := f.npmInstalled(ctx)
	items := make([]packageItem, 0, len(res.Objects))
	for _, o := range res.Objects {
		name := o.Package.Name
		if name == "" {
			continue
		}
		items = append(items, packageItem{ID: "npm:" + name, Name: name, Description: o.Package.Description, Installed: installed[name]})
	}
	return items, nil
}

// npmInstalled reads the global packages npm has.
func (f *packagesFacet) npmInstalled(ctx context.Context) map[string]bool {
	prog := f.find("npm")
	if prog == "" {
		return nil
	}
	out, err := f.run(ctx, []string{prog, "ls", "-g", "--json", "--depth=0"}, nil)
	if err != nil && len(out) == 0 {
		return nil
	}
	var res struct {
		Dependencies map[string]any `json:"dependencies"`
	}
	if json.Unmarshal(out, &res) != nil {
		return nil
	}
	installed := make(map[string]bool, len(res.Dependencies))
	for name := range res.Dependencies {
		installed[name] = true
	}
	return installed
}

// pipxSearch looks a pipx package up by its exact name.
func (f *packagesFacet) pipxSearch(ctx context.Context, text string) ([]packageItem, error) {
	if text == "" {
		return nil, nil
	}
	return f.pipxLookup(ctx, text)
}

// pipxLookup reads a package's summary from PyPI, which has no search
// API, and what pipx has installed.
func (f *packagesFacet) pipxLookup(ctx context.Context, name string) ([]packageItem, error) {
	if f.find("pipx") == "" {
		return nil, nil
	}
	u := strings.TrimSuffix(f.pypiBase, "/") + "/pypi/" + url.PathEscape(name) + "/json"
	body, status, err := f.getStatus(ctx, u)
	if err != nil {
		return nil, fmt.Errorf("%w: PyPI: %v", errUnavailable, err)
	}
	if status == http.StatusNotFound {
		return nil, nil
	}
	if status < 200 || status > 299 {
		return nil, fmt.Errorf("%w: PyPI answered %d for %s", errUnavailable, status, name)
	}
	var res struct {
		Info struct {
			Name    string `json:"name"`
			Summary string `json:"summary"`
		} `json:"info"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, fmt.Errorf("%w: PyPI: %v", errUnavailable, err)
	}
	if res.Info.Name == "" {
		return nil, nil
	}
	installed := f.pipxInstalled(ctx)
	return []packageItem{{ID: "pipx:" + res.Info.Name, Name: res.Info.Name, Description: res.Info.Summary, Installed: installed[res.Info.Name]}}, nil
}

// pipxInstalled reads the applications pipx has.
func (f *packagesFacet) pipxInstalled(ctx context.Context) map[string]bool {
	prog := f.find("pipx")
	if prog == "" {
		return nil
	}
	out, err := f.run(ctx, []string{prog, "list", "--json"}, nil)
	if err != nil && len(out) == 0 {
		return nil
	}
	var res struct {
		Venvs map[string]any `json:"venvs"`
	}
	if json.Unmarshal(out, &res) != nil {
		return nil
	}
	installed := make(map[string]bool, len(res.Venvs))
	for name := range res.Venvs {
		installed[name] = true
	}
	return installed
}

// intOf reads an Int field, or 0.
func intOf(m map[string]any, k string) int64 {
	switch v := m[k].(type) {
	case int64:
		return v
	case uint64:
		return int64(v)
	}
	return 0
}

func (f *packagesFacet) get(ctx context.Context, u string) ([]byte, error) {
	body, status, err := f.getStatus(ctx, u)
	if err != nil {
		return nil, err
	}
	if status < 200 || status > 299 {
		return nil, fmt.Errorf("%s answered %d", u, status)
	}
	return body, nil
}

func (f *packagesFacet) getStatus(ctx context.Context, u string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, 0, err
	}
	res, err := f.client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return nil, res.StatusCode, err
	}
	return body, res.StatusCode, nil
}

package forges

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/transport/mem"
	"github.com/aiviarium/sparrow/go/wire"

	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
)

// fakeHost stands in for the agent's machine: it answers the CLIs from
// fixtures and knows a folder tree for clone.
type fakeHost struct {
	has    map[string]bool
	root   string
	dirs   map[string][]string // folder -> its entries; missing means absent
	runs   [][]string
	envs   []map[string]string
	run    func(argv []string) ([]byte, error)
	stream func(argv []string, line func(string)) error
	// streamed records the args of each Stream.
	streamed [][]string
	removed  []string
}

func newFakeHost() *fakeHost {
	return &fakeHost{has: map[string]bool{"git": true}, root: "/home/agent", dirs: map[string][]string{}}
}

func (f *fakeHost) Has(cli string) bool { return f.has[cli] }

func (f *fakeHost) Locate(path string) (string, error) {
	if path != f.root && !strings.HasPrefix(path, f.root+"/") {
		return "", fmt.Errorf("%s is outside the agent's file roots", path)
	}
	return path, nil
}

func (f *fakeHost) Run(_ context.Context, argv []string, env map[string]string) ([]byte, error) {
	f.runs = append(f.runs, argv)
	f.envs = append(f.envs, env)
	if f.run != nil {
		if out, err := f.run(argv); out != nil || err != nil {
			return out, err
		}
	}
	switch argv[0] {
	case "ls":
		dir := argv[len(argv)-1]
		if entries, ok := f.dirs[dir]; ok {
			return []byte(strings.Join(entries, "\n")), nil
		}
		return nil, fmt.Errorf("ls: %s: no such file or directory", dir)
	case "mkdir":
		dir := argv[len(argv)-1]
		for {
			f.dirs[dir] = nil
			parent := dir
			if i := strings.LastIndex(parent, "/"); i > 0 {
				parent = parent[:i]
			} else {
				break
			}
			if parent == dir {
				break
			}
			dir = parent
			if dir == f.root {
				break
			}
		}
		return nil, nil
	case "rm":
		dir := argv[len(argv)-1]
		f.removed = append(f.removed, dir)
		for p := range f.dirs {
			if p == dir || strings.HasPrefix(p, dir+"/") {
				delete(f.dirs, p)
			}
		}
		return nil, nil
	case "git":
		return nil, nil
	}
	return nil, fmt.Errorf("no fixture for %v", argv)
}

func (f *fakeHost) Stream(_ context.Context, argv []string, env map[string]string, line func(string)) error {
	f.runs = append(f.runs, argv)
	f.envs = append(f.envs, env)
	f.streamed = append(f.streamed, argv)
	if f.stream != nil {
		return f.stream(argv, line)
	}
	return nil
}

// served is a provider under test.
type served struct {
	host  *fakeHost
	ty    *sval.Types
	call  func(method string, in any) (any, error)
	open  func(method string, in any) *session.ClientCall
	close func()
}

func serve(t *testing.T, host *fakeHost, mod func(*provider)) *served {
	t.Helper()
	p := newProvider(Options{Host: host})
	if mod != nil {
		mod(p)
	}
	f, err := p.facet("host.0a.forges")
	if err != nil {
		t.Fatal(err)
	}
	conform.AssertImplements(t, f, interfaces.Forges)
	ctx, cancel := context.WithCancel(context.Background())
	srv := node.New(node.Options{ID: "host.0a"})
	if _, err := srv.Add(ctx, f); err != nil {
		t.Fatal(err)
	}
	c, s := mem.Pipe(mem.Options{})
	go func() { _ = srv.Serve(ctx, s, nil) }()
	client := node.New(node.Options{})
	if err := client.Connect(ctx, c, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close(); cancel() })
	opts := func() *session.CallOptions {
		o := &session.CallOptions{Metadata: wire.Metadata{}}
		o.Metadata.SetPrincipal("user:ada")
		return o
	}
	name := f.Def.Name
	sv := &served{host: host, ty: sval.New(&f.Def), close: cancel}
	sv.call = func(method string, in any) (any, error) {
		cc, err := client.Open(ctx, name, method, in, opts())
		if err != nil {
			return nil, err
		}
		return cc.Response(ctx)
	}
	sv.open = func(method string, in any) *session.ClientCall {
		cc, err := client.Open(ctx, name, method, in, opts())
		if err != nil {
			t.Fatal(err)
		}
		return cc
	}
	return sv
}

// struct makes an input of the interface's type.
func (s *served) struct_(typ string, m map[string]any) any {
	return s.ty.MustStruct(typ, m)
}

func (s *served) fields(t *testing.T, typ string, v any) map[string]any {
	t.Helper()
	m, err := s.ty.Fields(typ, v)
	if err != nil {
		t.Fatalf("%s: %v", typ, err)
	}
	return m
}

func list(t *testing.T, v any) []any {
	t.Helper()
	l, ok := v.([]any)
	if !ok {
		t.Fatalf("not a list: %T %v", v, v)
	}
	return l
}

// statusOf is the core code of a call's error.
func statusOf(err error) status.Code {
	return session.Code(err)
}

// cli answers a CLI invocation by its joined arguments.
func cli(answers map[string]string, errs map[string]error) func([]string) ([]byte, error) {
	return func(argv []string) ([]byte, error) {
		key := strings.Join(argv, " ")
		if err := errs[key]; err != nil {
			return []byte(answers[key]), err
		}
		if out, ok := answers[key]; ok {
			return []byte(out), nil
		}
		return nil, fmt.Errorf("no fixture for %q", key)
	}
}

func TestAccountsGitHub(t *testing.T) {
	host := newFakeHost()
	host.has["gh"] = true
	host.run = cli(map[string]string{
		"gh auth status --json hosts": `{"hosts":{
			"github.com":[{"active":false,"host":"github.com","login":"old","state":"success"},
			              {"active":true,"host":"github.com","login":"ada","state":"success"}],
			"git.example.com":[{"active":true,"host":"git.example.com","login":"ada","state":"success"}]}}`,
	}, nil)
	s := serve(t, host, nil)
	v, err := s.call("Forges.accounts", nil)
	if err != nil {
		t.Fatal(err)
	}
	l := list(t, v)
	if len(l) != 2 {
		t.Fatalf("accounts: %v", l)
	}
	got := map[string]string{}
	for _, a := range l {
		m := s.fields(t, "ForgeAccount", a)
		got[fmt.Sprint(m["host"])] = fmt.Sprint(m["login"])
		if m["forge"] != "github" || m["cli"] != "gh" {
			t.Fatalf("account: %v", m)
		}
	}
	if got["github.com"] != "ada" || got["git.example.com"] != "ada" {
		t.Fatalf("accounts: %v", got)
	}
}

func TestAccountsSkipsMissingCLI(t *testing.T) {
	host := newFakeHost()
	s := serve(t, host, nil)
	v, err := s.call("Forges.accounts", nil)
	if err != nil {
		t.Fatal(err)
	}
	if l := list(t, v); len(l) != 0 {
		t.Fatalf("accounts without CLIs: %v", l)
	}
}

func TestOwnersGitHub(t *testing.T) {
	host := newFakeHost()
	host.has["gh"] = true
	host.run = cli(map[string]string{
		"gh api --hostname github.com user --jq .login":                    "ada\n",
		"gh api --hostname github.com --paginate user/orgs --jq .[].login": "acme\nstudio\n",
	}, nil)
	s := serve(t, host, nil)
	v, err := s.call("Forges.owners", s.struct_("ForgeHost", map[string]any{"forge": "github", "host": "github.com"}))
	if err != nil {
		t.Fatal(err)
	}
	got := fmt.Sprint(list(t, v))
	if got != "[ada acme studio]" {
		t.Fatalf("owners: %v", got)
	}
	env := host.envs[len(host.envs)-1]
	if env["GH_PROMPT_DISABLED"] != "1" || env["GIT_TERMINAL_PROMPT"] != "0" || env["NO_COLOR"] != "1" {
		t.Fatalf("gh's environment: %v", env)
	}
}

func TestRepositoriesGitHub(t *testing.T) {
	host := newFakeHost()
	host.has["gh"] = true
	host.run = cli(map[string]string{
		"gh api --hostname github.com --paginate user/repos?per_page=100&sort=pushed&affiliation=owner,collaborator,organization_member": `[
			{"full_name":"ada/game","name":"game","description":"A game","private":false,"default_branch":"main",
			 "clone_url":"https://github.com/ada/game.git","ssh_url":"git@github.com:ada/game.git","html_url":"https://github.com/ada/game",
			 "owner":{"login":"ada"},"pushed_at":"2026-01-02T03:04:05Z","updated_at":"2026-01-01T00:00:00Z"},
			{"full_name":"acme/tools","name":"tools","description":"Ada's tools","private":true,"default_branch":"trunk",
			 "clone_url":"https://github.com/acme/tools.git","ssh_url":"git@github.com:acme/tools.git","html_url":"https://github.com/acme/tools",
			 "owner":{"login":"acme"},"pushed_at":"2026-02-02T00:00:00Z"}][
			{"full_name":"acme/other","name":"other","description":"nothing","private":false,
			 "clone_url":"https://github.com/acme/other.git","html_url":"https://github.com/acme/other","owner":{"login":"acme"}}]`,
	}, nil)
	s := serve(t, host, nil)
	v, err := s.call("Forges.repositories", s.struct_("RepoQuery", map[string]any{"forge": "github", "host": "github.com",
		"owner": "ACME", "search": "TOOLS"}))
	if err != nil {
		t.Fatal(err)
	}
	l := list(t, v)
	if len(l) != 1 {
		t.Fatalf("repositories: %v", l)
	}
	m := s.fields(t, "RemoteRepo", l[0])
	if m["fullName"] != "acme/tools" || m["owner"] != "acme" || m["private"] != true ||
		m["defaultBranch"] != "trunk" || m["cloneUrl"] != "https://github.com/acme/tools.git" ||
		m["webUrl"] != "https://github.com/acme/tools" {
		t.Fatalf("repository: %v", m)
	}
	if _, ok := m["updatedAt"]; !ok {
		t.Fatalf("no updatedAt: %v", m)
	}
}

func TestRepositoriesCap(t *testing.T) {
	host := newFakeHost()
	host.has["gh"] = true
	var b strings.Builder
	b.WriteString("[")
	for i := 0; i < maxRepositories+5; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"full_name":"ada/r%d","name":"r%d","owner":{"login":"ada"},"clone_url":"https://example.test/r%d.git","html_url":"https://example.test/r%d"}`, i, i, i, i)
	}
	b.WriteString("]")
	host.run = cli(map[string]string{
		"gh api --hostname github.com --paginate user/repos?per_page=100&sort=pushed&affiliation=owner,collaborator,organization_member": b.String(),
	}, nil)
	s := serve(t, host, nil)
	v, err := s.call("Forges.repositories", s.struct_("RepoQuery", map[string]any{"forge": "github", "host": "github.com"}))
	if err != nil {
		t.Fatal(err)
	}
	if l := list(t, v); len(l) != maxRepositories {
		t.Fatalf("repositories: %d", len(l))
	}
}

func TestMissingCLI(t *testing.T) {
	host := newFakeHost()
	host.has["gh"] = false
	s := serve(t, host, nil)
	for _, method := range []string{"Forges.owners", "Forges.repositories"} {
		in := s.struct_("ForgeHost", map[string]any{"forge": "github", "host": "github.com"})
		if method == "Forges.repositories" {
			in = s.struct_("RepoQuery", map[string]any{"forge": "github", "host": "github.com"})
		}
		_, err := s.call(method, in)
		if statusOf(err) != status.FailedPrecondition || !strings.Contains(err.Error(), "gh is not installed on this machine") {
			t.Fatalf("%s with no gh: %v", method, err)
		}
	}
}

func TestUnknownForge(t *testing.T) {
	s := serve(t, newFakeHost(), nil)
	_, err := s.call("Forges.owners", s.struct_("ForgeHost", map[string]any{"forge": "bitbucket", "host": "bitbucket.org"}))
	if statusOf(err) != status.InvalidArgument {
		t.Fatalf("unknown forge: %v", err)
	}
}

// glabStatus is real glab auth status output: one signed-in host and one
// that needs a login, which exits non-zero.
const glabStatus = `gitlab.com
  ✓ Logged in to gitlab.com as ada (/home/ada/.config/glab-cli/config.yml)
  ✓ Git operations for gitlab.com configured to use ssh protocol.
  ✓ API calls for gitlab.com are made over https protocol
  ✓ REST API Endpoint: https://gitlab.com/api/v4/
  ✓ GraphQL Endpoint: https://gitlab.com/api/graphql/

git.example.com
  x API call not authenticated. Run ` + "`glab auth login`" + ` to authenticate.
`

func TestAccountsGitLab(t *testing.T) {
	host := newFakeHost()
	host.has["glab"] = true
	host.run = cli(map[string]string{"glab auth status": glabStatus}, map[string]error{"glab auth status": fmt.Errorf("exit status 1")})
	s := serve(t, host, nil)
	v, err := s.call("Forges.accounts", nil)
	if err != nil {
		t.Fatal(err)
	}
	l := list(t, v)
	if len(l) != 1 {
		t.Fatalf("accounts: %v", l)
	}
	m := s.fields(t, "ForgeAccount", l[0])
	if m["forge"] != "gitlab" || m["host"] != "gitlab.com" || m["login"] != "ada" || m["cli"] != "glab" {
		t.Fatalf("account: %v", m)
	}
}

func TestOwnersAndRepositoriesGitLab(t *testing.T) {
	host := newFakeHost()
	host.has["glab"] = true
	host.run = cli(map[string]string{
		"glab api --hostname gitlab.com user":                                               `{"username":"ada"}`,
		"glab api --hostname gitlab.com --paginate groups?min_access_level=10&per_page=100": `[{"full_path":"acme"},{"full_path":"acme/sub"}]`,
		"glab api --hostname gitlab.com --paginate projects?membership=true&per_page=100&order_by=last_activity_at": `[
			{"path_with_namespace":"acme/game","namespace":{"full_path":"acme"},"path":"game","description":"A game",
			 "visibility":"private","default_branch":"main","http_url_to_repo":"https://gitlab.com/acme/game.git",
			 "ssh_url_to_repo":"git@gitlab.com:acme/game.git","web_url":"https://gitlab.com/acme/game",
			 "last_activity_at":"2026-03-04T05:06:07Z"},
			{"path_with_namespace":"ada/dotfiles","namespace":{"full_path":"ada"},"path":"dotfiles",
			 "visibility":"public","http_url_to_repo":"https://gitlab.com/ada/dotfiles.git","web_url":"https://gitlab.com/ada/dotfiles"}]`,
	}, nil)
	s := serve(t, host, nil)
	v, err := s.call("Forges.owners", s.struct_("ForgeHost", map[string]any{"forge": "gitlab", "host": "gitlab.com"}))
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(list(t, v)); got != "[ada acme acme/sub]" {
		t.Fatalf("owners: %v", got)
	}
	v, err = s.call("Forges.repositories", s.struct_("RepoQuery", map[string]any{"forge": "gitlab", "host": "gitlab.com"}))
	if err != nil {
		t.Fatal(err)
	}
	if l := list(t, v); len(l) != 2 {
		t.Fatalf("repositories: %v", l)
	}
	m := s.fields(t, "RemoteRepo", list(t, v)[0])
	if m["fullName"] != "acme/game" || m["name"] != "game" || m["private"] != true ||
		m["cloneUrl"] != "https://gitlab.com/acme/game.git" || m["sshUrl"] != "git@gitlab.com:acme/game.git" ||
		m["webUrl"] != "https://gitlab.com/acme/game" {
		t.Fatalf("repository: %v", m)
	}
	if env := host.envs[len(host.envs)-1]; env["GLAB_NO_PROMPT"] != "1" || env["NO_PROMPT"] != "1" {
		t.Fatalf("glab's environment: %v", env)
	}
}

func TestNotSignedIn(t *testing.T) {
	host := newFakeHost()
	host.has["glab"] = true
	host.run = func([]string) ([]byte, error) {
		return nil, fmt.Errorf("glab: not logged in to gitlab.com; run `glab auth login`")
	}
	s := serve(t, host, nil)
	_, err := s.call("Forges.owners", s.struct_("ForgeHost", map[string]any{"forge": "gitlab", "host": "gitlab.com"}))
	if statusOf(err) != status.FailedPrecondition || !strings.Contains(err.Error(), "not signed in to gitlab.com") {
		t.Fatalf("not signed in: %v", err)
	}
}

func TestForgejo(t *testing.T) {
	host := newFakeHost()
	host.has["tea"] = true
	host.run = cli(map[string]string{
		"tea logins list --output json":                       `[{"name":"studio","url":"https://code.example.com","user":"ada"}]`,
		"tea organizations list --login studio --output json": `[{"username":"acme","name":"Acme"}]`,
		"tea repos list --login studio --output json --limit 1000 --fields owner,name,description,type,ssh,url,updated": `[
			{"owner":{"login":"ada"},"name":"game","description":"A game","type":"private","ssh":"git@code.example.com:ada/game.git",
			 "url":"https://code.example.com/ada/game","updated":"2026-04-05T06:07:08Z"},
			{"owner":"acme","name":"tools","description":"Shared","type":"public",
			 "url":"https://code.example.com/acme/tools","updated":"2026-04-06T00:00:00Z"}]`,
	}, nil)
	s := serve(t, host, nil)
	v, err := s.call("Forges.accounts", nil)
	if err != nil {
		t.Fatal(err)
	}
	m := s.fields(t, "ForgeAccount", list(t, v)[0])
	if m["forge"] != "forgejo" || m["host"] != "code.example.com" || m["login"] != "ada" || m["cli"] != "tea" {
		t.Fatalf("account: %v", m)
	}
	v, err = s.call("Forges.owners", s.struct_("ForgeHost", map[string]any{"forge": "forgejo", "host": "code.example.com"}))
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(list(t, v)); got != "[ada acme]" {
		t.Fatalf("owners: %v", got)
	}
	v, err = s.call("Forges.repositories", s.struct_("RepoQuery", map[string]any{"forge": "forgejo", "host": "code.example.com"}))
	if err != nil {
		t.Fatal(err)
	}
	l := list(t, v)
	if len(l) != 2 {
		t.Fatalf("repositories: %v", l)
	}
	first := s.fields(t, "RemoteRepo", l[0])
	if first["fullName"] != "ada/game" || first["owner"] != "ada" || first["private"] != true ||
		first["cloneUrl"] != "https://code.example.com/ada/game.git" || first["webUrl"] != "https://code.example.com/ada/game" {
		t.Fatalf("repository: %v", first)
	}
	second := s.fields(t, "RemoteRepo", l[1])
	if second["owner"] != "acme" || second["private"] != false {
		t.Fatalf("repository: %v", second)
	}
}

func TestForgejoNotSignedIn(t *testing.T) {
	host := newFakeHost()
	host.has["tea"] = true
	host.run = cli(map[string]string{"tea logins list --output json": `[]`}, nil)
	s := serve(t, host, nil)
	_, err := s.call("Forges.repositories", s.struct_("RepoQuery", map[string]any{"forge": "forgejo", "host": "code.example.com"}))
	if statusOf(err) != status.FailedPrecondition || !strings.Contains(err.Error(), "not signed in to code.example.com") {
		t.Fatalf("not signed in: %v", err)
	}
}

// stream reads a clone's events.
func (s *served) stream(t *testing.T, cc *session.ClientCall) (events []string, paths []string, err error) {
	t.Helper()
	ctx := context.Background()
	for {
		v, err := cc.Recv(ctx)
		if err == io.EOF {
			return events, paths, nil
		}
		if err != nil {
			return events, paths, err
		}
		m := s.fields(t, "CloneEvent", v)
		if line, ok := m["line"].(string); ok {
			events = append(events, line)
		}
		if path, ok := m["path"].(string); ok {
			paths = append(paths, path)
		}
	}
}

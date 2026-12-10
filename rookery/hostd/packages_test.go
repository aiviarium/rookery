//go:build linux

package hostd

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
)

type fakePackages struct {
	find  map[string]string
	run   func(argv []string) ([]byte, error)
	calls [][]string
}

func (f *fakePackages) Find(program string) string { return f.find[program] }

func (f *fakePackages) Run(_ context.Context, argv []string, _ map[string]string) ([]byte, error) {
	f.calls = append(f.calls, argv)
	return f.run(argv)
}

func (f *fakePackages) commands() [][]string { return f.calls }

func newTestPackages(t *testing.T, cmd *fakePackages) *packagesFacet {
	t.Helper()
	f := newPackagesFacet("host.studio.packages", cmd.Run, cmd.Find)
	f.wire = func(err error) error { return err }
	return f
}

func TestImplementsPackagesInterface(t *testing.T) {
	f := newTestPackages(t, &fakePackages{find: map[string]string{}, run: func([]string) ([]byte, error) { return nil, nil }})
	facet, err := f.facet()
	if err != nil {
		t.Fatal(err)
	}
	conform.AssertImplements(t, facet, interfaces.Packages)
}

func TestAptSearch(t *testing.T) {
	cmd := &fakePackages{
		find: map[string]string{"apt-cache": "/usr/bin/apt-cache", "dpkg-query": "/usr/bin/dpkg-query"},
		run: func(argv []string) ([]byte, error) {
			switch {
			case argv[0] == "/usr/bin/apt-cache" && argv[1] == "search":
				return []byte("gimp - GNU Image Manipulation Program\nkrita - Digital painting\n"), nil
			case argv[0] == "/usr/bin/apt-cache" && argv[1] == "show":
				return []byte("Package: gimp\nDescription-en: GNU Image Manipulation Program\n A long description.\nInstalled-Size: 19566\n\n" +
					"Package: krita\nDescription: Digital painting\nInstalled-Size: 80795\n"), nil
			case argv[0] == "/usr/bin/dpkg-query":
				return []byte("gimp install ok installed\nkrita deinstall ok config-files\n"), nil
			}
			return nil, fmt.Errorf("unexpected command %q", argv)
		},
	}
	f := newTestPackages(t, cmd)
	items, err := f.search(context.Background(), searchInput{Source: "apt", Text: "gimp", Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("search found %+v", items)
	}
	got := items[0]
	if got.ID != "apt:gimp" || got.Name != "gimp" || got.Description != "GNU Image Manipulation Program" ||
		got.Size != 19566*1024 || !got.Installed {
		t.Fatalf("the item is %+v", got)
	}
	show := cmd.commands()[1]
	if len(show) != 5 || show[4] != "gimp" {
		t.Fatalf("apt-cache show got %q", show)
	}

	items, err = f.show(context.Background(), []string{"apt:krita", "apt:gimp"})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].ID != "apt:krita" || items[1].ID != "apt:gimp" {
		t.Fatalf("show answered %+v", items)
	}
	if items[1].Description != "GNU Image Manipulation Program" || !items[1].Installed {
		t.Fatalf("the shown gimp is %+v", items[1])
	}
	if items[0].Description != "Digital painting" || items[0].Installed {
		t.Fatalf("the shown krita is %+v", items[0])
	}
}

func TestAptDefaultLimit(t *testing.T) {
	var lines []string
	for i := range 60 {
		lines = append(lines, fmt.Sprintf("pkg%02d - package %d", i, i))
	}
	cmd := &fakePackages{
		find: map[string]string{"apt-cache": "/usr/bin/apt-cache", "dpkg-query": "/usr/bin/dpkg-query"},
		run: func(argv []string) ([]byte, error) {
			if argv[1] == "search" {
				return []byte(strings.Join(lines, "\n")), nil
			}
			return nil, nil
		},
	}
	f := newTestPackages(t, cmd)
	if _, err := f.search(context.Background(), searchInput{Source: "apt", Text: "package"}); err != nil {
		t.Fatal(err)
	}
	show := cmd.commands()[1]
	if len(show) != 4+20 {
		t.Fatalf("apt-cache show got %d arguments, want 20 names", len(show)-4)
	}
}

func TestNpmAndPipx(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/-/v1/search":
			if r.URL.Query().Get("text") != "ripgrep" || r.URL.Query().Get("size") != "10" {
				t.Errorf("the registry got %q", r.URL.RawQuery)
			}
			fmt.Fprint(w, `{"objects":[{"package":{"name":"ripgrep","description":"Fast search"}}]}`)
		case "/pypi/ruff/json":
			fmt.Fprint(w, `{"info":{"name":"ruff","summary":"Fast Python linter"}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cmd := &fakePackages{
		find: map[string]string{"npm": "/home/ada/.local/share/mise/shims/npm", "pipx": "/usr/bin/pipx"},
		run: func(argv []string) ([]byte, error) {
			switch argv[1] {
			case "ls":
				return []byte(`{"dependencies":{"ripgrep":{"version":"1.0.0"}}}`), nil
			case "list":
				return []byte(`{"venvs":{"ruff":{"metadata":{"main_package":"ruff"}}}}`), nil
			}
			return nil, fmt.Errorf("unexpected command %q", argv)
		},
	}
	f := newTestPackages(t, cmd)
	f.npmBase, f.pypiBase, f.client = srv.URL, srv.URL, srv.Client()

	items, err := f.search(context.Background(), searchInput{Source: "npm", Text: "ripgrep", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].ID != "npm:ripgrep" || items[0].Description != "Fast search" || !items[0].Installed || items[0].Size != 0 {
		t.Fatalf("npm search answered %+v", items)
	}

	items, err = f.search(context.Background(), searchInput{Source: "pipx", Text: "ruff"})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].ID != "pipx:ruff" || items[0].Description != "Fast Python linter" || !items[0].Installed {
		t.Fatalf("pipx search answered %+v", items)
	}

	items, err = f.search(context.Background(), searchInput{Source: "pipx", Text: "missing"})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 {
		t.Fatalf("PyPI's 404 answered %+v", items)
	}
}

func TestSearchRefusals(t *testing.T) {
	f := newTestPackages(t, &fakePackages{find: map[string]string{}, run: func([]string) ([]byte, error) {
		t.Fatal("a missing program must not run")
		return nil, nil
	}})
	for _, in := range []searchInput{
		{Source: "apt", Text: strings.Repeat("a", 101)},
		{Source: "apt", Text: "a\nb"},
		{Source: "cargo", Text: "x"},
	} {
		if _, err := f.search(context.Background(), in); !errors.Is(err, errInvalid) {
			t.Errorf("search(%+v) gave %v, want invalid_argument", in, err)
		}
	}
	for _, source := range []string{"apt", "npm", "pipx"} {
		items, err := f.search(context.Background(), searchInput{Source: source, Text: "gimp"})
		if err != nil || len(items) != 0 {
			t.Errorf("a missing %s tool answered %+v, %v", source, items, err)
		}
	}
}

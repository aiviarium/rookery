package forges

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/status"
)

func TestCloneURLs(t *testing.T) {
	ok := []string{
		"https://github.com/ada/game.git",
		"https://github.com/ada/game",
		"ssh://git@github.com/ada/game.git",
		"ssh://github.com:2222/ada/game.git",
		"git@github.com:ada/game.git",
		"ada@git.example.com:ada/game",
	}
	for _, u := range ok {
		if !cloneURL(u) {
			t.Errorf("%q should clone", u)
		}
	}
	bad := []string{"file:///x", "ext::sh -c id", "-u", "/tmp/x", "git@host:-x", "", "https:///x", "git@host:", "ssh://"}
	for _, u := range bad {
		if cloneURL(u) {
			t.Errorf("%q should be refused", u)
		}
	}
}

func TestCloneRefusesOtherAddresses(t *testing.T) {
	for _, u := range []string{"file:///x", "ext::sh", "-u", "/tmp/x", "git@host:-x"} {
		host := newFakeHost()
		s := serve(t, host, nil)
		cc := s.open("Forges.clone", s.struct_("Clone", map[string]any{"url": u, "path": "/home/agent/game"}))
		_, _, err := s.stream(t, cc)
		if statusOf(err) != status.InvalidArgument {
			t.Fatalf("%q: %v", u, err)
		}
		if len(host.runs) != 0 {
			t.Fatalf("%q ran %v", u, host.runs)
		}
	}
}

func TestCloneRefusesNonEmptyFolder(t *testing.T) {
	host := newFakeHost()
	host.dirs["/home/agent/game"] = []string{"README.md"}
	s := serve(t, host, nil)
	cc := s.open("Forges.clone", s.struct_("Clone", map[string]any{"url": "https://github.com/ada/game.git", "path": "/home/agent/game"}))
	_, _, err := s.stream(t, cc)
	if statusOf(err) != status.FailedPrecondition || !strings.Contains(err.Error(), "not empty") {
		t.Fatalf("a non-empty folder: %v", err)
	}
	if len(host.streamed) != 0 {
		t.Fatalf("git ran: %v", host.streamed)
	}
}

func TestCloneArgvAndProgress(t *testing.T) {
	host := newFakeHost()
	host.stream = func(_ []string, line func(string)) error {
		line("Cloning into 'game'...\rReceiving objects: 50%\rReceiving objects: 100% (3/3)\nDone.\n")
		return nil
	}
	steps := 0
	s := serve(t, host, func(p *provider) {
		base := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
		p.now = func() time.Time {
			steps++
			return base.Add(time.Duration(steps) * time.Second)
		}
	})
	cc := s.open("Forges.clone", s.struct_("Clone", map[string]any{"url": "https://github.com/ada/game.git", "path": "/home/agent/new/game"}))
	lines, paths, err := s.stream(t, cc)
	if err != nil {
		t.Fatal(err)
	}
	argv := host.streamed[0]
	if got := strings.Join(argv, " "); !strings.HasSuffix(got, "-- https://github.com/ada/game.git /home/agent/new/game") {
		t.Fatalf("git clone's arguments: %v", argv)
	}
	if want := []string{"Cloning into 'game'...", "Receiving objects: 50%", "Receiving objects: 100% (3/3)", "Done."}; fmt.Sprint(lines) != fmt.Sprint(want) {
		t.Fatalf("progress lines: %v", lines)
	}
	if fmt.Sprint(paths) != "[/home/agent/new/game]" {
		t.Fatalf("the cloned path: %v", paths)
	}
	if !strings.Contains(fmt.Sprint(host.runs), "mkdir -p /home/agent/new") {
		t.Fatalf("the parent was not made: %v", host.runs)
	}
	if env := host.envs[len(host.envs)-1]; env["GIT_TERMINAL_PROMPT"] != "0" || env["NO_COLOR"] != "1" {
		t.Fatalf("git's environment: %v", env)
	}
}

func TestCloneRateLimitsProgress(t *testing.T) {
	host := newFakeHost()
	host.stream = func(_ []string, line func(string)) error {
		for i := 0; i < 10; i++ {
			line(fmt.Sprintf("line %d", i))
		}
		return nil
	}
	steps := 0
	s := serve(t, host, func(p *provider) {
		base := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
		p.now = func() time.Time {
			steps++
			return base.Add(time.Duration(steps) * 10 * time.Millisecond)
		}
	})
	cc := s.open("Forges.clone", s.struct_("Clone", map[string]any{"url": "https://github.com/ada/game.git", "path": "/home/agent/game"}))
	lines, paths, err := s.stream(t, cc)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 {
		t.Fatalf("progress lines: %v", lines)
	}
	if len(paths) != 1 {
		t.Fatalf("paths: %v", paths)
	}
}

func TestCloneBranch(t *testing.T) {
	host := newFakeHost()
	s := serve(t, host, nil)
	cc := s.open("Forges.clone", s.struct_("Clone", map[string]any{"url": "https://github.com/ada/game.git", "path": "/home/agent/game", "branch": "feature/x"}))
	if _, _, err := s.stream(t, cc); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, argv := range host.runs {
		if strings.Join(argv, " ") == "git check-ref-format --branch feature/x" {
			found = true
		}
	}
	if !found {
		t.Fatalf("the branch was not checked: %v", host.runs)
	}
	if got := strings.Join(host.streamed[0], " "); got != "git clone --progress --branch feature/x -- https://github.com/ada/game.git /home/agent/game" {
		t.Fatalf("git clone's arguments: %v", host.streamed[0])
	}
}

func TestCloneRefusesOptionLikeBranch(t *testing.T) {
	host := newFakeHost()
	s := serve(t, host, nil)
	cc := s.open("Forges.clone", s.struct_("Clone", map[string]any{"url": "https://github.com/ada/game.git", "path": "/home/agent/game", "branch": "-x"}))
	_, _, err := s.stream(t, cc)
	if statusOf(err) != status.InvalidArgument {
		t.Fatalf("a branch that is an option: %v", err)
	}
	if len(host.runs) != 0 {
		t.Fatalf("it ran %v", host.runs)
	}
}

func TestCloneRemovesAFolderItMade(t *testing.T) {
	host := newFakeHost()
	host.stream = func(_ []string, line func(string)) error {
		line("Receiving objects: 10%")
		return fmt.Errorf("git clone: repository not found")
	}
	s := serve(t, host, nil)
	cc := s.open("Forges.clone", s.struct_("Clone", map[string]any{"url": "https://github.com/ada/missing.git", "path": "/home/agent/missing"}))
	_, _, err := s.stream(t, cc)
	if err == nil {
		t.Fatal("a failed clone answered no error")
	}
	if fmt.Sprint(host.removed) != "[/home/agent/missing]" {
		t.Fatalf("the folder was not removed: %v", host.removed)
	}
}

func TestCloneKeepsAnEmptyFolderItFound(t *testing.T) {
	host := newFakeHost()
	host.dirs["/home/agent/game"] = []string{}
	host.stream = func(_ []string, _ func(string)) error {
		return fmt.Errorf("git clone: repository not found")
	}
	s := serve(t, host, nil)
	cc := s.open("Forges.clone", s.struct_("Clone", map[string]any{"url": "https://github.com/ada/missing.git", "path": "/home/agent/game"}))
	if _, _, err := s.stream(t, cc); err == nil {
		t.Fatal("a failed clone answered no error")
	}
	if len(host.removed) != 0 {
		t.Fatalf("the folder it found was removed: %v", host.removed)
	}
}

func TestCloneOutsideFileRoots(t *testing.T) {
	host := newFakeHost()
	s := serve(t, host, nil)
	cc := s.open("Forges.clone", s.struct_("Clone", map[string]any{"url": "https://github.com/ada/game.git", "path": "/etc/game"}))
	_, _, err := s.stream(t, cc)
	if statusOf(err) != status.NotFound {
		t.Fatalf("a folder outside the roots: %v", err)
	}
	if len(host.streamed) != 0 {
		t.Fatalf("git ran: %v", host.streamed)
	}
}

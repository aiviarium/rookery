package deprule

import (
	"bytes"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The dependency direction is Crow on Rookery and Parrot on Rookery, never the
// other way (the standing rules of the monorepo). So nothing Rookery ships,
// that is its code, config, plugin lists, settings, interfaces, tests and
// comments, names Crow or Parrot. A client is "a client".
//
// The check reads every file git tracks, except the ones in skipped below, and
// fails on a line that names either project, in words (Crow, crow-web,
// crow_x, Parrot's) or in camel case (CrowShell). Words that merely contain
// the letters, such as crowd, don't match, nor does a JSON escape such as \u003crow.
var names = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(?:crow|parrots?)(?:[^a-z]|$)`),
	regexp.MustCompile(`Crow[A-Z]|Parrot[A-Z]`),
}

// skipped are the paths the check does not read, each with its reason.
var skipped = []struct {
	match  func(rel string) bool
	reason string
}{
	{func(r string) bool { return strings.HasPrefix(r, "docs/") },
		"the documentation site: its prose still names Crow, and rewording it is a separate, deferred cleanup"},
	{func(r string) bool { return strings.HasPrefix(r, "plans/") },
		"the design notes are prose in the same deferred cleanup as docs/"},
	{func(r string) bool { return path.Ext(r) == ".md" || path.Ext(r) == ".mdx" },
		"Markdown is documentation prose (READMEs, AGENTS.md, guides, the generated interface docs): the same deferred cleanup as docs/"},
	{func(r string) bool { return strings.HasSuffix(r, ".sum") || r == "bun.lock" },
		"lock files hold hashes and other projects' module paths, not Rookery's own words"},
}

// allowed are the files that may name Crow or Parrot although the check reads
// them, each with its reason. A new entry needs a reason that holds up: the
// answer to "it is a comment about Crow" is to reword the comment.
var allowed = map[string]string{
	"rookery/internal/deprule/names_test.go": "this check, which has to say the names to find them",
}

func TestNoClientNames(t *testing.T) {
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	c := exec.Command("git", "ls-files", "-z")
	c.Dir = root
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	if err := c.Run(); err != nil {
		t.Fatalf("git ls-files: %v\n%s", err, errb.String())
	}
	read := 0
files:
	for _, rel := range strings.Split(strings.TrimRight(out.String(), "\x00"), "\x00") {
		if rel == "" {
			continue
		}
		for _, s := range skipped {
			if s.match(rel) {
				continue files
			}
		}
		if _, ok := allowed[rel]; ok {
			continue
		}
		p := filepath.Join(root, rel)
		if fi, err := os.Lstat(p); err != nil || !fi.Mode().IsRegular() {
			continue // a submodule, a link, or a file removed in the working tree
		}
		data, err := os.ReadFile(p)
		if err != nil {
			t.Errorf("%s: %v", rel, err)
			continue
		}
		if bytes.IndexByte(data, 0) >= 0 {
			continue // binary
		}
		read++
		for n, line := range strings.Split(string(data), "\n") {
			for _, re := range names {
				if re.MatchString(line) {
					t.Errorf("%s:%d names Crow or Parrot, which Rookery never does (reword it, say \"a client\"): %s", rel, n+1, strings.TrimSpace(clip(line)))
					break
				}
			}
		}
	}
	if read < 100 {
		t.Fatalf("read only %d files: is the check run from a git checkout?", read)
	}
}

func clip(s string) string {
	if len(s) > 160 {
		return s[:160] + "…"
	}
	return s
}

package deprule

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Magpie depends only on Sparrow, and Rookery, which shares its repository,
// stays out of it entirely. So no file Magpie tracks, that is its code,
// config, interfaces, generated files, tests, comments and Markdown, names
// Rookery, in its path or its text. Another project is "a client", "a host"
// or "a version-control facet". The repository's own address, aiviarium/rookery,
// is no name: it is where Magpie's module and releases live.
//
// The check fails on a path or a line that names Rookery, in words (Rookery,
// rookeryd) or in camel case (RookeryAPI). Words that merely contain the
// letters, such as rook, don't match.
var names = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(?:^|[^a-z0-9])rookeryd?(?:[^a-z]|$)`),
	regexp.MustCompile(`Rookery[A-Z]`),
}

// repository is this repository's address, which is not a name to refuse.
const repository = "aiviarium/rookery"

// allowed are the files that may name them, each with its reason. A new entry
// needs a reason that holds up: the answer to "it is a comment about another
// project" is to reword the comment.
var allowed = map[string]string{
	"internal/deprule/names_test.go": "this check, which has to say the names to find them",
	"internal/deprule/deps_test.go":  "the module check, which has to say the modules to refuse them",
}

func TestNoOtherNames(t *testing.T) {
	root, err := filepath.Abs("../..")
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
	for _, rel := range strings.Split(strings.TrimRight(out.String(), "\x00"), "\x00") {
		if _, ok := allowed[rel]; ok || rel == "" {
			continue
		}
		if named(rel) {
			t.Errorf("%s: its path names another project", rel)
		}
		p := filepath.Join(root, rel)
		if fi, err := os.Lstat(p); err != nil || !fi.Mode().IsRegular() {
			continue // a link, or a file removed in the working tree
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
			if named(line) {
				t.Errorf("%s:%d names another project, which Magpie never does (reword it): %s", rel, n+1, strings.TrimSpace(clip(line)))
			}
		}
	}
	if read < 100 {
		t.Fatalf("read only %d files: is the check run from a git checkout?", read)
	}
}

func named(s string) bool {
	s = strings.ReplaceAll(s, repository, "")
	for _, re := range names {
		if re.MatchString(s) {
			return true
		}
	}
	return false
}

func TestNamed(t *testing.T) {
	for s, want := range map[string]bool{
		"Rookery keeps it": true, "rookeryd": true, "RookeryAPI": true, "ROOKERY_TEST": true,
		"Rook": false, "the project ROOK": false, `<row`: false, "magpie.data": false,
		"github.com/aiviarium/rookery/magpie/api": false, "releases of aiviarium/rookery": false,
	} {
		if got := named(s); got != want {
			t.Errorf("named(%q) = %v, want %v", s, got, want)
		}
	}
}

func clip(s string) string {
	if len(s) > 160 {
		return s[:160] + "…"
	}
	return s
}

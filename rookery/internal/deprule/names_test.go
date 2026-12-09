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

// Rookery and Magpie stand beside each other on Sparrow in this repository,
// neither depending on the other. So nothing Rookery ships, that is its code,
// config, plugin lists, settings, interfaces, tests and comments, names
// Magpie. A client is "a client".
//
// The check reads the files git tracks in the folders Rookery ships (shipped
// below), except the ones in skipped, and fails on a line that names Magpie,
// in words (Magpie, magpie.data) or in camel case (MagpieAPI). Words that
// merely contain the letters, such as magpieces, don't match.
var names = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(?:^|[^a-z0-9])magpies?(?:[^a-z]|$)`),
	regexp.MustCompile(`Magpie[A-Z]`),
}

// shipped are the paths of Rookery's own files: the program and its parts,
// the interfaces, the installers, and Rookery's spec and guide. Magpie's
// folders, and the files that serve both, are not Rookery's to keep clear.
var shipped = []string{"rookery/", "interfaces/", "api/", "recipes/", "docker/", "spec/rookery/", "docs/rookery/", "install.sh", "install.ps1"}

// skipped are the paths the check does not read, each with its reason.
var skipped = []struct {
	match  func(rel string) bool
	reason string
}{
	{func(r string) bool { return path.Ext(r) == ".md" || path.Ext(r) == ".mdx" },
		"Markdown is documentation prose (READMEs, AGENTS.md, guides, the generated interface docs, the command reference): a separate, deferred cleanup"},
	{func(r string) bool { return strings.HasSuffix(r, ".sum") },
		"lock files hold hashes and other projects' module paths, not Rookery's own words"},
}

// allowed are the files that may name them although the check reads
// them, each with its reason. A new entry needs a reason that holds up: the
// answer to "it is a comment about Magpie" is to reword the comment.
var allowed = map[string]string{
	"rookery/internal/deprule/names_test.go":   "this check, which has to say the name to find it",
	"rookery/internal/deprule/deprule_test.go": "the module check, which has to say the module to refuse it",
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
		if rel == "" || !isShipped(rel) {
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
					t.Errorf("%s:%d names Magpie, which Rookery never does (reword it, say \"a client\"): %s", rel, n+1, strings.TrimSpace(clip(line)))
					break
				}
			}
		}
	}
	if read < 100 {
		t.Fatalf("read only %d files: is the check run from a git checkout?", read)
	}
}

func isShipped(rel string) bool {
	for _, p := range shipped {
		if strings.HasPrefix(rel, p) {
			return true
		}
	}
	return false
}

func clip(s string) string {
	if len(s) > 160 {
		return s[:160] + "…"
	}
	return s
}

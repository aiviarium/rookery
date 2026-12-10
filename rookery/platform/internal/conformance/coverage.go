// Package conformance checks that every backend rule of the storage
// contract has a check named by its path (storage.conformance.check_per_rule).
package conformance

import (
	"bufio"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var (
	heading = regexp.MustCompile(`^#\s+.*\{#([^}]+)\}`)
	rule    = regexp.MustCompile(`<rule id="([^"]+)"([^>]*)>`)
)

// Rules answers every rule under spec/storage whose subject is the backend,
// by its path, such as storage.jobs.claim_once.
func Rules(spec string) ([]string, error) {
	root := filepath.Join(spec, "storage")
	var out []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || (!strings.HasSuffix(path, ".heron") && !strings.HasSuffix(path, ".heron.md")) {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		dir := filepath.Dir(rel)
		parts := []string{"storage"}
		if dir != "." {
			parts = append(parts, strings.Split(filepath.ToSlash(dir), "/")...)
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		var section string
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			line := sc.Text()
			if m := heading.FindStringSubmatch(line); m != nil && section == "" {
				section = m[1]
			}
			m := rule.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			refs := m[2]
			if !strings.Contains(refs, "system.backend") && !strings.Contains(refs, "any_backend") {
				continue
			}
			full := strings.Join(append(parts, section, m[1]), ".")
			out = append(out, full)
		}
		return sc.Err()
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(out)
	return out, nil
}

// Named answers whether a check names a rule in the Go files under root.
func Named(root string, rules []string) (map[string]bool, error) {
	want := map[string]bool{}
	for _, r := range rules {
		want[r] = false
	}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", ".heron", "vendor", "node_modules":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		s := string(b)
		for r := range want {
			if !want[r] && strings.Contains(s, `"`+r+`"`) {
				want[r] = true
			}
		}
		return nil
	})
	return want, err
}

// Missing answers the backend rules with no check named by their path.
func Missing(spec, root string) ([]string, int, error) {
	rules, err := Rules(spec)
	if err != nil {
		return nil, 0, err
	}
	named, err := Named(root, rules)
	if err != nil {
		return nil, 0, err
	}
	var missing []string
	for _, r := range rules {
		if !named[r] {
			missing = append(missing, r)
		}
	}
	return missing, len(rules), nil
}

// Report prints the coverage; it answers an error when a rule is missing.
func Report(spec, root string) error {
	missing, total, err := Missing(spec, root)
	if err != nil {
		return err
	}
	if len(missing) == 0 {
		fmt.Printf("conformance: %d backend rules, each named by a check\n", total)
		return nil
	}
	fmt.Printf("conformance: %d of %d backend rules have no named check:\n", len(missing), total)
	for _, r := range missing {
		fmt.Println("  " + r)
	}
	return fmt.Errorf("%d backend rules have no named check", len(missing))
}

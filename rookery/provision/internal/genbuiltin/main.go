// Command genbuiltin copies the plugins that come with Rookery into
// rookery/provision/builtin, which the binary embeds as the built-in
// plugin source: each plugins/rookery/<id>/rookery folder, with its id and
// version from package.kdl and its features' arguments from
// provision/builtin.json put into plugin.json. Run it from the repository's
// root (make builtin-plugins); -check fails when the copy is out of date.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const (
	src     = "plugins/rookery"
	dst     = "rookery/provision/builtin"
	overlay = "rookery/provision/builtin.json"
)

// skipped are what the old provisioners and packaging use, which an
// apply does not.
var skipped = map[string]bool{"bin": true, "Dockerfile": true}

func main() {
	check := flag.Bool("check", false, "fail when "+dst+" is out of date")
	flag.Parse()
	want, err := build()
	if err != nil {
		fmt.Fprintln(os.Stderr, "genbuiltin:", err)
		os.Exit(1)
	}
	have := map[string][]byte{}
	_ = filepath.WalkDir(dst, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			b, _ := os.ReadFile(p)
			have[p] = b
		}
		return nil
	})
	var stale []string
	for p, b := range want {
		if !bytes.Equal(have[p], b) {
			stale = append(stale, p)
		}
	}
	for p := range have {
		if _, ok := want[p]; !ok {
			stale = append(stale, p)
		}
	}
	sort.Strings(stale)
	if *check {
		if len(stale) > 0 {
			fmt.Fprintf(os.Stderr, "%s is out of date; run make builtin-plugins:\n  %s\n", dst, strings.Join(stale, "\n  "))
			os.Exit(1)
		}
		return
	}
	if err := os.RemoveAll(dst); err != nil {
		fmt.Fprintln(os.Stderr, "genbuiltin:", err)
		os.Exit(1)
	}
	for p, b := range want {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			fmt.Fprintln(os.Stderr, "genbuiltin:", err)
			os.Exit(1)
		}
		mode := os.FileMode(0o644)
		if err := os.WriteFile(p, b, mode); err != nil {
			fmt.Fprintln(os.Stderr, "genbuiltin:", err)
			os.Exit(1)
		}
	}
}

var kdl = regexp.MustCompile(`(?m)^\s*(id|version)\s+"?([^"\s]+)"?\s*$`)

func build() (map[string][]byte, error) {
	b, err := os.ReadFile(overlay)
	if err != nil {
		return nil, err
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(b, &top); err != nil {
		return nil, fmt.Errorf("%s: %w", overlay, err)
	}
	extra := map[string]map[string]map[string]json.RawMessage{}
	for k, raw := range top {
		if k == "_" {
			continue
		}
		var v map[string]map[string]json.RawMessage
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, fmt.Errorf("%s: %s: %w", overlay, k, err)
		}
		extra[k] = v
	}
	out := map[string][]byte{}
	ids, err := os.ReadDir(src)
	if err != nil {
		return nil, err
	}
	for _, e := range ids {
		dir := filepath.Join(src, e.Name())
		pkg, err := os.ReadFile(filepath.Join(dir, "package.kdl"))
		if err != nil {
			continue
		}
		meta := map[string]string{}
		for _, m := range kdl.FindAllStringSubmatch(string(pkg), -1) {
			if meta[m[1]] == "" {
				meta[m[1]] = m[2]
			}
		}
		id := meta["id"]
		if id == "" || meta["version"] == "" {
			return nil, fmt.Errorf("%s/package.kdl names no id or version", dir)
		}
		root := filepath.Join(dir, "rookery")
		err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, p)
			if skipped[strings.Split(rel, string(filepath.Separator))[0]] {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				return nil
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			if rel == "plugin.json" {
				if b, err = manifest(b, id, meta["version"], extra[id]); err != nil {
					return fmt.Errorf("%s: %w", p, err)
				}
			}
			out[filepath.Join(dst, id, rel)] = b
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// manifest puts the id, the version and the features' arguments into
// plugin.json.
func manifest(b []byte, id, version string, extra map[string]map[string]json.RawMessage) ([]byte, error) {
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	m["id"], m["version"] = id, version
	if c, ok := m["contributes"].(map[string]any); ok {
		fs, _ := c["hostFeatures"].([]any)
		for _, f := range fs {
			fm, _ := f.(map[string]any)
			fid, _ := fm["id"].(string)
			for k, raw := range extra[fid] {
				var v any
				if err := json.Unmarshal(raw, &v); err != nil {
					return nil, err
				}
				fm[k] = v
			}
		}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(m); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

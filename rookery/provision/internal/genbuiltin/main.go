// Command genbuiltin copies the plugins that come with Rookery into
// rookery/provision/builtin, which the binary embeds as the built-in
// plugin source: each plugins/rookery/<id>/rookery folder and each folder
// of rookery/provision/plugins, as they are. Run it from the repository's root (make
// builtin-plugins); -check fails when the copy is out of date.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	src = "plugins/rookery"
	own = "rookery/provision/plugins"
	dst = "rookery/provision/builtin"
)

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

func build() (map[string][]byte, error) {
	out := map[string][]byte{}
	type folder struct{ dir, sub string }
	var dirs []folder
	for _, s := range []folder{{src, "rookery"}, {own, ""}} {
		ids, err := os.ReadDir(s.dir)
		if err != nil {
			return nil, err
		}
		for _, e := range ids {
			if e.IsDir() {
				dirs = append(dirs, folder{filepath.Join(s.dir, e.Name()), s.sub})
			}
		}
	}
	for _, f := range dirs {
		root := filepath.Join(f.dir, f.sub)
		b, err := os.ReadFile(filepath.Join(root, "plugin.json"))
		if err != nil {
			return nil, err
		}
		var m struct{ ID, Version string }
		if err := json.Unmarshal(b, &m); err != nil {
			return nil, fmt.Errorf("%s/plugin.json: %w", root, err)
		}
		if m.ID == "" || m.Version == "" {
			return nil, fmt.Errorf("%s/plugin.json names no id or version", root)
		}
		if m.ID != filepath.Base(f.dir) {
			return nil, fmt.Errorf("%s/plugin.json: the id %q is not the folder's name", root, m.ID)
		}
		if _, dup := out[filepath.Join(dst, m.ID, "plugin.json")]; dup {
			return nil, fmt.Errorf("two built-in plugins are named %s", m.ID)
		}
		err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, _ := filepath.Rel(root, p)
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			out[filepath.Join(dst, m.ID, rel)] = b
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

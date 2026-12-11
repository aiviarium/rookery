package bundle

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	esbuild "github.com/evanw/esbuild/pkg/api"
)

// Asset is a file to build.
type Asset struct {
	// Name is the generated file's name.
	Name string
	// Entry is the source that is bundled, relative to the root.
	Entry string
	// Page is the HTML document the script goes into, relative to the root: its `<!--script-->` takes the bundle,
	// and `<!--styles-->` the Styles. Empty makes an ES module for Node, which is the file itself.
	Page string
	// Styles are CSS files of the packages used, by package name and path.
	Styles []Style
	// Use names the packages whose licences the bundle carries.
	Use []string
}

// Style is a CSS file of a package.
type Style struct{ Package, File string }

// Config is what a build needs.
type Config struct {
	// Root is the folder the assets' sources are in.
	Root string
	// Helper is the Sparrow client helper the sources import as `sparrow-code`.
	Helper string
	// Trees are the packages, by name.
	Trees  map[string]*Tree
	Assets []Asset
}

// Build makes every asset of the config, by name.
func Build(ctx context.Context, c Config) (map[string][]byte, error) {
	if _, err := os.Stat(c.Helper); err != nil {
		return nil, fmt.Errorf("the Sparrow client helper %s is not there: the generator needs a Sparrow checkout (SPARROW_DIR) whose packages/client/src/code.ts has socketOf", c.Helper)
	}
	out := map[string][]byte{}
	for _, a := range c.Assets {
		b, err := build(c, a)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", a.Name, err)
		}
		out[a.Name] = b
	}
	return out, nil
}

func build(c Config, a Asset) ([]byte, error) {
	module := a.Page == ""
	platform := esbuild.PlatformBrowser
	if module {
		platform = esbuild.PlatformNode
	}
	banner, err := notice(c, a)
	if err != nil {
		return nil, err
	}
	res := esbuild.Build(esbuild.BuildOptions{
		AbsWorkingDir: c.Root,
		EntryPoints:   []string{a.Entry},
		Bundle:        true,
		Write:         false,
		Format:        esbuild.FormatESModule,
		Target:        esbuild.ES2022,
		Platform:      platform,
		LegalComments: esbuild.LegalCommentsInline,
		Banner:        map[string]string{"js": banner},
		Outfile:       a.Name + ".js",
		Plugins:       []esbuild.Plugin{resolver(c)},
		LogLevel:      esbuild.LogLevelSilent,
		// The sources import the file they are written in; a tsconfig of a folder above must not change how.
		TsconfigRaw: `{"compilerOptions":{"target":"es2022","useDefineForClassFields":true}}`,
	})
	if len(res.Errors) > 0 {
		return nil, errors.New(messages(res.Errors))
	}
	if len(res.OutputFiles) != 1 {
		return nil, fmt.Errorf("esbuild wrote %d files, not one", len(res.OutputFiles))
	}
	js := res.OutputFiles[0].Contents
	if module {
		return js, nil
	}
	return page(c, a, js)
}

func messages(ms []esbuild.Message) string {
	var parts []string
	for _, m := range ms {
		s := m.Text
		if m.Location != nil {
			s = fmt.Sprintf("%s:%d: %s", m.Location.File, m.Location.Line, m.Text)
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, "\n")
}

// resolver finds what the sources import: `sparrow-code` is the Sparrow helper, a bare name is one of the pinned
// packages, and what a package imports is in the package. Node's own modules and `vscode` stay imports.
func resolver(c Config) esbuild.Plugin {
	return esbuild.Plugin{Name: "pins", Setup: func(b esbuild.PluginBuild) {
		b.OnResolve(esbuild.OnResolveOptions{Filter: `^sparrow-code$`}, func(esbuild.OnResolveArgs) (esbuild.OnResolveResult, error) {
			return esbuild.OnResolveResult{Path: "client/code.ts", Namespace: "sparrow"}, nil
		})
		// The helper is read in a namespace of its own so that the bundle does not name the folder it was read from.
		b.OnLoad(esbuild.OnLoadOptions{Filter: `.*`, Namespace: "sparrow"}, func(esbuild.OnLoadArgs) (esbuild.OnLoadResult, error) {
			b, err := os.ReadFile(c.Helper)
			s := string(b)
			return esbuild.OnLoadResult{Contents: &s, Loader: esbuild.LoaderTS}, err
		})
		b.OnResolve(esbuild.OnResolveOptions{Filter: `^[^./]`}, func(args esbuild.OnResolveArgs) (esbuild.OnResolveResult, error) {
			if strings.HasPrefix(args.Path, "node:") {
				return esbuild.OnResolveResult{}, nil
			}
			if args.Namespace == "npm" {
				return esbuild.OnResolveResult{}, fmt.Errorf("%s imports %q, which is not one of the files it is bundled with", args.Importer, args.Path)
			}
			name, sub := splitSpecifier(args.Path)
			t := c.Trees[name]
			if t == nil {
				return esbuild.OnResolveResult{}, fmt.Errorf("%s imports %q, which is not a pinned package", args.Importer, args.Path)
			}
			file, err := entryOf(t, sub)
			if err != nil {
				return esbuild.OnResolveResult{}, err
			}
			return esbuild.OnResolveResult{Path: name + "/" + file, Namespace: "npm"}, nil
		})
		b.OnResolve(esbuild.OnResolveOptions{Filter: `^\.`, Namespace: "npm"}, func(args esbuild.OnResolveArgs) (esbuild.OnResolveResult, error) {
			name, dir := splitPath(args.Importer)
			t := c.Trees[name]
			target := path.Join(path.Dir(dir), args.Path)
			for _, cand := range []string{target, target + ".js", target + ".mjs", path.Join(target, "index.js")} {
				if _, ok := t.Files[cand]; ok {
					return esbuild.OnResolveResult{Path: name + "/" + cand, Namespace: "npm"}, nil
				}
			}
			return esbuild.OnResolveResult{}, fmt.Errorf("%s imports %q, which %s does not hold", args.Importer, args.Path, name)
		})
		b.OnLoad(esbuild.OnLoadOptions{Filter: `.*`, Namespace: "npm"}, func(args esbuild.OnLoadArgs) (esbuild.OnLoadResult, error) {
			name, file := splitPath(args.Path)
			s := keepHeader(string(c.Trees[name].Files[file]))
			return esbuild.OnLoadResult{Contents: &s, Loader: esbuild.LoaderJS}, nil
		})
	}}
}

var headerTerms = regexp.MustCompile(`(?i)copyright|licen[sc]e|ported from`)

// keepHeader marks a file's first comment, where it names a copyright or a licence, as one to keep: the bundle is
// built from the package's own sources, and the notices in them go with them.
func keepHeader(src string) string {
	body := strings.TrimLeft(src, " \t\r\n")
	if !strings.HasPrefix(body, "/*") || strings.HasPrefix(body, "/*!") || strings.HasPrefix(body, "/**") {
		return src
	}
	end := strings.Index(body, "*/")
	if end < 0 || !headerTerms.MatchString(body[:end]) {
		return src
	}
	return src[:len(src)-len(body)] + "/*!" + body[2:]
}

// splitSpecifier cuts `@scope/name/sub/path` into the package and the path in it.
func splitSpecifier(spec string) (name, sub string) {
	parts := strings.SplitN(spec, "/", 3)
	if strings.HasPrefix(spec, "@") && len(parts) >= 2 {
		name = parts[0] + "/" + parts[1]
		if len(parts) == 3 {
			sub = parts[2]
		}
		return name, sub
	}
	name = parts[0]
	if len(parts) > 1 {
		sub = strings.Join(parts[1:], "/")
	}
	return name, sub
}

// splitPath cuts the path of a file of a package, as the resolver names it: the package and the file in it.
func splitPath(p string) (name, file string) {
	i := 0
	if strings.HasPrefix(p, "@") {
		i = strings.Index(p, "/") + 1
	}
	j := strings.Index(p[i:], "/")
	return p[:i+j], p[i+j+1:]
}

// entryOf is the file an import of a package, or of a path in it, leads to.
func entryOf(t *Tree, sub string) (string, error) {
	var pkg struct {
		Main    string `json:"main"`
		Module  string `json:"module"`
		Exports any    `json:"exports"`
	}
	if err := json.Unmarshal(t.Files["package.json"], &pkg); err != nil {
		return "", fmt.Errorf("%s: package.json: %w", t.Name, err)
	}
	var file string
	switch {
	case sub != "":
		file = sub
	case pkg.Exports != nil:
		switch e := pkg.Exports.(type) {
		case string:
			file = e
		case map[string]any:
			if s, ok := e["."].(string); ok {
				file = s
			}
		}
	case pkg.Module != "":
		file = pkg.Module
	default:
		file = pkg.Main
	}
	file = path.Clean(strings.TrimPrefix(file, "./"))
	if _, ok := t.Files[file]; !ok || file == "." {
		return "", fmt.Errorf("%s has no importable file %q", t.Name, file)
	}
	return file, nil
}

// notice is the comment every bundle starts with: what it is made of, where that comes from, and the licences
// it comes under, so that unmodified sources travel with their terms.
func notice(c Config, a Asset) (string, error) {
	var b strings.Builder
	b.WriteString("/*! Generated by `go run ./hostassets/cmd/gen` from rookery/hostassets/src. Do not edit.\n")
	for _, name := range a.Use {
		t := c.Trees[name]
		if t == nil {
			return "", fmt.Errorf("%s is not a pinned package", name)
		}
		fmt.Fprintf(&b, " *\n * %s %s (%s), bundled as published and unmodified.\n * Source: %s\n * Package: %s\n", t.Name, t.Version, t.License, t.Source, t.Tarball())
		for _, l := range t.Licenses {
			text, ok := t.Files[l]
			if !ok {
				return "", fmt.Errorf("%s has no %s", t.Name, l)
			}
			fmt.Fprintf(&b, " *\n * ---- %s/%s ----\n", t.Name, l)
			for _, line := range strings.Split(strings.TrimSpace(strings.ReplaceAll(string(text), "\r\n", "\n")), "\n") {
				b.WriteString(" * " + strings.ReplaceAll(line, "*/", "*\\/") + "\n")
			}
		}
	}
	b.WriteString(" */")
	return strings.ReplaceAll(b.String(), " * \n", " *\n"), nil
}

// page puts a script and styles into a document.
func page(c Config, a Asset, js []byte) ([]byte, error) {
	tmpl, err := os.ReadFile(filepath.Join(c.Root, a.Page))
	if err != nil {
		return nil, err
	}
	var css bytes.Buffer
	for _, s := range a.Styles {
		t := c.Trees[s.Package]
		if t == nil || t.Files[s.File] == nil {
			return nil, fmt.Errorf("%s has no %s", s.Package, s.File)
		}
		css.Write(bytes.ReplaceAll(t.Files[s.File], []byte("</style"), []byte(`<\/style`)))
		css.WriteByte('\n')
	}
	script := bytes.ReplaceAll(js, []byte("</script"), []byte(`<\/script`))
	script = bytes.ReplaceAll(script, []byte("<!--"), []byte(`<\!--`))
	out := string(tmpl)
	if strings.Count(out, "<!--script-->") != 1 {
		return nil, fmt.Errorf("%s must hold <!--script--> once", a.Page)
	}
	out = strings.Replace(out, "<!--script-->", "<script type=\"module\">\n"+string(script)+"</script>", 1)
	if n := strings.Count(out, "<!--styles-->"); n > 1 || (n == 0) != (len(a.Styles) == 0) {
		return nil, fmt.Errorf("%s must hold <!--styles--> once, if it has styles", a.Page)
	}
	out = strings.Replace(out, "<!--styles-->", strings.TrimRight(css.String(), "\n"), 1)
	return []byte(out), nil
}

// Check lists the generated files that differ from what a build makes.
func Check(dir string, built map[string][]byte) ([]string, error) {
	var drift []string
	for _, name := range sortedKeys(built) {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		if err != nil || !bytes.Equal(got, built[name]) {
			drift = append(drift, name)
		}
	}
	return drift, nil
}

// Write writes the files of a build, and removes none.
func Write(dir string, built map[string][]byte) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, name := range sortedKeys(built) {
		if err := os.WriteFile(filepath.Join(dir, name), built[name], 0o644); err != nil {
			return err
		}
	}
	return nil
}

func sortedKeys(m map[string][]byte) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

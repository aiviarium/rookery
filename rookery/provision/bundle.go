package provision

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/rk"
)

// Bundle is what one apply streams to a host: a gzipped tar of the
// playbook and role, the folders of the plugins whose features the
// profile lists, and vars.json. The same profile and plugins always give
// the same bytes, so its SHA-256 says whether a host has what Rookery
// would apply now. Features travel beside it, in Apply.apply's request,
// each with its definition and config.
type Bundle struct {
	Data   []byte
	SHA256 [32]byte
	// Vars are vars.json's.
	Vars map[string]any
	// Features are the features the profile lists, in its order.
	Features []AppliedFeature
}

// Bundle limits.
const (
	// MaxBundle is the largest bundle a host takes.
	MaxBundle = 64 << 20
	// VarsFile and PlaybookFile are where the bundle keeps them.
	VarsFile     = "vars.json"
	PlaybookFile = "apply.yml"
	// SourcesVar is the variable of vars.json that holds, by plugin id,
	// the Source each plugin of the bundle was installed from. The role
	// turns it into rookery_plugin_source_kind, _location, _commit,
	// _version, _release and _sha256 for each feature's tasks.
	SourcesVar = "rookery_plugin_sources"
)

// epoch is every entry's time, so a bundle depends on its contents only.
var epoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// Vars are the variables of an apply's bundle: the host type, the
// revision and the role's settings with every default filled in. The
// features' variables come from rookeryd (RoleFeatures).
func Vars(p Profile, revision uint64) map[string]any {
	settings := map[string]any{}
	for _, fd := range roleSettings().Fields {
		v, ok := p.Settings[fd.Name]
		if !ok || v == nil {
			v, _ = plugindef.Annotation(fd.Annotations, "rookery.ui.default")
		}
		settings[fd.Name] = v
	}
	vars := map[string]any{
		"rookery_type":     p.Type,
		"rookery_revision": revision,
		"rookery_settings": settings,
	}
	for k, v := range settings {
		vars[Var(k)] = v
	}
	// A feature's declared secrets reach its tasks as variables, as its
	// config does; Unseal put their values on the features for this apply.
	for _, u := range p.Features {
		plugin, _, _ := strings.Cut(u.Feature, "/")
		prefix := "rookery_" + strings.ReplaceAll(plugin, "-", "_") + "_"
		for name, v := range u.SecretValues {
			vars[prefix+name] = v
		}
	}
	return vars
}

// Features are the features of a profile as an apply carries them.
func Features(p Profile, plugins map[string]*Plugin) ([]AppliedFeature, error) {
	out := make([]AppliedFeature, 0, len(p.Features))
	for _, u := range p.Features {
		id, name, _ := strings.Cut(u.Feature, "/")
		pl := plugins[id]
		if pl == nil || pl.Definition == nil {
			return nil, fmt.Errorf("the plugin %s is not installed", id)
		}
		f, ok := pl.Definition.Feature(name)
		if !ok {
			return nil, fmt.Errorf("the plugin %s has no feature %s", id, name)
		}
		cfg, err := EncodeConfig(f, u.Config)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", u.Feature, err)
		}
		a := AppliedFeature{Plugin: id, Version: pl.Version, Feature: f, Config: cfg,
			Catalogue: pl.Definition.Catalogue, CatalogueFile: pl.Definition.CatalogueFile}
		if f.Service != nil {
			for _, d := range pl.Definition.Interfaces {
				a.Interfaces = append(a.Interfaces, d.Document)
			}
		}
		if err := a.resolvePackages(); err != nil {
			return nil, fmt.Errorf("%s: %w", u.Feature, err)
		}
		out = append(out, a)
	}
	return out, nil
}

// dropUnknownConfig leaves out the config fields a feature no longer has,
// so a stored profile written before a field was removed still applies.
// EncodeConfig would drop them anyway; this lets Check pass. It also
// carries a stored value written for an older field into the one there is.
func dropUnknownConfig(p Profile, c Catalogue) Profile {
	out := p
	out.Settings = MigrateSettings(p.Settings)
	out.Features = make([]FeatureUse, len(p.Features))
	for i, u := range p.Features {
		f, ok := c.Feature(u.Feature)
		if !ok {
			out.Features[i] = u
			continue
		}
		unknown := UnknownConfig(plugindef.ConfigType(f.Facet), u.Config)
		if len(unknown) == 0 {
			out.Features[i] = u
			continue
		}
		cfg := make(map[string]any, len(u.Config))
		for k, v := range u.Config {
			cfg[k] = v
		}
		for _, k := range unknown {
			delete(cfg, k)
		}
		u.Config = cfg
		out.Features[i] = u
	}
	return out
}

// MigrateSettings carries a stored role setting written for an older
// field into this one: the extra packages were a list before they became
// a selection, and the list is what the profile adds.
func MigrateSettings(settings map[string]any) map[string]any {
	v, ok := settings["packages"]
	if !ok {
		return settings
	}
	var add []any
	switch l := v.(type) {
	case []any:
		add = l
	case []string:
		add = make([]any, len(l))
		for i, s := range l {
			add[i] = s
		}
	default:
		return settings
	}
	out := make(map[string]any, len(settings))
	for k, x := range settings {
		out[k] = x
	}
	out["packages"] = map[string]any{"add": add, "remove": []any{}}
	return out
}

// checkExtraPackages refuses an extra package id the role cannot install,
// naming it: it takes apt, npm and pipx ids, and no recipes, which belong
// to the plugin whose catalogue names their tasks.
func checkExtraPackages(v any) error {
	m, _ := v.(map[string]any)
	for _, id := range append(stringsOf(m["add"]), stringsOf(m["remove"])...) {
		source, name := plugindef.PackageID(id)
		if name == "" || !slices.Contains([]string{"apt", "npm", "pipx"}, source) {
			return fmt.Errorf("the package %s is not <source>:<name> with a source of apt, npm or pipx: %w", id, rk.ErrInvalid)
		}
	}
	return nil
}

func toAny(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

// Build makes the bundle of a profile at a revision. plugins must hold
// every plugin whose feature the profile lists; Check it first.
func Build(p Profile, revision uint64, plugins map[string]*Plugin) (*Bundle, error) {
	c := NewCatalogue(plugins)
	p = dropUnknownConfig(p, c)
	if probs := Check(p, c); len(probs) > 0 {
		return nil, fmt.Errorf("the profile: %s: %s", strings.Join(probs[0].Path, "."), probs[0].Message)
	}
	if err := checkExtraPackages(p.Settings["packages"]); err != nil {
		return nil, fmt.Errorf("the profile's extra packages: %w", err)
	}
	if !p.Applies() {
		return nil, fmt.Errorf("a %s host is not applied", p.Type)
	}
	vars := Vars(p, revision)
	features, err := Features(p, plugins)
	if err != nil {
		return nil, err
	}
	// Removing a feature selection must not uninstall a host extra.
	// An exclusion in the host extras cannot cancel a feature's selection.
	extras, _ := p.Settings["packages"].(map[string]any)
	host := SelectedPackages(nil, stringsOf(extras["add"]), stringsOf(extras["remove"]))
	vars[AllPackageIDsVar] = toAny(SelectedPackages(PackageIDs(features), host, nil))
	files := map[string][]byte{}
	add := func(prefix string, fsys fs.FS) error {
		return fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			b, err := fs.ReadFile(fsys, name)
			if err != nil {
				return err
			}
			files[path.Join(prefix, name)] = b
			return nil
		})
	}
	if err := add(".", Role()); err != nil {
		return nil, err
	}
	used := map[string]bool{}
	sources := map[string]any{}
	for _, u := range p.Features {
		id, _, _ := strings.Cut(u.Feature, "/")
		if used[id] {
			continue
		}
		used[id] = true
		pl := plugins[id]
		if pl == nil {
			return nil, fmt.Errorf("the plugin %s is not installed", id)
		}
		if err := add("plugins/"+id, pl.Files); err != nil {
			return nil, fmt.Errorf("the plugin %s: %w", id, err)
		}
		sources[id] = pl.Source
	}
	// In the vars, so that a newer accepted commit changes the bundle's
	// hash even when the plugin's own folder is the same.
	vars[SourcesVar] = sources
	vb, err := json.MarshalIndent(vars, "", "  ")
	if err != nil {
		return nil, err
	}
	files[VarsFile] = append(vb, '\n')
	data, err := pack(files)
	if err != nil {
		return nil, err
	}
	if len(data) > MaxBundle {
		return nil, fmt.Errorf("the bundle is %d bytes, more than a host takes (%d)", len(data), MaxBundle)
	}
	return &Bundle{Data: data, SHA256: sha256.Sum256(data), Vars: vars, Features: features}, nil
}

func pack(files map[string][]byte) ([]byte, error) {
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	zw.ModTime = epoch
	tw := tar.NewWriter(zw)
	for _, n := range names {
		b := files[n]
		mode := int64(0o644)
		if n == VarsFile {
			// It carries the apply's secret values, for root's ansible only.
			mode = 0o600
		}
		if strings.HasSuffix(n, ".sh") || strings.HasPrefix(path.Base(path.Dir(n)), "bin") {
			mode = 0o755
		}
		if err := tw.WriteHeader(&tar.Header{Name: n, Mode: mode, Size: int64(len(b)), ModTime: epoch, Typeflag: tar.TypeReg, Format: tar.FormatPAX}); err != nil {
			return nil, err
		}
		if _, err := tw.Write(b); err != nil {
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Unpack reads a bundle into files, refusing names that leave it and
// anything but regular files, and checks its SHA-256.
func Unpack(r io.Reader, sum []byte, write func(name string, mode int64, data io.Reader) error) error {
	h := sha256.New()
	tee := io.TeeReader(io.LimitReader(r, MaxBundle+1), h)
	zr, err := gzip.NewReader(tee)
	if err != nil {
		return fmt.Errorf("the bundle is not gzipped: %w", err)
	}
	tr := tar.NewReader(zr)
	for {
		hd, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("the bundle: %w", err)
		}
		name := path.Clean(hd.Name)
		if hd.Typeflag != tar.TypeReg || path.IsAbs(name) || name == ".." || strings.HasPrefix(name, "../") {
			return fmt.Errorf("the bundle holds %q, which is not a file inside it", hd.Name)
		}
		if err := write(name, hd.Mode&0o755, tr); err != nil {
			return err
		}
	}
	_, _ = io.Copy(io.Discard, zr)
	_, _ = io.Copy(io.Discard, tee)
	if len(sum) > 0 && !bytes.Equal(h.Sum(nil), sum) {
		return fmt.Errorf("the bundle's SHA-256 is not the one given: it was damaged on the way")
	}
	return nil
}

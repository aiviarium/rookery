package pluginsfacet

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"
	"golang.org/x/sync/errgroup"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/profiles"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/rk"
)

// evaluated is a plugin of a snapshot as evaluated in a folder of its own.
type evaluated struct {
	dir    string
	plugin *provision.Plugin
	digest []byte
	// signer is the key whose good signature plugin.sig holds, or "".
	signer string
	// untrusted says why the source does not install it, or "".
	untrusted string
	// warnings and migrations are the definition's warnings and its
	// migration steps, in words, for the review.
	warnings, migrations []string
}

// evaluate writes a plugin of a snapshot of src into dir, evaluates it
// and checks its signature against the keys src trusts.
func (f *pluginsFacet) evaluate(ctx context.Context, src Source, sn Snapshot, id, dir string) (*evaluated, error) {
	if f.d.Runtime == nil {
		return nil, fmt.Errorf("%w: the plugin runtime is off on this server", rk.ErrPrecondition)
	}
	files, ok := sn[id]
	if !ok {
		return nil, fmt.Errorf("%w: the source has no plugin %s", rk.ErrNotFound, id)
	}
	if err := os.RemoveAll(dir); err != nil {
		return nil, err
	}
	if err := extract(dir, files); err != nil {
		return nil, err
	}
	e, err := f.d.Runtime.Evaluate(ctx, dir)
	if err != nil {
		return nil, err
	}
	m, d := e.Manifest, e.Definition
	if m.ID != id {
		return nil, fmt.Errorf("%w: the folder of plugin %s says its id is %s", rk.ErrInvalid, id, m.ID)
	}
	p, err := provision.NewPlugin(m, d, sn.FS(id))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", rk.ErrInvalid, err)
	}
	ev := &evaluated{dir: dir, plugin: p, digest: plugindef.Digest(m.Raw, d.Encoded, files), warnings: e.Warnings}
	for _, s := range e.Steps {
		ev.migrations = append(ev.migrations, s.Words())
	}
	ev.signer, ev.untrusted = plugindef.Trusted(src.Keys, files, ev.digest)
	return ev, nil
}

// scratch is a folder for evaluating plugins, removed by the func it
// returns.
func (f *pluginsFacet) scratch() (string, func(), error) {
	base := ""
	if f.d.StateDir != "" {
		base = filepath.Join(f.d.StateDir, "review")
		if err := os.MkdirAll(base, 0o700); err != nil {
			return "", nil, err
		}
	}
	dir, err := os.MkdirTemp(base, "plugin-")
	if err != nil {
		return "", nil, err
	}
	return dir, func() { _ = os.RemoveAll(dir) }, nil
}

func (f *pluginsFacet) review(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	r, err := f.t.Fields("ReviewPlugins", in)
	if err != nil {
		return nil, err
	}
	src, err := f.source(ctx, r["source"])
	if err != nil {
		return nil, err
	}
	commit := sval.String(r, "commit")
	if commit == "" {
		commit = src.Commit
	}
	if commit == "" || (commit != src.Commit && commit != src.Latest) {
		return nil, f.precondition(status.FailedPrecondition, "plugins.not_checked", "the source is not at "+commit+" and check found no such commit",
			"rookery plugin source check")
	}
	sn, err := f.s.Snapshot(ctx, src.ID, commit)
	if errors.Is(err, rk.ErrNotFound) {
		return nil, f.precondition(status.FailedPrecondition, "plugins.not_checked", "no snapshot of the source at "+commit, "rookery plugin source check")
	}
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(sval.List(r, "plugins")))
	for _, v := range sval.List(r, "plugins") {
		id, _ := v.(string)
		if _, ok := sn[id]; !ok {
			return nil, f.t.NotFound("plugin in the source", id)
		}
		ids = append(ids, id)
	}
	// Up to four evaluations at a time; each answer keeps its request's place.
	out := make([]any, len(ids))
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(reviewConcurrency)
	for i, id := range ids {
		i, id := i, id
		g.Go(func() error {
			rv, err := f.reviewCached(gctx, src, commit, sn, id)
			if err != nil {
				return err
			}
			out[i] = rv
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}
	return out, nil
}

// reviewConcurrency is how many plugins are evaluated at once.
const reviewConcurrency = 4

// reviewCached reuses a review of the same source commit and plugin files,
// until the source is read again and clearSourceCache forgets them.
func (f *pluginsFacet) reviewCached(ctx context.Context, src Source, commit string, sn Snapshot, id string) (value.Struct, error) {
	key := hexID(src.ID) + "/" + commit + "/" + id + "/" + contentCommit(sn[id]) + "/" + strings.Join(src.Keys, "\x00")
	if f.d.Runtime != nil {
		key += fmt.Sprintf("/server:%t", f.d.Runtime.ServerRuntime())
		// A test runtime changes its definition for the same files.
		if g, ok := f.d.Runtime.(interface{ ReviewGeneration() uint64 }); ok {
			key += fmt.Sprintf("/generation:%d", g.ReviewGeneration())
		}
	}
	if v, ok := cachedReview(key); ok {
		return v, nil
	}
	v, err := f.reviewOne(ctx, src, sn, id)
	if err != nil {
		return value.Struct{}, err
	}
	storeReview(key, v)
	return v, nil
}

func (f *pluginsFacet) reviewOne(ctx context.Context, src Source, sn Snapshot, id string) (value.Struct, error) {
	if files, ok := sn[id]; ok {
		empty := &plugindef.Definition{}
		enc, err := empty.Encode()
		if err != nil {
			return value.Struct{}, err
		}
		// A plugin of the earlier format is listed, and refused.
		if sn.TypeScript(id) {
			m := typeScriptManifest(files, id)
			digest := plugindef.Digest(m.Raw, enc, files)
			signer, _ := plugindef.Trusted(src.Keys, files, digest)
			return f.buildReview(ctx, id, m, empty, digest, signer, plugindef.TypeScriptMessage(id), nil)
		}
		if m, err := plugindef.Metadata(ctx, sn.FS(id)); err == nil {
			if m.ID != id {
				return value.Struct{}, f.t.Invalid([]string{"plugins"}, fmt.Sprintf("the folder of plugin %s says its id is %s", id, m.ID))
			}
			if reqErr := m.CheckRookery(); reqErr != nil {
				digest := plugindef.Digest(m.Raw, enc, files)
				signer, _ := plugindef.Trusted(src.Keys, files, digest)
				return f.buildReview(ctx, id, m, empty, digest, signer, reqErr.Error(), nil)
			}
		}
	}
	dir, done, err := f.scratch()
	if err != nil {
		return value.Struct{}, err
	}
	defer done()
	ev, err := f.evaluate(ctx, src, sn, id, dir)
	switch {
	case errors.Is(err, plugindef.ErrIncompatibleRookery):
		return value.Struct{}, f.precondition(status.FailedPrecondition, "plugins.requires", err.Error(), "upgrade Rookery before installing this plugin")
	case errors.Is(err, rk.ErrPrecondition):
		return value.Struct{}, f.precondition(status.FailedPrecondition, "plugins.no_runtime", err.Error(), "")
	case errors.Is(err, rk.ErrInvalid), errors.Is(err, rk.ErrNotFound):
		return value.Struct{}, f.t.Invalid([]string{"plugins"}, err.Error())
	case err != nil:
		return value.Struct{}, err
	}
	refused := ev.plugin.Definition.PlatformPartsProblem()
	if refused == "" {
		refused = ev.untrusted
	}
	if refused == "" && f.serverRuntimeOff(ev.plugin.Manifest) {
		refused = facet.ServerRuntimeOffMessage(id)
	}
	if refused == "" {
		refused = f.requiresProblem(ctx, ev.plugin.Manifest)
	}
	return f.buildReview(ctx, id, ev.plugin.Manifest, ev.plugin.Definition, ev.digest, ev.signer, refused, ev)
}

func (f *pluginsFacet) buildReview(ctx context.Context, id string, m *plugindef.Manifest, d *plugindef.Definition, digest []byte, signer, refused string, ev *evaluated) (value.Struct, error) {
	def, err := d.Value()
	if err != nil {
		return value.Struct{}, err
	}
	requires := map[string]any{}
	if m.Requires.Rookery != "" {
		requires["rookery"] = m.Requires.Rookery
	}
	for k, v := range m.Requires.Plugins {
		requires[k] = v
	}
	fields := map[string]any{"plugin": id, "label": m.Name, "version": m.Version, "permissions": anyStrings(m.Permissions),
		"requires": requires, "definition": def, "digest": digest}
	if len(m.Requires.Capabilities) > 0 {
		fields["capabilities"] = anyStrings(m.Requires.Capabilities)
	}
	if m.Description != "" {
		fields["description"] = m.Description
	}
	if m.License != "" {
		fields["license"] = m.License
	}
	if signer != "" {
		fields["signer"] = signer
	}
	old, err := f.installed(ctx, id)
	if err != nil {
		return value.Struct{}, err
	}
	if old != nil {
		fields["installed"] = old.Version
		if refused == "" && ev != nil {
			if _, why, err := f.upgrade(ctx, ev, old.Version); err != nil {
				return value.Struct{}, err
			} else {
				refused = why
			}
		}
	}
	if refused != "" {
		fields["refused"] = refused
	}
	if ev != nil && len(ev.warnings) > 0 {
		fields["warnings"] = anyStrings(ev.warnings)
	}
	if ev != nil && len(ev.migrations) > 0 {
		fields["migrations"] = anyStrings(ev.migrations)
	}
	return f.t.Struct("PluginReview", fields)
}

// requiresProblem says which plugin a manifest requires is missing or
// at a version out of its range.
func (f *pluginsFacet) requiresProblem(ctx context.Context, m *plugindef.Manifest) string {
	if len(m.Requires.Plugins) == 0 {
		return ""
	}
	avail, err := f.d.AvailablePlugins(ctx)
	if err != nil {
		return err.Error()
	}
	var out []string
	for id, rng := range m.Requires.Plugins {
		p := avail[id]
		if p == nil {
			out = append(out, fmt.Sprintf("it needs the plugin %s %s, which is not installed", id, rng))
			continue
		}
		if ok, err := plugindef.InRange(p.Version, rng); err != nil || !ok {
			out = append(out, fmt.Sprintf("it needs the plugin %s %s, and %s is installed", id, rng, p.Version))
		}
	}
	return strings.Join(out, "; ")
}

// profileChange is a profile migrate rewrote for a new version of a
// plugin.
type profileChange struct {
	host    rk.Host
	base    uint64
	profile provision.Profile
}

// upgrade checks the profiles that list a feature of the plugin against
// its new version. Values that no longer fit the new config are carried
// over by the plugin's migration steps, when it has any, into the
// changes to store once the plugin is updated; without any, or when the
// migrated values do not fit either, refused says why.
func (f *pluginsFacet) upgrade(ctx context.Context, ev *evaluated, from string) ([]profileChange, string, error) {
	p := ev.plugin
	avail, err := f.d.AvailablePlugins(ctx)
	if err != nil {
		return nil, "", err
	}
	next := map[string]*provision.Plugin{}
	for id, x := range avail {
		next[id] = x
	}
	next[p.ID] = p
	cat := provision.NewCatalogue(next)
	var changes []profileChange
	var refused []string
	err = f.eachProfile(ctx, func(h rk.Host, r profiles.Record) error {
		if !lists(r.Profile, p.ID) {
			return nil
		}
		probs := ofPlugin(r.Profile, provision.Check(r.Profile, cat), p.ID)
		if len(probs) == 0 {
			return nil
		}
		if !p.Definition.Migrates {
			refused = append(refused, fmt.Sprintf("%s: %s; %s %s brings no migration steps", h.Name, probs[0].Message, p.ID, p.Version))
			return nil
		}
		np := r.Profile
		np.Features = append([]provision.FeatureUse(nil), r.Profile.Features...)
		for i, u := range np.Features {
			plugin, feature, _ := strings.Cut(u.Feature, "/")
			if plugin != p.ID {
				continue
			}
			args := u.Config
			if args == nil {
				args = map[string]any{}
			}
			got, err := f.d.Runtime.Migrate(ctx, ev.dir, p.Manifest, feature, from, args)
			if err != nil {
				refused = append(refused, fmt.Sprintf("%s: %v", h.Name, err))
				return nil
			}
			np.Features[i] = provision.FeatureUse{Feature: u.Feature, Config: got, Secrets: u.Secrets}
		}
		if probs := ofPlugin(np, provision.Check(np, cat), p.ID); len(probs) > 0 {
			refused = append(refused, fmt.Sprintf("%s: after its migration steps, %s", h.Name, probs[0].Message))
			return nil
		}
		changes = append(changes, profileChange{host: h, base: r.Revision, profile: np})
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	return changes, strings.Join(refused, "; "), nil
}

// lists says a profile lists a feature of a plugin.
func lists(p provision.Profile, plugin string) bool {
	for _, u := range p.Features {
		if id, _, _ := strings.Cut(u.Feature, "/"); id == plugin {
			return true
		}
	}
	return false
}

// ofPlugin are the problems with a profile's features of a plugin.
func ofPlugin(p provision.Profile, probs []provision.Problem, plugin string) []provision.Problem {
	var out []provision.Problem
	for _, pr := range probs {
		if len(pr.Path) < 2 || pr.Path[0] != "features" {
			continue
		}
		var i int
		if _, err := fmt.Sscan(pr.Path[1], &i); err != nil || i >= len(p.Features) {
			continue
		}
		if id, _, _ := strings.Cut(p.Features[i].Feature, "/"); id == plugin {
			out = append(out, pr)
		}
	}
	return out
}

// eachProfile calls fn with every host's current profile.
func (f *pluginsFacet) eachProfile(ctx context.Context, fn func(h rk.Host, r profiles.Record) error) error {
	ps := profiles.Store{P: f.d.State}
	after := ""
	for {
		page, err := f.d.State.Hosts().List(ctx, rk.HostQuery{Limit: 500, After: after})
		if err != nil {
			return err
		}
		for _, h := range page.Hosts {
			r, err := ps.Current(ctx, h)
			if err != nil {
				return err
			}
			if err := fn(h, r); err != nil {
				return err
			}
		}
		if page.Next == "" {
			return nil
		}
		after = page.Next
	}
}

// uses are the hosts whose profiles list a feature of a plugin.
func (f *pluginsFacet) uses(ctx context.Context, plugin string) ([]string, error) {
	var out []string
	err := f.eachProfile(ctx, func(h rk.Host, r profiles.Record) error {
		if lists(r.Profile, plugin) {
			out = append(out, h.Name)
		}
		return nil
	})
	return out, err
}

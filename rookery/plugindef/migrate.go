package plugindef

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"

	"github.com/aiviarium/sparrow/heron/library"

	"github.com/aiviarium/rookery/rookery/rk"
)

// Migrate carries a feature's stored values, written for the plugin's
// version from ("" when it's unknown), to the version of the definition in
// fsys: its migration steps for that feature, in the order written.
func Migrate(ctx context.Context, fsys fs.FS, feature, from string, config map[string]any) (map[string]any, error) {
	ev, err := Evaluate(ctx, fsys)
	if err != nil {
		return nil, err
	}
	var tree *library.Tree
	out := maps.Clone(config)
	if out == nil {
		out = map[string]any{}
	}
	for _, s := range ev.Steps {
		if s.Feature != feature || !s.applies(from) {
			continue
		}
		switch s.Kind {
		case "rename":
			if v, ok := out[s.From]; ok {
				if _, taken := out[s.To]; !taken {
					out[s.To] = v
				}
				delete(out, s.From)
			}
		case "drop":
			for _, k := range s.Keys {
				delete(out, k)
			}
		case "setDefault":
			if _, ok := out[s.Key]; !ok {
				out[s.Key] = s.Value
			}
		case "scripted":
			if tree == nil {
				cctx, cancel := context.WithTimeout(ctx, EvaluationTimeout)
				tree, err = check(cctx, fsys)
				cancel()
				if err != nil {
					return nil, err
				}
			}
			if out, err = runScripted(ctx, tree, s, from, out); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// applies reports whether the step carries values from the version from:
// always without before, and otherwise only from an older version or one
// it doesn't know.
func (s MigrationStep) applies(from string) bool {
	if s.Before == "" {
		return true
	}
	v, err := semver(from)
	if err != nil {
		return true
	}
	b, err := semver(s.Before)
	return err != nil || compare(v, b) < 0
}

// runScripted calls a scripted step's task, without any grant, the
// environment or the clock, for at most EvaluationTimeout. The map it
// returns is the feature's config, without the keys it answers with null.
func runScripted(ctx context.Context, t *library.Tree, s MigrationStep, from string, config map[string]any) (map[string]any, error) {
	ctx, cancel := context.WithTimeout(ctx, EvaluationTimeout)
	defer cancel()
	r, err := t.Call(ctx, s.Task, map[string]any{"feature": s.Feature, "from": from, "config": config})
	if err != nil {
		why := err.Error()
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			why = fmt.Sprintf("it ran out of time after %s", EvaluationTimeout)
		case errors.Is(err, library.ErrSteps):
			why = "it took more steps than its budget"
		}
		return nil, fmt.Errorf("the migration task %s of %s: %s: %w", s.Task, s.Feature, why, rk.ErrInvalid)
	}
	m, ok := r.Value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("the migration task %s of %s returned %T, not a map: %w", s.Task, s.Feature, r.Value, rk.ErrInvalid)
	}
	// A key the task answers with null is left out, since a task can't
	// remove a key from a map otherwise.
	maps.DeleteFunc(m, func(_ string, v any) bool { return v == nil })
	return m, nil
}

package sources

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/internal/dyn"
	"github.com/aiviarium/rookery/rookery/platform/internal/ids"
	"github.com/aiviarium/rookery/rookery/platform/sources"
	"github.com/aiviarium/rookery/rookery/platform/sqlite/dbtx"
)

// name is a status's or action's name in its namespace.
var name = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,99}$`)

// ---- statuses

// PostStatus sets a namespace's status of a name on a target.
func (s *Sources) PostStatus(ctx context.Context, st sources.Status) (sources.Status, error) {
	t, err := s.CheckTarget(ctx, st.Target)
	if err != nil {
		return st, err
	}
	st.Target = t
	switch {
	case !name.MatchString(st.Name):
		return st, fmt.Errorf("a status's name is lowercase letters, digits, ., - and _: %w", api.ErrInvalid)
	case !slices.Contains(sources.StatusStates, st.State):
		return st, fmt.Errorf("no such state as %q: %w", st.State, api.ErrInvalid)
	}
	if st.Summary, err = sources.Line("summary", st.Summary, sources.MaxTitle, true); err != nil {
		return st, err
	}
	if st.DetailsURL, err = sources.Line("details link", st.DetailsURL, sources.MaxLocator, false); err != nil {
		return st, err
	}
	if len(st.Log) > sources.MaxLog {
		st.Log = st.Log[len(st.Log)-sources.MaxLog:]
	}
	data, err := jsonOf(st.Data)
	if err != nil {
		return st, err
	}
	err = dbtx.Begin(ctx, s.o.DB, func(ctx context.Context, tx *sql.Tx) error {
		var before sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT state FROM source_statuses WHERE repository = ? AND target_key = ? AND namespace = ? AND name = ?`,
			t.Repository[:], t.Key(), st.Namespace, st.Name).Scan(&before)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		now := dbtx.Now()
		if err := tx.QueryRowContext(ctx, `INSERT INTO source_statuses (repository, target_key, kind, ref, change, namespace, name, state,
			summary, details_url, log, data, by, at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (repository, target_key, namespace, name) DO UPDATE SET state = excluded.state, summary = excluded.summary,
			  details_url = excluded.details_url, log = excluded.log, data = excluded.data, by = excluded.by, at = excluded.at
			RETURNING at`, t.Repository[:], t.Key(), t.Kind, nullable(t.Ref), idArg(t.Change), st.Namespace, st.Name, st.State, st.Summary,
			nullable(st.DetailsURL), nullable(st.Log), jsonValue(data), st.By, now).Scan(&now); err != nil {
			return err
		}
		st.At = dbtx.At(now)
		if before.Valid && before.String == st.State {
			return nil
		}
		_, err = s.record(ctx, sources.Event{Target: t, Kind: "rookery.status", Namespace: st.Namespace, Actor: st.By,
			Summary: st.Namespace + "/" + st.Name + ": " + st.State + ", " + st.Summary, Link: st.DetailsURL,
			Data: api.Values{"name": st.Name, "state": st.State}})
		return err
	})
	return st, err
}

// Statuses are the statuses on a target, by namespace and name.
func (s *Sources) Statuses(ctx context.Context, t sources.Target) ([]sources.Status, error) {
	t, err := s.CheckTarget(ctx, t)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).QueryContext(ctx, `SELECT namespace, name, state, summary, details_url, log, data, by, at FROM source_statuses
		WHERE repository = ? AND target_key = ? ORDER BY namespace, name`, t.Repository[:], t.Key())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []sources.Status{}
	for rows.Next() {
		st := sources.Status{Target: t}
		var details, logText, data sql.NullString
		var at int64
		if err := rows.Scan(&st.Namespace, &st.Name, &st.State, &st.Summary, &details, &logText, &data, &st.By, &at); err != nil {
			return nil, err
		}
		st.DetailsURL, st.Log, st.At = details.String, logText.String, dbtx.At(at)
		if data.Valid {
			if st.Data, err = valueOf([]byte(data.String)); err != nil {
				return nil, err
			}
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

// ---- actions

// arrayOf writes a string slice as a JSON array.
func arrayOf(ss []string) string {
	if ss == nil {
		ss = []string{}
	}
	b, _ := json.Marshal(ss)
	return string(b)
}

func stringsOf(s string) ([]string, error) {
	var out []string
	if s == "" {
		return []string{}, nil
	}
	err := json.Unmarshal([]byte(s), &out)
	if out == nil {
		out = []string{}
	}
	return out, err
}

func idsOf(s string) ([][16]byte, error) {
	var hexes []string
	if s != "" {
		if err := json.Unmarshal([]byte(s), &hexes); err != nil {
			return nil, err
		}
	}
	out := make([][16]byte, 0, len(hexes))
	for _, h := range hexes {
		id, ok := ids.Parse(h)
		if !ok {
			return nil, fmt.Errorf("a bad repository id %q", h)
		}
		out = append(out, id)
	}
	return out, nil
}

func idsArray(ids [][16]byte) string {
	hexes := make([]string, len(ids))
	for i, id := range ids {
		hexes[i] = hex.EncodeToString(id[:])
	}
	b, _ := json.Marshal(hexes)
	return string(b)
}

// DeclareAction offers an action, or replaces the namespace's of the same id.
func (s *Sources) DeclareAction(ctx context.Context, a sources.Action) (sources.Action, error) {
	if !name.MatchString(a.ID) {
		return a, fmt.Errorf("an action's id is lowercase letters, digits, ., - and _: %w", api.ErrInvalid)
	}
	var err error
	if a.Label, err = sources.Line("label", a.Label, 100, true); err != nil {
		return a, err
	}
	if a.Help, err = sources.Line("help", a.Help, sources.MaxTitle, false); err != nil {
		return a, err
	}
	if a.Confirm, err = sources.Line("confirmation", a.Confirm, sources.MaxTitle, false); err != nil {
		return a, err
	}
	if a.Group, err = sources.Line("group", a.Group, 100, false); err != nil {
		return a, err
	}
	if len(a.AppliesTo) == 0 {
		return a, fmt.Errorf("an action applies to something: %w", api.ErrInvalid)
	}
	for _, k := range a.AppliesTo {
		if !slices.Contains(sources.TargetKinds, k) {
			return a, fmt.Errorf("no such kind of target as %q: %w", k, api.ErrInvalid)
		}
	}
	for _, c := range a.Categories {
		if err := sources.CheckCategory(c); err != nil {
			return a, err
		}
	}
	if len(a.Form) > sources.MaxFields {
		return a, fmt.Errorf("a form has at most %d fields: %w", sources.MaxFields, api.ErrInvalid)
	}
	seen := map[string]bool{}
	for n := range a.Form {
		f := &a.Form[n]
		switch {
		case !name.MatchString(f.Name) || seen[f.Name]:
			return a, fmt.Errorf("the form's field %q is not a unique lowercase name: %w", f.Name, api.ErrInvalid)
		case !slices.Contains(sources.FieldKinds, f.Kind):
			return a, fmt.Errorf("no such kind of field as %q: %w", f.Kind, api.ErrInvalid)
		case f.Kind == "choice" && len(f.Choices) == 0:
			return a, fmt.Errorf("the choice field %s has no choices: %w", f.Name, api.ErrInvalid)
		}
		seen[f.Name] = true
		if f.Label, err = sources.Line("field's label", f.Label, 100, true); err != nil {
			return a, err
		}
		f.Def = nil
		if f.Default != nil {
			b, err := dyn.Marshal(f.Default)
			if err != nil {
				return a, err
			}
			f.Def = b
		}
	}
	form, err := json.Marshal(a.Form)
	if err != nil {
		return a, err
	}
	_, err = s.q(ctx).ExecContext(ctx, `INSERT INTO source_actions (namespace, id, label, help, applies_to, repositories, categories,
		abilities, form, confirm, grp, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (namespace, id) DO UPDATE SET label = excluded.label, help = excluded.help, applies_to = excluded.applies_to,
		  repositories = excluded.repositories, categories = excluded.categories, abilities = excluded.abilities, form = excluded.form,
		  confirm = excluded.confirm, grp = excluded.grp, updated_at = excluded.updated_at`,
		a.Namespace, a.ID, a.Label, nullable(a.Help), arrayOf(a.AppliesTo), idsArray(a.Repositories), arrayOf(a.Categories),
		arrayOf(a.Abilities), string(form), nullable(a.Confirm), nullable(a.Group), dbtx.Now())
	return a, err
}

// RemoveAction takes a namespace's action away.
func (s *Sources) RemoveAction(ctx context.Context, namespace, id string) error {
	_, err := s.q(ctx).ExecContext(ctx, "DELETE FROM source_actions WHERE namespace = ? AND id = ?", namespace, id)
	return err
}

const actionColumns = "namespace, id, label, help, applies_to, repositories, categories, abilities, form, confirm, grp"

func scanAction(row scanner) (sources.Action, error) {
	var a sources.Action
	var help, applies, repos, categories, abilities, form, confirm, group sql.NullString
	err := row.Scan(&a.Namespace, &a.ID, &a.Label, &help, &applies, &repos, &categories, &abilities, &form, &confirm, &group)
	if errors.Is(err, sql.ErrNoRows) {
		return a, fmt.Errorf("no such action: %w", api.ErrNotFound)
	}
	if err != nil {
		return a, err
	}
	a.Help, a.Confirm, a.Group = help.String, confirm.String, group.String
	if a.AppliesTo, err = stringsOf(applies.String); err != nil {
		return a, err
	}
	if a.Repositories, err = idsOf(repos.String); err != nil {
		return a, err
	}
	if a.Categories, err = stringsOf(categories.String); err != nil {
		return a, err
	}
	if a.Abilities, err = stringsOf(abilities.String); err != nil {
		return a, err
	}
	if form.Valid {
		if err := json.Unmarshal([]byte(form.String), &a.Form); err != nil {
			return a, err
		}
	}
	for n := range a.Form {
		if len(a.Form[n].Def) > 0 {
			if a.Form[n].Default, err = dyn.Unmarshal(a.Form[n].Def); err != nil {
				return a, err
			}
		}
	}
	return a, nil
}

func (s *Sources) categoryOf(ctx context.Context, t sources.Target) (string, error) {
	if t.Kind != sources.TargetChange {
		return "", nil
	}
	var c string
	err := s.q(ctx).QueryRowContext(ctx, "SELECT category FROM change_requests WHERE id = ?", t.Change[:]).Scan(&c)
	return c, err
}

// Actions are the actions offered on a target, by namespace and label.
func (s *Sources) Actions(ctx context.Context, t sources.Target) ([]sources.Action, error) {
	t, err := s.CheckTarget(ctx, t)
	if err != nil {
		return nil, err
	}
	cat, err := s.categoryOf(ctx, t)
	if err != nil {
		return nil, err
	}
	rows, err := s.q(ctx).QueryContext(ctx, "SELECT "+actionColumns+" FROM source_actions ORDER BY namespace, label, id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []sources.Action{}
	for rows.Next() {
		a, err := scanAction(rows)
		if err != nil {
			return nil, err
		}
		if a.Applies(t, cat) {
			out = append(out, a)
		}
	}
	return out, rows.Err()
}

// ---- runs

func checkInput(form []sources.Field, in api.Values) error {
	for k := range in {
		if !slices.ContainsFunc(form, func(f sources.Field) bool { return f.Name == k }) {
			return fmt.Errorf("the form has no field %q: %w", k, api.ErrInvalid)
		}
	}
	for _, f := range form {
		v, ok := in[f.Name]
		if !ok || v == nil {
			if f.Required {
				return fmt.Errorf("the field %s is required: %w", f.Label, api.ErrInvalid)
			}
			continue
		}
		var good bool
		switch f.Kind {
		case "boolean":
			_, good = v.(bool)
		case "number":
			switch v.(type) {
			case int64, uint64, float64:
				good = true
			}
		case "choice":
			str, isStr := v.(string)
			good = isStr && slices.Contains(f.Choices, str)
		default:
			_, good = v.(string)
		}
		if !good {
			return fmt.Errorf("the field %s does not take that value: %w", f.Label, api.ErrInvalid)
		}
	}
	return nil
}

// Invoke records a run of a namespace's action on a target.
func (s *Sources) Invoke(ctx context.Context, namespace, action string, t sources.Target, in api.Values, by string) (sources.Invocation, error) {
	t, err := s.CheckTarget(ctx, t)
	if err != nil {
		return sources.Invocation{}, err
	}
	a, err := scanAction(s.q(ctx).QueryRowContext(ctx, "SELECT "+actionColumns+" FROM source_actions WHERE namespace = ? AND id = ?",
		namespace, action))
	if err != nil {
		return sources.Invocation{}, err
	}
	cat, err := s.categoryOf(ctx, t)
	if err != nil {
		return sources.Invocation{}, err
	}
	if !a.Applies(t, cat) {
		return sources.Invocation{}, fmt.Errorf("the action %s.%s is not offered there: %w", namespace, action, api.ErrNotFound)
	}
	if in == nil {
		in = api.Values{}
	}
	if err := checkInput(a.Form, in); err != nil {
		return sources.Invocation{}, err
	}
	input, err := dyn.Marshal(in)
	if err != nil {
		return sources.Invocation{}, err
	}
	id := ids.New()
	err = dbtx.Begin(ctx, s.o.DB, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO source_invocations (id, namespace, action, repository, kind, ref, change, input, by, at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, id[:], namespace, action, t.Repository[:], t.Kind, nullable(t.Ref), idArg(t.Change),
			string(input), by, dbtx.Now()); err != nil {
			return err
		}
		if _, err := s.record(ctx, sources.Event{Target: t, Kind: "rookery.action.invoked", Namespace: namespace, Actor: by,
			Summary: a.Label, Data: api.Values{"invocation": ids.Hex(id), "action": action}}); err != nil {
			return err
		}
		dbtx.AfterCommit(ctx, func() { s.sig.Notify(sources.SignalInvocations) })
		return nil
	})
	if err != nil {
		return sources.Invocation{}, err
	}
	return s.Invocation(ctx, id)
}

const invocationColumns = "id, namespace, action, repository, kind, ref, change, input, by, state, message, at, resolved_at"

func scanInvocation(row scanner) (sources.Invocation, error) {
	var v sources.Invocation
	var id, repo, change []byte
	var ref, input, msg sql.NullString
	var state string
	var at int64
	var resolved sql.NullInt64
	err := row.Scan(&id, &v.Namespace, &v.Action, &repo, &v.Target.Kind, &ref, &change, &input, &v.By, &state,
		&msg, &at, &resolved)
	if errors.Is(err, sql.ErrNoRows) {
		return v, fmt.Errorf("no such run of an action: %w", api.ErrNotFound)
	}
	if err != nil {
		return v, err
	}
	v.ID, v.Target.Repository, v.State, v.At = dbtx.IDOf(id), dbtx.IDOf(repo), state, dbtx.At(at)
	if change != nil {
		c := dbtx.IDOf(change)
		v.Target.Change = &c
	}
	v.Target.Ref, v.Message, v.ResolvedAt = ref.String, msg.String, dbtx.AtP(resolved)
	x, err := dyn.Unmarshal([]byte(input.String))
	if err != nil {
		return v, err
	}
	v.Input, _ = x.(api.Values)
	if v.Input == nil {
		v.Input = api.Values{}
	}
	return v, nil
}

// Invocation is a run of an action.
func (s *Sources) Invocation(ctx context.Context, id [16]byte) (sources.Invocation, error) {
	return scanInvocation(s.q(ctx).QueryRowContext(ctx, "SELECT "+invocationColumns+" FROM source_invocations WHERE id = ?", id[:]))
}

// Invocations sends a namespace's pending runs, then each new one.
func (s *Sources) Invocations(ctx context.Context, namespace string, send func(sources.Invocation) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	wake := s.sig.Subscribe(ctx, sources.SignalInvocations)
	sent := map[[16]byte]bool{}
	for {
		rows, err := s.q(ctx).QueryContext(ctx, "SELECT "+invocationColumns+` FROM source_invocations
			WHERE namespace = ? AND state = 'pending' ORDER BY at, id LIMIT 500`, namespace)
		if err != nil {
			return err
		}
		var list []sources.Invocation
		for rows.Next() {
			v, err := scanInvocation(rows)
			if err != nil {
				rows.Close()
				return err
			}
			list = append(list, v)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		pending := map[[16]byte]bool{}
		for _, v := range list {
			pending[v.ID] = true
			if sent[v.ID] {
				continue
			}
			sent[v.ID] = true
			if err := send(v); err != nil {
				return err
			}
		}
		for id := range sent {
			if !pending[id] {
				delete(sent, id)
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-wake:
		}
	}
}

// Resolve records a namespace's answer to a run of its action.
func (s *Sources) Resolve(ctx context.Context, namespace string, id [16]byte, succeeded bool, message, by string) (sources.Invocation, error) {
	message, err := sources.Line("message", message, sources.MaxTitle, false)
	if err != nil {
		return sources.Invocation{}, err
	}
	state := sources.RunFailed
	if succeeded {
		state = sources.RunSucceeded
	}
	err = dbtx.Begin(ctx, s.o.DB, func(ctx context.Context, tx *sql.Tx) error {
		v, err := scanInvocation(tx.QueryRowContext(ctx, "SELECT "+invocationColumns+" FROM source_invocations WHERE id = ?", id[:]))
		if err != nil {
			return err
		}
		switch {
		case v.Namespace != namespace:
			return fmt.Errorf("no such run of an action: %w", api.ErrNotFound)
		case v.State == state:
			return nil
		case v.State != sources.RunPending:
			return fmt.Errorf("the run was already answered: %w", api.ErrPrecondition)
		}
		if _, err := tx.ExecContext(ctx, "UPDATE source_invocations SET state = ?, message = ?, resolved_at = ? WHERE id = ?",
			state, nullable(message), dbtx.Now(), id[:]); err != nil {
			return err
		}
		summary := v.Action + " " + state
		if message != "" {
			summary += ": " + message
		}
		_, err = s.record(ctx, sources.Event{Target: v.Target, Kind: "rookery.action.resolved", Namespace: namespace, Actor: by,
			Summary: summary, Data: api.Values{"invocation": ids.Hex(id), "action": v.Action, "state": state}})
		return err
	})
	if err != nil {
		return sources.Invocation{}, err
	}
	return s.Invocation(ctx, id)
}

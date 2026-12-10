package hosts

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/internal/bulk"
	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/profiles"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/provisioners"
	"github.com/aiviarium/rookery/rookery/rk"
)

// Job kinds of applies.
const (
	// ApplyKind builds a host's bundle from its current profile, streams
	// it to the host's rookeryd and follows the run. It runs once: an
	// apply a stopped server left running fails as interrupted.
	ApplyKind = "hosts.apply"
	// RolloutKind applies many hosts, a batch at a time, each as an apply
	// job of its own under it.
	RolloutKind = "hosts.rollout"
)

// ApplyTimeout bounds one host's apply.
const ApplyTimeout = time.Hour

// Jobs are the facet's job kinds.
func Jobs(d facet.Deps) []facet.Job {
	a := &applier{d: d, s: profiles.Store{P: d.State}}
	return []facet.Job{
		{Kind: ApplyKind, Handler: rk.JobHandlerFunc(a.apply), Options: rk.HandlerOptions{Once: true}},
		{Kind: RolloutKind, Handler: rk.JobHandlerFunc(a.rollout), Options: rk.HandlerOptions{Once: true}},
		{Kind: RemoveKind, Handler: rk.JobHandlerFunc(a.remove), Options: rk.HandlerOptions{Once: true}},
		{Kind: UpdateKind, Handler: rk.JobHandlerFunc(a.updateJob), Options: rk.HandlerOptions{Once: true}},
		{Kind: AddKind, Handler: rk.JobHandlerFunc(a.enrol), Options: rk.HandlerOptions{Once: true}},
		{Kind: ActionKind, Handler: rk.JobHandlerFunc(a.action), Options: rk.HandlerOptions{Once: true}},
	}
}

func (h *hostsFacet) jobRef(j rk.Job) value.Struct {
	f := map[string]any{"id": value.UUID(j.ID), "kind": j.Kind}
	if j.Subject != "" {
		f["subject"] = j.Subject
	}
	return h.t.MustStruct("JobRef", f)
}

// applyHost is Actions.apply: an apply job for one host.
func (h *hostsFacet) applyHost(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	r, err := h.t.Fields("ApplyRequest", in)
	if err != nil {
		return nil, err
	}
	id, ok := r["host"].(value.UUID)
	if !ok {
		return nil, h.t.Invalid([]string{"host"}, "a host id is a UUID")
	}
	x, err := h.d.State.Hosts().Get(ctx, id)
	if errors.Is(err, rk.ErrNotFound) {
		return nil, h.t.NotFound("host", hex.EncodeToString(id[:]))
	}
	if err != nil {
		return nil, err
	}
	c := h.d.Caller(ctx, call)
	if h.level(ctx, x, c) < rk.LevelManage {
		return nil, &session.Error{Code: status.PermissionDenied, Message: "applying " + x.Name + " needs manage on it"}
	}
	rec, err := profiles.Store{P: h.d.State}.Current(ctx, x)
	if err != nil {
		return nil, err
	}
	if !rec.Profile.Applies() {
		return nil, h.notApplied(x, rec.Profile.Type)
	}
	if err := h.strands(ctx, x, rec.Profile); err != nil {
		return nil, err
	}
	tags := append([]any{}, sval.List(r, "tags")...)
	check, _ := r["check"].(bool)
	j, err := h.d.State.Jobs().Enqueue(ctx, rk.NewJob{Kind: ApplyKind, Subject: Resource(x.ID), CreatedBy: c.Principal, MaxAttempts: 1,
		Params: rk.Values{"host": hex.EncodeToString(x.ID[:]), "check": check, "tags": tags}})
	if err != nil {
		return nil, err
	}
	h.audit(ctx, c, "host.apply", x, rk.Values{"job": j.ID, "check": check})
	return h.jobRef(j), nil
}

// strands refuses a profile that drops the feature behind a provisioner
// of the nest that still holds machines.
func (h *hostsFacet) strands(ctx context.Context, x rk.Host, p provision.Profile) error {
	dropped, err := provisioners.Dropped(ctx, h.d, x.ID, p)
	if err != nil || len(dropped) == 0 {
		return err
	}
	msg := strandsMessage(x, dropped)
	return h.t.Error(status.FailedPrecondition, msg, "precondition", "Precondition", map[string]any{"reason": "hosts.strands_machines",
		"message": msg, "fix": "destroy its machines first (rookery machine list), or keep the feature"})
}

func strandsMessage(x rk.Host, dropped []string) string {
	return x.Name + "'s profile no longer offers " + strings.Join(dropped, ", ") + ", which still holds machines"
}

func (h *hostsFacet) notApplied(x rk.Host, typ string) error {
	msg := x.Name + " is a " + typ + " host, which is not applied: rookeryd only"
	return h.t.Error(status.FailedPrecondition, msg, "precondition", "Precondition", map[string]any{"reason": "hosts.not_applied",
		"message": msg, "fix": "make it a nest or a workstation with rookery.profiles first"})
}

// rollout is Actions.rollout: one job that applies many hosts.
func (h *hostsFacet) rollout(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	r, err := h.t.Fields("RolloutRequest", in)
	if err != nil {
		return nil, err
	}
	ids := []any{}
	for _, v := range sval.List(r, "hosts") {
		id, ok := v.(value.UUID)
		if !ok {
			return nil, h.t.Invalid([]string{"hosts"}, "a host id is a UUID")
		}
		if _, err := h.d.State.Hosts().Get(ctx, id); errors.Is(err, rk.ErrNotFound) {
			return nil, h.t.Invalid([]string{"hosts"}, "no host has the id "+hex.EncodeToString(id[:]))
		} else if err != nil {
			return nil, err
		}
		ids = append(ids, hex.EncodeToString(id[:]))
	}
	types := []any{}
	for _, t := range sval.List(r, "types") {
		types = append(types, h.t.EnumName(t))
	}
	batch := sval.Uint(r, "batch")
	if batch == 0 {
		batch = 1
	}
	if batch > 4 {
		return nil, h.t.Invalid([]string{"batch"}, "a roll-out applies 4 hosts at a time at most")
	}
	stop, _ := r["stopOnFailure"].(bool)
	c := h.d.Caller(ctx, call)
	j, err := h.d.State.Jobs().Enqueue(ctx, rk.NewJob{Kind: RolloutKind, CreatedBy: c.Principal, MaxAttempts: 1,
		Params: rk.Values{"hosts": ids, "types": types, "batch": int64(batch), "stopOnFailure": stop}})
	if err != nil {
		return nil, err
	}
	return h.jobRef(j), nil
}

type applier struct {
	d facet.Deps
	s profiles.Store
}

func hostParam(p rk.Values) ([16]byte, error) {
	var id [16]byte
	s, _ := p["host"].(string)
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != 16 {
		return id, rk.Fail(3, "hosts.params", "the job names no host")
	}
	copy(id[:], b)
	return id, nil
}

// apply is the apply job.
func (a *applier) apply(ctx context.Context, run rk.JobRun) (rk.Value, error) {
	job := run.Job()
	id, err := hostParam(job.Params)
	if err != nil {
		return nil, err
	}
	check, _ := job.Params["check"].(bool)
	x, err := a.d.State.Hosts().Get(ctx, id)
	if err != nil {
		return nil, err
	}
	rec, err := a.s.Current(ctx, x)
	if err != nil {
		return nil, err
	}
	if !rec.Profile.Applies() {
		return nil, rk.Fail(9, "hosts.not_applied", x.Name+" is a "+rec.Profile.Type+" host, which is not applied")
	}
	if dropped, err := provisioners.Dropped(ctx, a.d, x.ID, rec.Profile); err != nil {
		return nil, err
	} else if len(dropped) > 0 && !check {
		return nil, rk.Fail(9, "hosts.strands_machines", strandsMessage(x, dropped))
	}
	_, plugins, err := a.d.Catalogue(ctx)
	if err != nil {
		return nil, err
	}
	// A profile stored before a field was removed keeps applying: the field
	// is dropped, and the log says which.
	if a.d.Log != nil {
		cat := provision.NewCatalogue(plugins)
		for _, u := range rec.Profile.Features {
			f, ok := cat.Feature(u.Feature)
			if !ok {
				continue
			}
			if names := provision.UnknownConfig(plugindef.ConfigType(f.Facet), u.Config); len(names) > 0 {
				a.d.Log.Warn("a profile sets fields the feature no longer has; they are dropped", "host", x.Name, "feature", u.Feature, "fields", names)
			}
		}
	}
	// A step is named for people by its feature's label, or by the id when
	// the catalogue does not know it.
	labels := map[string]string{}
	for _, p := range plugins {
		for _, f := range p.Features {
			labels[f.ID] = f.Label
		}
	}
	// Secret fields come out of the seal only here, for this request to the host.
	full, err := a.s.Unseal(ctx, x, rec.Profile)
	if err != nil {
		return nil, rk.Fail(9, "hosts.secret", err.Error())
	}
	b, err := provision.Build(full, rec.Revision, plugins)
	if err != nil {
		// A package id no catalogue has and whose source is unknown is the
		// input's: say so as invalid_argument.
		if errors.Is(err, rk.ErrInvalid) {
			return nil, rk.Fail(uint64(status.InvalidArgument), "hosts.profile", strings.TrimSuffix(err.Error(), ": "+rk.ErrInvalid.Error()))
		}
		return nil, rk.Fail(9, "hosts.profile", err.Error())
	}
	n, err := a.d.HubNode()
	if err != nil {
		return nil, err
	}
	what := "applying"
	if check {
		what = "checking"
	}
	logf(ctx, run, rk.LogInfo, "%s %s at profile revision %d: %s with %s (%d KiB, sha256 %x)", what, x.Name, rec.Revision,
		rec.Profile.Type, featureList(rec.Profile), len(b.Data)>>10, b.SHA256[:6])
	node := NodeID(x.ID)
	ht := sval.New(conform.Facet(interfaces.Host, node))
	tags := []any{}
	if l, ok := job.Params["tags"].([]any); ok {
		tags = l
	}
	cctx, cancel := context.WithTimeout(ctx, ApplyTimeout)
	defer cancel()
	features, err := provision.Values(ht, b.Features)
	if err != nil {
		return nil, err
	}
	// The stream starts with a step of its own, so a client sees what an
	// apply is waiting on before the host says anything.
	connectAt := time.Now().UTC()
	connect := rk.Step{ID: "connect", Name: "Connect to " + x.Name, State: rk.StepRunning, StartedAt: &connectAt}
	_ = run.Step(ctx, connect)
	connectDone := false
	cc, err := n.Open(cctx, node, "Apply.apply", ht.MustStruct("ApplyRequest", map[string]any{"bundle": value.Token(1),
		"sha256": b.SHA256[:], "revision": rec.Revision, "check": check, "tags": tags, "features": features}), bulk.CallOptions())
	if err != nil {
		endStep(ctx, run, &connect, rk.StepFailed, oneLine(err.Error()))
		return nil, hostError(x, err)
	}
	sent := make(chan error, 1)
	go func() { sent <- cc.Writer(cctx, 1).WriteAll(b.Data) }()
	var result map[string]any
	var tasks uint64
	var times []taskTime
	var current *rk.Step
	for {
		v, err := cc.Recv(cctx)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if !connectDone {
				endStep(ctx, run, &connect, rk.StepFailed, oneLine(err.Error()))
			}
			return nil, hostError(x, err)
		}
		if !connectDone {
			endStep(ctx, run, &connect, rk.StepSucceeded, "")
			connectDone = true
		}
		name, ev := ht.Variant("ApplyEvent", v)
		switch name {
		case "log":
			li, _ := ht.Fields("LogItem", ev)
			// A line between features belongs to the feature that ended
			// last: the next one starts with its first task.
			_ = run.Log(ctx, rk.LogLine{Level: ht.EnumName(li["level"]), Text: sval.String(li, "text"), Step: stepID(current)})
		case "task":
			te, _ := ht.Fields("TaskEvent", ev)
			task, feature := sval.String(te, "task"), sval.String(te, "feature")
			st := ht.EnumName(te["status"])
			tasks++
			id, stepName := "host", "Host setup"
			if feature != "" {
				id, stepName = "feature:"+feature, feature
				if label := labels[feature]; label != "" {
					stepName = label
				}
			}
			// A step is one feature's tasks, or the host's own. The host's
			// tasks after the features come back to the same host step.
			if current == nil || current.ID != id {
				if current != nil {
					endStep(ctx, run, current, current.State, current.Summary)
				}
				// The step began when its first task did.
				at := time.Now().UTC().Add(-time.Duration(sval.Uint(te, "durationMs")) * time.Millisecond)
				current = &rk.Step{ID: id, Name: stepName, State: rk.StepRunning, StartedAt: &at}
				_ = run.Step(ctx, *current)
			}
			level := rk.LogInfo
			if st == "failed" {
				level = rk.LogError
			}
			times = append(times, taskTime{name: task, ms: int64(sval.Uint(te, "durationMs"))})
			_ = run.Log(ctx, rk.LogLine{Level: level, Text: st + ": " + task, Step: current.ID,
				Fields: rk.Values{"task": task, "status": st, "ms": int64(sval.Uint(te, "durationMs"))}})
			if level == rk.LogError {
				// The step fails at its first failed task, with what the
				// task said.
				current.State = rk.StepFailed
				current.Summary = cut(task+" failed", 300)
				if said := oneLine(sval.String(te, "message")); said != "" {
					current.Summary = cut(task+": "+said, 300)
				}
				_ = run.Step(ctx, *current)
			}
			_ = run.Progress(ctx, rk.Progress{Done: tasks, Note: task})
		case "result":
			result, _ = ht.Fields("ApplyResult", ev)
		}
	}
	logSlowest(ctx, run, times)
	if err := cc.Wait(cctx); err != nil {
		return nil, hostError(x, err)
	}
	if err := <-sent; err != nil {
		return nil, hostError(x, err)
	}
	if result == nil {
		msg := x.Name + "'s rookeryd ended the apply without a result"
		if !connectDone {
			endStep(ctx, run, &connect, rk.StepFailed, oneLine(msg))
		}
		return nil, rk.Fail(13, "hosts.apply_ended", msg)
	}
	ok, _ := result["ok"].(bool)
	if current != nil {
		if ok {
			current.State, current.Summary = rk.StepSucceeded, ""
		} else if current.State != rk.StepFailed || current.Summary == "" {
			current.State = rk.StepFailed
			if current.Summary == "" {
				current.Summary = "the apply failed"
			}
		}
		endStep(ctx, run, current, current.State, current.Summary)
	}
	sum := fmt.Sprintf("%x", b.SHA256[:])
	if !check {
		if err := a.s.SetApplied(ctx, x.ID, profiles.Applied{Revision: rec.Revision, At: time.Now().UTC().Truncate(time.Millisecond),
			OK: ok, Job: job.ID, SHA256: sum}); err != nil {
			return nil, err
		}
	}
	out := rk.Values{"host": x.Name, "ok": ok, "check": check, "revision": int64(rec.Revision), "sha256": sum,
		"changed": int64(sval.Uint(result, "changed")), "failed": int64(sval.Uint(result, "failed")), "skipped": int64(sval.Uint(result, "skipped"))}
	if !ok {
		msg := x.Name + ": the apply failed"
		if current != nil && current.State == rk.StepFailed {
			// The name of the step and its cause lead, so a client's card
			// says what went wrong first.
			msg = current.Name + ": " + current.Summary
		} else if fv, okf := result["failure"]; okf && fv != nil {
			if ff, err := ht.Fields("Failure", fv); err == nil {
				msg = x.Name + ": " + sval.String(ff, "message")
			}
		}
		_ = run.Log(ctx, rk.LogLine{Level: rk.LogError, Text: msg})
		return nil, rk.Fail(9, "hosts.apply_failed", msg)
	}
	logf(ctx, run, rk.LogInfo, "%s %s: %d changed, %d skipped", x.Name, map[bool]string{true: "would change", false: "applied"}[check],
		out["changed"], out["skipped"])
	return out, nil
}

func logf(ctx context.Context, run rk.JobRun, level, format string, args ...any) {
	_ = run.Log(ctx, rk.LogLine{Level: level, Text: fmt.Sprintf(format, args...)})
}

// stepID names the step a line belongs to; "" before the first one.
func stepID(s *rk.Step) string {
	if s == nil {
		return ""
	}
	return s.ID
}

// endStep ends a step, succeeding one that never failed, and records it.
func endStep(ctx context.Context, run rk.JobRun, s *rk.Step, state rk.StepState, summary string) {
	if state == "" || state == rk.StepRunning || state == rk.StepPending {
		state = rk.StepSucceeded
	}
	s.State, s.Summary = state, summary
	at := time.Now().UTC()
	s.EndedAt = &at
	_ = run.Step(ctx, *s)
}

// oneLine is text as one line, for a summary.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// cut shortens s to at most n bytes, on a rune boundary.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func featureList(p provision.Profile) string {
	if len(p.Features) == 0 {
		return "no features"
	}
	return strings.Join(p.FeatureIDs(), ", ")
}

// hostError says what went wrong talking to a host, keeping its code.
func hostError(x rk.Host, err error) error {
	var se *session.Error
	if errors.As(err, &se) {
		switch se.Code {
		case status.NotFound, status.Unavailable:
			return rk.Fail(14, "hosts.offline", x.Name+"'s rookeryd is not connected: "+se.Message)
		case status.Cancelled:
			return err
		}
		return rk.Fail(uint64(se.Code), "", x.Name+": "+se.Message)
	}
	return err
}

// rollout is the roll-out job.
func (a *applier) rollout(ctx context.Context, run rk.JobRun) (rk.Value, error) {
	job := run.Job()
	var types []string
	if l, ok := job.Params["types"].([]any); ok {
		for _, t := range l {
			if s, ok := t.(string); ok {
				types = append(types, s)
			}
		}
	}
	var hosts []rk.Host
	if l, ok := job.Params["hosts"].([]any); ok && len(l) > 0 {
		for _, v := range l {
			id, err := hostParam(rk.Values{"host": v})
			if err != nil {
				return nil, err
			}
			x, err := a.d.State.Hosts().Get(ctx, id)
			if err != nil {
				return nil, err
			}
			hosts = append(hosts, x)
		}
	} else {
		q := rk.HostQuery{Limit: 1000}
		for {
			page, err := a.d.State.Hosts().List(ctx, q)
			if err != nil {
				return nil, err
			}
			hosts = append(hosts, page.Hosts...)
			if page.Next == "" {
				break
			}
			q.After = page.Next
		}
	}
	var todo []rk.Host
	for _, x := range hosts {
		rec, err := a.s.Current(ctx, x)
		if err != nil {
			return nil, err
		}
		if !rec.Profile.Applies() || len(types) > 0 && !contains(types, rec.Profile.Type) {
			logf(ctx, run, rk.LogInfo, "%s: skipped, a %s host", x.Name, rec.Profile.Type)
			continue
		}
		todo = append(todo, x)
	}
	batch := 1
	if b, ok := job.Params["batch"].(int64); ok && b > 0 {
		batch = int(b)
	}
	stop, _ := job.Params["stopOnFailure"].(bool)
	logf(ctx, run, rk.LogInfo, "applying %d hosts, %d at a time", len(todo), batch)
	var okN, failedN int64
	var failed []string
	for i := 0; i < len(todo); i += batch {
		end := min(i+batch, len(todo))
		var children []rk.Job
		for _, x := range todo[i:end] {
			parent := job.ID
			c, err := a.d.State.Jobs().Enqueue(ctx, rk.NewJob{Kind: ApplyKind, Subject: Resource(x.ID), CreatedBy: job.CreatedBy,
				MaxAttempts: 1, Parent: &parent, Params: rk.Values{"host": hex.EncodeToString(x.ID[:]), "check": false, "tags": []any{}}})
			if err != nil {
				return nil, err
			}
			children = append(children, c)
		}
		for k, c := range children {
			x := todo[i+k]
			done, err := a.wait(ctx, c.ID)
			if err != nil {
				return nil, err
			}
			if done.State == rk.JobSucceeded {
				okN++
				logf(ctx, run, rk.LogInfo, "%s: applied", x.Name)
			} else {
				failedN++
				failed = append(failed, x.Name)
				why := string(done.State)
				if done.Failure != nil {
					why = done.Failure.Message
				}
				logf(ctx, run, rk.LogError, "%s: %s", x.Name, why)
			}
			// The child's log says where its time went; a roll-out's own
			// log says it too, host by host.
			for _, line := range slowestLines(ctx, a.d.State.Jobs(), c.ID) {
				logf(ctx, run, rk.LogInfo, "%s: %s", x.Name, line)
			}
		}
		_ = run.Progress(ctx, rk.Progress{Done: uint64(end), Total: uint64(len(todo))})
		if stop && failedN > 0 {
			logf(ctx, run, rk.LogWarn, "stopping: %d hosts are not applied", len(todo)-end)
			break
		}
	}
	if failedN > 0 {
		return nil, rk.Fail(9, "hosts.rollout_failed", fmt.Sprintf("%d of %d hosts failed: %s", failedN, len(todo), strings.Join(failed, ", ")))
	}
	return rk.Values{"hosts": int64(len(todo)), "ok": okN, "failed": failedN}, nil
}

// taskTime is one task's time, as an apply's events report it.
type taskTime struct {
	name string
	ms   int64
}

// maxSlowest is how many of an apply's slowest tasks its log reports.
const maxSlowest = 15

// logSlowest writes the apply's slowest tasks to its job log, longest
// first, so the log says where its time went.
func logSlowest(ctx context.Context, run rk.JobRun, times []taskTime) {
	sort.SliceStable(times, func(i, j int) bool { return times[i].ms > times[j].ms })
	if len(times) > maxSlowest {
		times = times[:maxSlowest]
	}
	for _, t := range times {
		_ = run.Log(ctx, rk.LogLine{Level: rk.LogInfo, Text: fmt.Sprintf("slowest task: %s (%d ms)", t.name, t.ms)})
	}
}

// slowestLines reads a job's slowest-task lines, which its apply wrote at
// the end of its log.
func slowestLines(ctx context.Context, jobs rk.Jobs, id [16]byte) []string {
	var out []string
	var after uint64
	for {
		items, err := jobs.Log(ctx, id, after, 1000)
		if err != nil {
			return out
		}
		for _, it := range items {
			after = it.Seq
			if strings.HasPrefix(it.Text, "slowest task: ") {
				out = append(out, it.Text)
			}
		}
		if len(items) < 1000 {
			return out
		}
	}
}

// wait waits for a job to end.
func (a *applier) wait(ctx context.Context, id [16]byte) (rk.Job, error) {
	ctx, cancel := context.WithTimeout(ctx, ApplyTimeout+time.Minute)
	defer cancel()
	changed := a.d.State.Jobs().Changed(ctx, id)
	for {
		j, err := a.d.State.Jobs().Get(ctx, id)
		if err != nil {
			return j, err
		}
		if j.State.Done() {
			return j, nil
		}
		select {
		case <-ctx.Done():
			return j, ctx.Err()
		case <-changed:
		case <-time.After(5 * time.Second):
		}
	}
}

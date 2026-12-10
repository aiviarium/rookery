package hosts

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"sort"
	"time"

	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/facetcall"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/plugindef"
	"github.com/aiviarium/rookery/rookery/profiles"
	"github.com/aiviarium/rookery/rookery/rk"
)

// ActionKind runs one applied feature action that declares a job.
const ActionKind = "hosts.action"

// ActionTimeout bounds one action job.
const ActionTimeout = time.Hour

// runAction is Hosts.runAction: an action job for an applied feature.
func (h *hostsFacet) runAction(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	r, err := h.t.Fields("ActionRun", in)
	if err != nil {
		return nil, err
	}
	id, ok := r["host"].(value.UUID)
	if !ok {
		return nil, h.t.Invalid([]string{"host"}, "a host id is a UUID")
	}
	plugin, feature, action := sval.String(r, "plugin"), sval.String(r, "feature"), sval.String(r, "action")
	x, err := h.d.State.Hosts().Get(ctx, id)
	if errors.Is(err, rk.ErrNotFound) {
		return nil, h.t.NotFound("host", hex.EncodeToString(id[:]))
	}
	if err != nil {
		return nil, err
	}
	wanted := plugin + "/" + feature
	rec, err := profiles.Store{P: h.d.State}.Current(ctx, x)
	if err != nil {
		return nil, err
	}
	applied := false
	for _, u := range rec.Profile.Features {
		if u.Feature == wanted {
			applied = true
			break
		}
	}
	if !applied {
		return nil, h.t.Invalid([]string{"feature"}, x.Name+" has not got the feature "+wanted)
	}
	cat, _, err := h.d.Catalogue(ctx)
	if err != nil {
		return nil, err
	}
	f, ok := cat.Feature(wanted)
	if !ok {
		return nil, h.t.Invalid([]string{"feature"}, "there is no feature "+wanted)
	}
	m, _, err := facetcall.MethodOf(f.Facet, action)
	if err != nil {
		return nil, h.t.Invalid([]string{"action"}, err.Error())
	}
	v, ok := plugindef.Annotation(m.Annotations, "rookery.job")
	job, _ := v.(bool)
	if !ok || !job {
		return nil, h.t.Invalid([]string{"action"}, action+" does not run as a job")
	}
	c := h.d.Caller(ctx, call)
	held := h.level(ctx, x, c)
	if held < methodLevel(m) {
		return nil, &session.Error{Code: status.PermissionDenied, Message: "running " + action + " on " + x.Name + " needs " + methodLevel(m).String() + " on it"}
	}
	args := sval.StringMap(r["args"])
	if _, err := facetcall.InputOf(f.Facet, m, argsWords(args)); err != nil {
		return nil, h.t.Invalid([]string{"args"}, err.Error())
	}
	j, err := h.d.State.Jobs().Enqueue(ctx, rk.NewJob{Kind: ActionKind, Subject: Resource(x.ID), CreatedBy: c.Principal, MaxAttempts: 1,
		Params: rk.Values{"host": hex.EncodeToString(x.ID[:]), "plugin": plugin, "feature": feature, "action": action, "args": argsValues(args), "level": held.String()}})
	if err != nil {
		return nil, err
	}
	return h.jobRef(j), nil
}

// methodLevel is the level an action method needs.
func methodLevel(m *schema.Method) rk.Level {
	if plugindef.AnnotationText(m.Annotations, "sparrow.level") == "manage" {
		return rk.LevelManage
	}
	return rk.LevelUse
}

// argsWords are an action's arguments as the NAME=VALUE words its input
// reader takes, in a steady order.
func argsWords(args map[string]string) []string {
	keys := make([]string, 0, len(args))
	for k := range args {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	words := make([]string, 0, len(keys))
	for _, k := range keys {
		words = append(words, k+"="+args[k])
	}
	return words
}

// argsValues are an action's arguments as a job carries them.
func argsValues(args map[string]string) rk.Values {
	m := make(rk.Values, len(args))
	for k, v := range args {
		m[k] = v
	}
	return m
}

// action is the action job: it finds the applied feature's facet at the
// hub, calls the action's method, and logs what it streams.
func (a *applier) action(ctx context.Context, run rk.JobRun) (rk.Value, error) {
	job := run.Job()
	id, err := hostParam(job.Params)
	if err != nil {
		return nil, err
	}
	x, err := a.d.State.Hosts().Get(ctx, id)
	if err != nil {
		return nil, err
	}
	plugin, _ := job.Params["plugin"].(string)
	feature, _ := job.Params["feature"].(string)
	name, _ := job.Params["action"].(string)
	args := map[string]string{}
	if m, ok := job.Params["args"].(map[string]any); ok {
		for k, v := range m {
			if s, ok := v.(string); ok {
				args[k] = s
			}
		}
	}
	wanted := plugin + "/" + feature
	n, err := a.d.HubNode()
	if err != nil {
		return nil, err
	}
	f, err := facetcall.PeerFeatureFacet(n, NodeID(x.ID), wanted, x.Name+" publishes no applied feature "+wanted)
	if err != nil {
		return nil, err
	}
	m, svc, err := facetcall.MethodOf(f, name)
	if err != nil {
		return nil, rk.Fail(3, "hosts.action", err.Error())
	}
	// The facet is the one the host applied, which may differ from the
	// catalogue's definition the caller was checked against at enqueue:
	// the caller's level travels with the job so the applied method's own
	// level is enforced here too.
	held := rk.LevelNone
	if s, ok := job.Params["level"].(string); ok {
		held, _ = rk.ParseLevel(s)
	}
	if held < methodLevel(m) {
		return nil, &session.Error{Code: status.PermissionDenied, Message: "running " + name + " on " + x.Name + " needs " + methodLevel(m).String() + " on it"}
	}
	in, err := facetcall.InputOf(f, m, argsWords(args))
	if err != nil {
		return nil, rk.Fail(3, "hosts.action", err.Error())
	}
	cctx, cancel := context.WithTimeout(ctx, ActionTimeout)
	defer cancel()
	cc, err := n.Open(cctx, f.Name, svc+"."+m.Name, in, nil)
	if err != nil {
		return nil, hostError(x, err)
	}
	for {
		v, err := cc.Recv(cctx)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, hostError(x, err)
		}
		line, _ := sval.ToPlain(f, *m.Output.Elem, v).(string)
		_ = run.Log(ctx, rk.LogLine{Level: rk.LogInfo, Text: line})
	}
	if err := cc.Wait(cctx); err != nil {
		return nil, hostError(x, err)
	}
	return rk.Values{"host": x.Name, "action": wanted + "." + name}, nil
}

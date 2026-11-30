package services

import (
	"context"
	"encoding/hex"
	"sort"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/platform/api"
)

// Volumes are the hosts' engines' own: Rookery asks the host each time
// and keeps only what the engine cannot hold, whether to keep a volume
// when a service is removed and the owner it was made for.

// volumeHost finds a host and holds the caller to a level on it, then
// dials it.
func (f *servicesFacet) volumeHost(ctx context.Context, call *session.ServerCall, v any, need api.Level) (*hostConn, error) {
	id, ok := v.(value.UUID)
	if !ok {
		return nil, f.t.Invalid([]string{"host"}, "a host id is a UUID")
	}
	h, err := f.hostOf(ctx, id)
	if err != nil {
		return nil, err
	}
	c := f.d.Caller(ctx, call)
	if l := max(f.facetLevel(c), f.hostLevel(ctx, c, h.ID)); l < need {
		if l < api.LevelView {
			return nil, f.t.NotFound("host", hex.EncodeToString(id[:]))
		}
		return nil, f.denied("host://"+hex.EncodeToString(h.ID[:]), h.Name, need)
	}
	hc, err := dial(ctx, f.d, h)
	if err != nil {
		return nil, f.wire(err)
	}
	return hc, nil
}

// hostVolume is a host's DockerVolume, read.
type hostVolume struct {
	name, driver, mountpoint string
	labels                   map[string]string
	size                     *uint64
	created                  any
	containers               []any
}

func readVolume(hc *hostConn, v any) (hostVolume, error) {
	m, err := hc.t.Fields("DockerVolume", v)
	if err != nil {
		return hostVolume{}, err
	}
	hv := hostVolume{name: sval.String(m, "name"), driver: sval.String(m, "driver"), labels: sval.StringMap(m["labels"]),
		containers: sval.List(m, "containers"), created: m["createdAt"]}
	if s, ok := m["sizeBytes"].(uint64); ok {
		hv.size = &s
	}
	return hv, nil
}

func (f *servicesFacet) volumeOut(host [16]byte, v hostVolume, rec *VolumeRecord, used [][16]byte) value.Struct {
	labels := map[string]any{}
	for k, x := range v.labels {
		labels[k] = x
	}
	svcs := []any{}
	for _, id := range used {
		svcs = append(svcs, value.UUID(id))
	}
	containers := v.containers
	if containers == nil {
		containers = []any{}
	}
	m := map[string]any{"host": value.UUID(host), "name": v.name, "driver": v.driver, "labels": labels,
		"managed": v.labels[VolumeLabel] != "", "services": svcs, "containers": containers, "keep": rec == nil || rec.Keep}
	if v.size != nil {
		m["sizeBytes"] = *v.size
	}
	if v.created != nil {
		m["createdAt"] = v.created
	}
	if rec != nil && rec.Owner != "" {
		m["owner"] = rec.Owner
	}
	return f.t.MustStruct("Volume", m)
}

func (f *servicesFacet) volumeList(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	q, err := f.t.Fields("VolumeQuery", in)
	if err != nil {
		return nil, err
	}
	hc, err := f.volumeHost(ctx, call, q["host"], api.LevelUse)
	if err != nil {
		return nil, err
	}
	all, _ := q["all"].(bool)
	sizes, _ := q["sizes"].(bool)
	vs, err := f.hostVolumes(ctx, hc, all, sizes)
	if err != nil {
		return nil, f.wire(err)
	}
	recs, used, err := f.volumeState(ctx, hc.host.ID)
	if err != nil {
		return nil, err
	}
	out := []any{}
	for _, v := range vs {
		var rec *VolumeRecord
		if r, ok := recs[v.name]; ok {
			rec = &r
		}
		out = append(out, f.volumeOut(hc.host.ID, v, rec, used[v.name]))
	}
	return out, nil
}

func (f *servicesFacet) hostVolumes(ctx context.Context, hc *hostConn, all, sizes bool) ([]hostVolume, error) {
	res, err := hc.call(ctx, "Docker.volumes", hc.t.MustStruct("VolumeQuery", map[string]any{"all": all, "sizes": sizes}))
	if err != nil {
		return nil, err
	}
	l, _ := res.([]any)
	var out []hostVolume
	for _, v := range l {
		hv, err := readVolume(hc, v)
		if err != nil {
			return nil, err
		}
		out = append(out, hv)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out, nil
}

// volumeState is what Rookery keeps of a host's volumes, and which
// services' deployed revisions mount each.
func (f *servicesFacet) volumeState(ctx context.Context, host [16]byte) (map[string]VolumeRecord, map[string][][16]byte, error) {
	recs, err := f.s.Volumes(ctx, host)
	if err != nil {
		return nil, nil, err
	}
	used, err := mountedBy(ctx, f.s, host)
	return recs, used, err
}

func (f *servicesFacet) oneVolume(ctx context.Context, hc *hostConn, name string) (value.Struct, error) {
	res, err := hc.call(ctx, "Docker.volume", name)
	if isNotFound(err) {
		return nil, f.t.NotFound("volume", hc.host.Name+" "+name)
	}
	if err != nil {
		return nil, f.wire(err)
	}
	v, err := readVolume(hc, res)
	if err != nil {
		return nil, err
	}
	recs, used, err := f.volumeState(ctx, hc.host.ID)
	if err != nil {
		return nil, err
	}
	var rec *VolumeRecord
	if r, ok := recs[name]; ok {
		rec = &r
	}
	return f.volumeOut(hc.host.ID, v, rec, used[name]), nil
}

func (f *servicesFacet) volumeGet(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	m, err := f.t.Fields("VolumeRef", in)
	if err != nil {
		return nil, err
	}
	hc, err := f.volumeHost(ctx, call, m["host"], api.LevelUse)
	if err != nil {
		return nil, err
	}
	return f.oneVolume(ctx, hc, sval.String(m, "name"))
}

func (f *servicesFacet) volumeCreate(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	m, err := f.t.Fields("CreateVolume", in)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(sval.String(m, "name"))
	if !ValidVolumeName(name) {
		return nil, f.t.Invalid([]string{"name"}, "a volume's name is letters, digits, _, . and -, starting with a letter or digit")
	}
	owner := sval.String(m, "owner")
	if owner != "" && !ValidOwner(owner) {
		return nil, f.t.Invalid([]string{"owner"}, "an owner is uid:gid, such as 1000:1000")
	}
	hc, err := f.volumeHost(ctx, call, m["host"], api.LevelManage)
	if err != nil {
		return nil, err
	}
	if err := hc.ready(ctx); err != nil {
		return nil, f.wire(err)
	}
	labels := map[string]any{}
	for k, v := range sval.StringMap(m["labels"]) {
		labels[k] = v
	}
	vc := map[string]any{"name": name, "labels": labels}
	if owner != "" {
		vc["owner"] = owner
	}
	if _, err := hc.call(ctx, "Docker.createVolume", hc.t.MustStruct("VolumeCreate", vc)); err != nil {
		var fe *api.FailureError
		if asFailure(err, &fe) && fe.Failure.Code == uint64(status.AlreadyExists) {
			return nil, &session.Error{Code: status.AlreadyExists, Message: hc.host.Name + " has a volume " + name}
		}
		return nil, f.wire(err)
	}
	keep := true
	if k, ok := m["keep"].(bool); ok {
		keep = k
	}
	if err := f.s.PutVolume(ctx, VolumeRecord{Host: hc.host.ID, Name: name, Keep: keep, Owner: owner, CreatedAt: time.Now().UTC().Truncate(time.Millisecond)}); err != nil {
		return nil, err
	}
	return f.oneVolume(ctx, hc, name)
}

func (f *servicesFacet) volumeUpdate(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	m, err := f.t.Fields("VolumeUpdate", in)
	if err != nil {
		return nil, err
	}
	hc, err := f.volumeHost(ctx, call, m["host"], api.LevelManage)
	if err != nil {
		return nil, err
	}
	name := sval.String(m, "name")
	if _, err := f.oneVolume(ctx, hc, name); err != nil {
		return nil, err
	}
	rec, err := f.s.Volume(ctx, hc.host.ID, name)
	if err != nil {
		return nil, err
	}
	if rec == nil {
		rec = &VolumeRecord{Host: hc.host.ID, Name: name, Keep: true, CreatedAt: time.Now().UTC().Truncate(time.Millisecond)}
	}
	if k, ok := m["keep"].(bool); ok {
		rec.Keep = k
	}
	if err := f.s.PutVolume(ctx, *rec); err != nil {
		return nil, err
	}
	return f.oneVolume(ctx, hc, name)
}

func (f *servicesFacet) volumeRemove(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	m, err := f.t.Fields("VolumeRef", in)
	if err != nil {
		return nil, err
	}
	hc, err := f.volumeHost(ctx, call, m["host"], api.LevelManage)
	if err != nil {
		return nil, err
	}
	name := sval.String(m, "name")
	used, err := mountedBy(ctx, f.s, hc.host.ID)
	if err != nil {
		return nil, err
	}
	if ids := used[name]; len(ids) > 0 {
		names := f.serviceNames(ctx, ids)
		msg := "the volume " + name + " is mounted by " + strings.Join(names, ", ")
		return nil, f.precondition(status.FailedPrecondition, "services.volume_in_use", msg, "remove the mount from those services and deploy them")
	}
	if _, err := hc.call(ctx, "Docker.removeVolume", name); err != nil {
		if isNotFound(err) {
			return nil, f.t.NotFound("volume", hc.host.Name+" "+name)
		}
		return nil, f.wire(err)
	}
	if err := f.s.ForgetVolume(ctx, hc.host.ID, name); err != nil {
		return nil, err
	}
	_, _ = f.d.Platform.Audit().Record(ctx, api.AuditEntry{Actor: f.d.Caller(ctx, call).Principal, Action: "services.volume_remove",
		Subject: "host://" + hex.EncodeToString(hc.host.ID[:]), Details: api.Values{"volume": name}})
	return nil, nil
}

func (f *servicesFacet) serviceNames(ctx context.Context, ids [][16]byte) []string {
	var out []string
	for _, id := range ids {
		if r, err := f.s.Get(ctx, id); err == nil {
			out = append(out, r.Name)
		} else {
			out = append(out, hex.EncodeToString(id[:]))
		}
	}
	return out
}

func (f *servicesFacet) volumePrune(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	m, err := f.t.Fields("PruneVolumes", in)
	if err != nil {
		return nil, err
	}
	hc, err := f.volumeHost(ctx, call, m["host"], api.LevelManage)
	if err != nil {
		return nil, err
	}
	dry, _ := m["dryRun"].(bool)
	vs, err := f.hostVolumes(ctx, hc, false, false)
	if err != nil {
		return nil, f.wire(err)
	}
	used, err := mountedBy(ctx, f.s, hc.host.ID)
	if err != nil {
		return nil, err
	}
	out := []any{}
	for _, v := range vs {
		if v.labels[VolumeLabel] == "" || len(v.containers) > 0 || len(used[v.name]) > 0 {
			continue
		}
		if !dry {
			if _, err := hc.call(ctx, "Docker.removeVolume", v.name); err != nil && !isNotFound(err) {
				return nil, f.wire(err)
			}
			if err := f.s.ForgetVolume(ctx, hc.host.ID, v.name); err != nil {
				return nil, err
			}
		}
		out = append(out, v.name)
	}
	if !dry && len(out) > 0 {
		_, _ = f.d.Platform.Audit().Record(ctx, api.AuditEntry{Actor: f.d.Caller(ctx, call).Principal, Action: "services.volume_prune",
			Subject: "host://" + hex.EncodeToString(hc.host.ID[:]), Details: api.Values{"volumes": out}})
	}
	return out, nil
}

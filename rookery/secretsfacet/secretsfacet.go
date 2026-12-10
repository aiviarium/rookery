// Package secretsfacet is the facet rookery.secrets (interface
// rookery.secrets@1): the global secrets of namespaces, such as a
// service's or a plugin's. A namespace's owner (a plugin, node:<id>) and
// administrators hold them; Rookery's own namespace is served to no one
// but Rookery itself and the local socket. Rookery keeps no personal
// secrets, so a person's own are refused.
package secretsfacet

import (
	"context"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/rk"
)

// Name is the facet's name.
const Name = "rookery.secrets"

// Module is the facet as rookery serve publishes it.
var Module = facet.Module{Name: Name, Build: Build}

type secretsFacet struct{ facet.Base }

// Build makes the facet.
func Build(d facet.Deps) (*node.Facet, error) {
	f := &secretsFacet{facet.NewBase(d, interfaces.Secrets, Name)}
	return f.Bind(map[string]facet.Handler{
		"Secrets.list":   f.list,
		"Secrets.get":    f.get,
		"Secrets.set":    f.set,
		"Secrets.delete": f.delete,
		"Secrets.rename": f.rename,
	})
}

func rookerySecrets() error {
	return session.Errorf(status.PermissionDenied, "the secrets of namespace %s are Rookery's own and not served", rk.RookeryNamespace)
}

func noPersonal() error {
	return facet.Invalid("Rookery keeps no personal secrets")
}

func secretResource(k rk.SecretKey) string { return "secret://" + k.Namespace + "/" + k.Name }

// key reads a SecretKey and checks the caller may use it.
func (f *secretsFacet) key(c facet.Caller, v any) (rk.SecretKey, error) {
	in, err := f.T.Fields("SecretKey", v)
	if err != nil {
		return rk.SecretKey{}, err
	}
	k := rk.SecretKey{Namespace: sval.String(in, "namespace"), Name: sval.String(in, "name")}
	if k.Namespace == "" {
		return k, facet.Invalid("a secret has a namespace")
	}
	if k.Namespace == rk.RookeryNamespace && !c.Trusted() {
		return k, rookerySecrets()
	}
	if err := c.PluginNamespace(k.Namespace); err != nil {
		return k, err
	}
	switch f.T.EnumName(in["scope"]) {
	case "global":
		if !c.OwnsNamespace(k.Namespace) {
			return k, session.Errorf(status.PermissionDenied, "the global secrets of %s are %s's and an administrator's", k.Namespace, k.Namespace)
		}
	case "user":
		return k, noPersonal()
	default:
		return k, facet.Invalid("a secret's scope is global or user")
	}
	return k, nil
}

func (f *secretsFacet) keyOut(k rk.SecretKey) value.Struct {
	return f.Struct("SecretKey", map[string]any{"namespace": k.Namespace, "name": k.Name, "scope": f.T.Enum("SecretScope.global")})
}

func (f *secretsFacet) list(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
	in, err := f.Input(call, "SecretQuery")
	if err != nil {
		return nil, err
	}
	q := rk.SecretQuery{Namespace: sval.String(in, "namespace")}
	if q.Namespace == rk.RookeryNamespace && !c.Trusted() {
		return nil, rookerySecrets()
	}
	if c.Plugin != "" {
		q.Namespace = c.Plugin
	}
	if f.T.EnumName(in["scope"]) == "user" {
		return nil, noPersonal()
	}
	q.Owners = []string{""}
	infos, err := f.D.State.Secrets().List(ctx, q)
	if err != nil {
		return nil, err
	}
	out := []any{}
	for _, i := range infos {
		// Only of namespaces the caller owns; Rookery's to Rookery alone.
		if i.Key.Namespace == rk.RookeryNamespace && !c.Trusted() || !c.OwnsNamespace(i.Key.Namespace) {
			continue
		}
		out = append(out, f.Struct("SecretInfo", map[string]any{"key": f.keyOut(i.Key), "updatedAt": i.UpdatedAt, "updatedBy": i.UpdatedBy}))
	}
	return out, nil
}

func (f *secretsFacet) get(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	k, err := f.key(c, in)
	if err != nil {
		return nil, err
	}
	return f.D.State.Secrets().Get(ctx, k)
}

func (f *secretsFacet) set(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
	in, err := f.Input(call, "SetSecret")
	if err != nil {
		return nil, err
	}
	k, err := f.key(c, in["key"])
	if err != nil {
		return nil, err
	}
	v, _ := in["value"].([]byte)
	err = f.D.State.Secrets().Set(ctx, k, v, c.By())
	f.Audit(ctx, c, "secret.set", secretResource(k), rk.Values{"scope": "global"}, err)
	return nil, err
}

func (f *secretsFacet) delete(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	k, err := f.key(c, in)
	if err != nil {
		return nil, err
	}
	gone, err := f.D.State.Secrets().Delete(ctx, k)
	if gone || err != nil {
		f.Audit(ctx, c, "secret.delete", secretResource(k), rk.Values{"scope": "global"}, err)
	}
	return nil, err
}

func (f *secretsFacet) rename(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
	in, err := f.Input(call, "RenameSecret")
	if err != nil {
		return nil, err
	}
	k, err := f.key(c, in["key"])
	if err != nil {
		return nil, err
	}
	name := sval.String(in, "name")
	err = f.D.State.Secrets().Rename(ctx, k, name, c.By())
	f.Audit(ctx, c, "secret.rename", secretResource(rk.SecretKey{Namespace: k.Namespace, Name: name}), rk.Values{"from": k.Name}, err)
	return nil, err
}

package documents

import (
	"context"
	"errors"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/platform/internal/codes"
	"github.com/aiviarium/rookery/rookery/platform/internal/ids"
)

// TableName is the facet Go serves the replica on its pipe session.
const TableName = "magpie.doctable" // as the replica's bundle names it, until it goes

// TableFacet is rookery.doctable, for the replica's pipe session
// only (never the hub): it gives the replica a document's state and keeps
// what it stores. Documents are named by their 32 hex digits.
//
//	load(doc) -> Loaded               the state and the updates after it
//	store(Store) -> unit              a whole state, with its index
//	saveVersion(SaveVersion) -> unit  a version the replica saves by itself
//	lastVersionAt(doc) -> uint        when the newest version was saved, Unix ms, 0 for none
//
// It is built anew for each session, as facets are.
func (d *Documents) TableFacet() (*node.Facet, error) {
	b := node.NewFacet(TableName, "1.0.0")
	loaded := b.Struct("Loaded", node.Field("state", node.Bytes), node.Field("pending", node.List(node.Bytes)))
	index := b.Struct("Index", node.Field("title", node.String), node.Field("text", node.String),
		node.Field("mentions", node.List(node.String)))
	store := b.Struct("Store", node.Field("doc", node.String), node.Field("state", node.Bytes), node.Field("by", node.String),
		node.OptionalField("index", index))
	versionIn := b.Struct("SaveVersion", node.Field("doc", node.String), node.Field("kind", node.String), node.Field("name", node.String),
		node.Field("state", node.Bytes), node.Field("by", node.String))
	svc := b.Service("Table")
	svc.Method("load", node.String, loaded, d.tableLoad)
	svc.Method("store", store, node.Unit, d.tableStore)
	svc.Method("saveVersion", versionIn, node.Unit, d.tableSaveVersion)
	svc.Method("lastVersionAt", node.String, node.Uint, d.tableLastVersion, node.Idempotent())
	return b.Build()
}

func tableErr(err error) error {
	if err == nil {
		return nil
	}
	var se *session.Error
	if errors.As(err, &se) {
		return se
	}
	return &session.Error{Code: codes.Of(err), Message: err.Error()}
}

func docID(v any) ([16]byte, error) {
	s, _ := v.(string)
	id, ok := ids.Parse(s)
	if !ok {
		return id, session.Errorf(status.InvalidArgument, "%q is not a document id", s)
	}
	return id, nil
}

func structIn(call *session.ServerCall, n int) (value.Struct, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	s, ok := in.(value.Struct)
	if !ok || len(s) < n {
		return nil, session.Errorf(status.InvalidArgument, "want a struct of %d fields", n)
	}
	return s, nil
}

func (d *Documents) tableLoad(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	id, err := docID(in)
	if err != nil {
		return nil, err
	}
	state, pending, err := d.LoadState(ctx, id)
	if err != nil {
		return nil, tableErr(err)
	}
	list := make([]any, len(pending))
	for i, b := range pending {
		list[i] = b
	}
	return value.Struct{0: state, 1: list}, nil
}

func (d *Documents) tableStore(ctx context.Context, call *session.ServerCall) (any, error) {
	s, err := structIn(call, 3)
	if err != nil {
		return nil, err
	}
	id, err := docID(s[0])
	if err != nil {
		return nil, err
	}
	state, _ := s[1].([]byte)
	by, _ := s[2].(string)
	var ix *Index
	if len(s) > 3 {
		if m, ok := s[3].(value.Struct); ok {
			x := Index{}
			x.Title, _ = m[0].(string)
			x.Text, _ = m[1].(string)
			if l, ok := m[2].([]any); ok {
				for _, e := range l {
					if u, ok := e.(string); ok {
						x.Mentions = append(x.Mentions, u)
					}
				}
			}
			ix = &x
		}
	}
	return nil, tableErr(d.StoreState(ctx, id, state, by, ix))
}

func (d *Documents) tableSaveVersion(ctx context.Context, call *session.ServerCall) (any, error) {
	s, err := structIn(call, 5)
	if err != nil {
		return nil, err
	}
	id, err := docID(s[0])
	if err != nil {
		return nil, err
	}
	kind, _ := s[1].(string)
	name, _ := s[2].(string)
	state, _ := s[3].([]byte)
	by, _ := s[4].(string)
	if kind == VersionNamed {
		return nil, session.Errorf(status.InvalidArgument, "the replica saves auto and restore versions only")
	}
	_, err = d.AddVersion(ctx, id, kind, name, state, by)
	return nil, tableErr(err)
}

func (d *Documents) tableLastVersion(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	id, err := docID(in)
	if err != nil {
		return nil, err
	}
	at, err := d.LastVersionAt(ctx, id)
	if err != nil {
		return nil, tableErr(err)
	}
	if at.IsZero() {
		return uint64(0), nil
	}
	return uint64(at.UnixMilli()), nil
}

package documents

import (
	"strings"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/data"
	"github.com/aiviarium/rookery/rookery/platform/internal/ids"
)

// App is the namespace of the documents app's collections.
const App = "documents"

// Ref names one of the app's collections.
func Ref(name string) data.Ref { return data.Ref{Namespace: App, Name: name} }

var (
	documentsRef = Ref("documents")
	versionsRef  = Ref("versions")
)

// actor is the platform's own work. The collections are admin, which a trusted
// actor may write; the facet checks who may do what.
var actor = api.System

// Limits.
const (
	// MaxText is the most bytes of text a call carries as text, that a text
	// is read as, and that texts are derived from.
	MaxText = 1 << 20
	// MaxPreview is the most bytes of a preview.
	MaxPreview = 4 << 10
	// MaxMetadata is the most bytes of a document's metadata, encoded.
	MaxMetadata = 64 << 10
)

// Declarations are the collections of the documents app. A document and a
// version each hold their content as blobs of their own, with the fields
// that say what they hold.
var Declarations = mustDeclarations(`{"collections": [
  {"name": "documents", "scope": "global", "access": {"admin": true},
   "indexes": [["parent"], ["space"]],
   "fields": [
    {"name": "space", "type": "text"},
    {"name": "parent", "type": "text", "required": true},
    {"name": "title", "type": "text", "maxLength": 4096},
    {"name": "contentTitle", "type": "text"},
    {"name": "mediaType", "type": "text"},
    {"name": "size", "type": "integer"},
    {"name": "sha256", "type": "bytes", "maxBytes": 32},
    {"name": "contentBlob", "type": "blob"},
    {"name": "canReadText", "type": "boolean"},
    {"name": "preview", "type": "text", "maxLength": 4096},
    {"name": "searchBlob", "type": "blob"},
    {"name": "searchSize", "type": "integer"},
    {"name": "metadata", "type": "json"},
    {"name": "mentions", "type": "json"},
    {"name": "rank", "type": "order", "group": "parent"},
    {"name": "revision", "type": "integer"},
    {"name": "indexedAt", "type": "datetime"},
    {"name": "madeBy", "type": "text"},
    {"name": "editedBy", "type": "text"}]},
  {"name": "versions", "scope": "global", "access": {"admin": true},
   "fields": [
    {"name": "document", "type": "ref", "collection": "documents", "to": "document", "onDelete": "cascade", "required": true},
    {"name": "kind", "type": "enum", "values": ["named", "restore"]},
    {"name": "name", "type": "text"},
    {"name": "contentTitle", "type": "text"},
    {"name": "mediaType", "type": "text"},
    {"name": "size", "type": "integer"},
    {"name": "sha256", "type": "bytes", "maxBytes": 32},
    {"name": "contentBlob", "type": "blob"},
    {"name": "canReadText", "type": "boolean"},
    {"name": "preview", "type": "text", "maxLength": 4096},
    {"name": "searchBlob", "type": "blob"},
    {"name": "searchSize", "type": "integer"},
    {"name": "mentions", "type": "json"},
    {"name": "madeBy", "type": "text"}]}
]}`)

func mustDeclarations(s string) data.Declarations {
	d, err := data.ParseDeclarations([]byte(s))
	if err != nil {
		panic("documents: " + err.Error())
	}
	return d
}

// documentOf is a stored document row.
func documentOf(r data.Row) Document {
	doc := Document{ID: r.ID, CreatedAt: r.CreatedAt, CreatedBy: r.CreatedBy, UpdatedAt: r.CreatedAt, UpdatedBy: r.UpdatedBy}
	if s := str(r.Values["madeBy"]); s != "" {
		doc.CreatedBy = s
	}
	if s := str(r.Values["editedBy"]); s != "" {
		doc.UpdatedBy = s
	}
	doc.Parent = str(r.Values["parent"])
	if s := str(r.Values["space"]); s != "" {
		if id, ok := ids.Parse(s); ok {
			doc.Space = &id
		}
	}
	doc.Title = str(r.Values["title"])
	if doc.Title == "" {
		if t := str(r.Values["contentTitle"]); t != "" {
			doc.Title = t
		} else {
			doc.Title = "Untitled"
		}
	}
	doc.Rank = str(r.Values["rank"])
	doc.Revision = revisionOf(r)
	doc.MediaType = str(r.Values["mediaType"])
	doc.text, doc.textKnown = r.Values["canReadText"].(bool)
	doc.Size = uintOf(r.Values["size"])
	doc.SHA256, _ = r.Values["sha256"].([]byte)
	doc.Preview = str(r.Values["preview"])
	doc.SearchSize = uintOf(r.Values["searchSize"])
	doc.Metadata, _ = r.Values["metadata"].(api.Values)
	if doc.Metadata == nil {
		doc.Metadata = api.Values{}
	}
	if r.UpdatedAt != nil {
		doc.UpdatedAt = *r.UpdatedAt
	}
	return doc
}

// versionOf is a stored version row.
func versionOf(r data.Row) Version {
	v := Version{ID: r.ID, Kind: str(r.Values["kind"]), Name: str(r.Values["name"]),
		CreatedAt: r.CreatedAt, CreatedBy: r.CreatedBy, MediaType: str(r.Values["mediaType"]),
		Size: uintOf(r.Values["size"]), Preview: str(r.Values["preview"])}
	if s := str(r.Values["madeBy"]); s != "" {
		v.CreatedBy = s
	}
	if id, ok := documentID(r.Values["document"]); ok {
		v.Document = id
	}
	return v
}

// documentID reads a document://<hex> reference.
func documentID(v any) ([16]byte, bool) {
	s := str(v)
	rest, ok := strings.CutPrefix(s, Scheme+"://")
	if !ok {
		return [16]byte{}, false
	}
	return ids.Parse(rest)
}

// blobID reads a blob field.
func blobID(v any) ([16]byte, bool) { return ids.Parse(str(v)) }

func str(v any) string {
	s, _ := v.(string)
	return s
}

// uintOf reads an integer field.
func uintOf(v any) uint64 {
	switch n := v.(type) {
	case int64:
		return uint64(max(n, 0))
	case float64:
		return uint64(max(n, 0))
	}
	return 0
}

// revisionOf is the revision of a document's content: 1 for its first.
func revisionOf(r data.Row) uint64 { return uintOf(r.Values["revision"]) }

func listOf(v any) []any {
	l, _ := v.([]any)
	return l
}

// mentionsValue is a mentions list as the JSON field stores it.
func mentionsValue(list []string) []any {
	out := make([]any, len(list))
	for i, s := range list {
		out[i] = s
	}
	return out
}

// mentionsOf reads a mentions JSON field.
func mentionsOf(v any) []string {
	out := []string{}
	for _, e := range listOf(v) {
		if s, ok := e.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func spaceValue(space *[16]byte) any {
	if space == nil {
		return nil
	}
	return ids.Hex(*space)
}

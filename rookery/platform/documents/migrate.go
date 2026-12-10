package documents

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/data"
)

// legacy are the fields that held content in a row before it became blobs.
var legacy = mustDeclarations(`{"collections": [
  {"name": "documents", "fields": [
    {"name": "content", "type": "longtext", "maxLength": 1048576},
    {"name": "searchText", "type": "longtext", "maxLength": 1048576}]},
  {"name": "versions", "fields": [
    {"name": "content", "type": "longtext", "maxLength": 1048576}]}
]}`)

// install declares the collections. A store that still has the legacy fields
// refuses that, as a declaration cannot drop a field, so the content in them
// is moved first (row_content_moved).
func (d *Documents) install(ctx context.Context) error {
	err := d.data.Install(ctx, App, Declarations)
	var se *data.SchemaError
	if !errors.As(err, &se) {
		return err
	}
	return d.moveContent(ctx, se)
}

// moveContent moves the content of the rows that se says still hold it into
// blobs as Markdown, with its texts derived, and then drops the fields. It
// declares them once more, with the new fields beside them, to read them. A
// row the move reached already has its blob, so what a crash left half done
// goes on from there, and one that changed meanwhile is left to the move that
// changed it. A difference of any other kind is returned as it is.
func (d *Documents) moveContent(ctx context.Context, se *data.SchemaError) error {
	decl := Declarations
	decl.Collections = append([]data.CollectionDef(nil), decl.Collections...)
	var steps []data.Step
	moving := map[string]bool{}
	for _, diff := range se.Differences {
		f := legacyField(diff.Collection, diff.Field)
		if f == nil {
			return se
		}
		for i := range decl.Collections {
			if c := &decl.Collections[i]; c.Name == diff.Collection {
				c.Fields = append(append([]data.FieldDef(nil), c.Fields...), *f)
			}
		}
		moving[diff.Collection] = moving[diff.Collection] || diff.Field == "content"
		steps = append(steps, data.Step{Op: "dropField", Collection: diff.Collection, Field: diff.Field})
	}
	if err := d.data.Install(ctx, App, decl); err != nil {
		return err
	}
	for coll := range moving {
		err := d.each(ctx, data.Query{Collection: Ref(coll)}, func(r data.Row) error {
			if _, ok := blobID(r.Values["contentBlob"]); ok {
				return nil
			}
			return d.moveRow(ctx, Ref(coll), r)
		})
		if err != nil {
			return fmt.Errorf("documents: moving the content of the %s into blobs: %w", coll, err)
		}
	}
	for _, s := range steps {
		if err := d.data.Alter(ctx, App, s); err != nil {
			return fmt.Errorf("documents: dropping %s.%s: %w", s.Collection, s.Field, err)
		}
	}
	return nil
}

func legacyField(collection, field string) *data.FieldDef {
	for _, c := range legacy.Collections {
		if c.Name == collection {
			return c.Field(field)
		}
	}
	return nil
}

// moveRow puts the Markdown a row holds in blobs and sets the fields that
// say what it holds, leaving the revision as it is.
func (d *Documents) moveRow(ctx context.Context, ref data.Ref, r data.Row) error {
	text, _ := r.Values["content"].(string)
	vals, put, err := d.keep(ctx, Content{MediaType: Markdown, Data: strings.NewReader(text)})
	if err != nil {
		return err
	}
	if _, err = d.data.Update(ctx, actor, data.Update{Collection: ref, ID: r.ID, Patch: vals, IfRev: &r.Rev}, ""); err != nil {
		d.drop(ctx, put...)
		if errors.Is(err, api.ErrConflict) {
			return nil
		}
	}
	return err
}

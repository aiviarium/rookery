// Package parts builds the platform's parts beyond the facilities: data,
// settings, documents and the rest.
package parts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/apps"
	"github.com/aiviarium/rookery/rookery/platform/blobs"
	"github.com/aiviarium/rookery/rookery/platform/blobs/bytestore"
	"github.com/aiviarium/rookery/rookery/platform/data"
	"github.com/aiviarium/rookery/rookery/platform/documents"
	"github.com/aiviarium/rookery/rookery/platform/entities"
	"github.com/aiviarium/rookery/rookery/platform/facets"
	"github.com/aiviarium/rookery/rookery/platform/issues"
	"github.com/aiviarium/rookery/rookery/platform/messages"
	"github.com/aiviarium/rookery/rookery/platform/seal"
	"github.com/aiviarium/rookery/rookery/platform/settings"
	"github.com/aiviarium/rookery/rookery/platform/sources"
)

// Storages are the parts' storage, from a backend (pg.Storages or
// sqlite.Storages).
type Storages struct {
	Data     data.Storage
	Apps     apps.Storage
	Blobs    blobs.Storage
	Entities entities.Storage
	Settings settings.Storage
	// Sources is made once the entities are.
	Sources func(sources.Deps) (sources.Storage, error)
	// The apps reach their tables themselves until a later change moves them onto
	// the primitives: the backend makes them with its database.
	Documents func(documents.Options) (*documents.Documents, error)
	Issues    func(issues.Options) (*issues.Issues, error)
	Messages  func(messages.Options) (*messages.Messages, error)
}

// Options configure Open.
type Options struct {
	Storages Storages
	Platform api.Facilities
	Key      *seal.Key
	// Signals wakes live queries and the change feed
	// (store.Store.Signal); nil makes them poll.
	Signals data.Signals
	// DataDir is the server's data directory; blobs go in DataDir/blobs.
	DataDir string
	// Bytes is where blob bytes are kept; nil is the filesystem store
	// under DataDir/blobs.
	Bytes bytestore.Store
	// SettingsDefaults and SettingsFixed are the server config's values
	// of settings (settings.Options Deployment and Fixed).
	SettingsDefaults, SettingsFixed map[string]json.RawMessage
	Log                             *slog.Logger
}

// Parts are the platform's parts beyond the facilities, built
// once per process and shared by every published node.
type Parts struct {
	Apps      *apps.Apps
	Data      data.Storage
	Entities  *entities.Entities
	Settings  *settings.Settings
	Blobs     *blobs.Blobs
	Documents *documents.Documents
	Issues    *issues.Issues
	Messages  *messages.Messages
	Sources   sources.Storage
}

// Open builds every part. It starts nothing; Background is their
// background work.
func Open(ctx context.Context, o Options) (*Parts, error) {
	if o.Platform == nil || o.Key == nil {
		return nil, errors.New("parts: the parts need the facilities and the sealing key")
	}
	if o.DataDir == "" {
		return nil, errors.New("parts: the parts need a data directory, for blobs")
	}
	log := o.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	p := &Parts{}
	var err error
	step := func(name string, f func() error) {
		if err == nil {
			if e := f(); e != nil {
				err = fmt.Errorf("parts: %s: %w", name, e)
			}
		}
	}
	p.Data = o.Storages.Data
	step("entities", func() (e error) {
		// A document's text is its whole plain text, not the part of it
		// the index keeps; the documents are made after the entities.
		text := func(ctx context.Context, uri string) (string, bool, error) {
			if p.Documents == nil {
				return "", false, nil
			}
			return p.Documents.EntityText(ctx, uri)
		}
		p.Entities, e = entities.New(entities.Options{Storage: o.Storages.Entities, Platform: o.Platform, Text: text, Log: log.With("part", "entities")})
		return
	})
	step("settings", func() (e error) {
		p.Settings, e = settings.New(settings.Options{Storage: o.Storages.Settings, Key: o.Key, Builtin: append(slices.Clone(settings.Platform), issues.Setting, messages.Setting),
			Deployment: o.SettingsDefaults, Fixed: o.SettingsFixed, Log: log.With("part", "settings")})
		return
	})
	step("apps", func() (e error) {
		p.Apps, e = apps.New(apps.Options{Storage: o.Storages.Apps, Data: p.Data, Settings: p.Settings})
		return
	})
	step("blobs", func() (e error) {
		store := o.Bytes
		if store == nil {
			var err error
			if store, err = bytestore.NewFS(filepath.Join(o.DataDir, "blobs")); err != nil {
				return err
			}
		}
		p.Blobs, e = blobs.Open(blobs.Options{Storage: o.Storages.Blobs, Bytes: store, Dir: filepath.Join(o.DataDir, "blobs")})
		return
	})
	if o.Storages.Documents != nil {
		step("documents", func() (e error) {
			p.Documents, e = o.Storages.Documents(documents.Options{Platform: o.Platform, Entities: p.Entities,
				Log: log.With("part", "documents")})
			return
		})
	}
	if o.Storages.Issues != nil {
		step("issues", func() (e error) {
			p.Issues, e = o.Storages.Issues(issues.Options{Platform: o.Platform, Settings: p.Settings, Entities: p.Entities,
				Documents: p.Documents, Signals: o.Signals, Log: log.With("part", "issues")})
			return
		})
	}
	step("messages", func() (e error) {
		if o.Storages.Messages == nil {
			return nil
		}
		p.Messages, e = o.Storages.Messages(messages.Options{Platform: o.Platform, Settings: p.Settings, Entities: p.Entities,
			Signals: o.Signals, Log: log.With("part", "messages")})
		return
	})
	step("sources", func() (e error) {
		p.Sources, e = o.Storages.Sources(sources.Deps{Platform: o.Platform, Entities: p.Entities, Signals: o.Signals, Log: log.With("part", "sources")})
		return
	})
	if err != nil {
		return nil, err
	}
	return p, nil
}

// Deps fills the parts into the facets' dependencies.
func (p *Parts) Deps(d facets.Deps) facets.Deps {
	d.Apps, d.Data, d.Entities = p.Apps, p.Data, p.Entities
	d.Settings, d.Blobs = p.Settings, p.Blobs
	d.Documents, d.Issues, d.Messages, d.Sources = p.Documents, p.Issues, p.Messages, p.Sources
	return d
}

// Background is the parts' background work, run only on the leader.
func (p *Parts) Background() []func(ctx context.Context) error {
	out := []func(ctx context.Context) error{p.Data.Run, p.Blobs.Run}
	if p.Messages != nil {
		out = append(out, p.Messages.Run)
	}
	return out
}

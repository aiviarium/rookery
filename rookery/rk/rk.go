// Package rk is the contract between Rookery's domain and its state: the
// hosts, hub links, hub grants, changes, jobs, stored values, secrets,
// grants on resources and the audit record, and the plain types they carry.
package rk

import (
	"context"
	"errors"
	"time"
)

// State is everything the domain keeps: one part per concern, so a part
// can grow or move without touching the others.
type State interface {
	Hosts() Hosts
	HubLinks() HubLinks
	Grants() Grants
	Changes() Changes
	Jobs() Jobs
	Storage() Storage
	Secrets() Secrets
	Access() Access
	Audit() Audit
	Close()
}

// Errors every implementation returns, wrapped or not; test with errors.Is.
var (
	// ErrNotFound means the thing asked for does not exist.
	ErrNotFound = errors.New("not found")
	// ErrExists means a create or rename collides with what exists.
	ErrExists = errors.New("already exists")
	// ErrInvalid means the input breaks a rule the state keeps.
	ErrInvalid = errors.New("invalid")
	// ErrClosed means the state was closed.
	ErrClosed = errors.New("state closed")
)

// Changes tells of changes to the desired state.
type Changes interface {
	// Subscribe returns a channel that receives a value, coalesced, after
	// each change, until ctx ends.
	Subscribe(ctx context.Context) <-chan struct{}
}

// HostType is what Rookery does with a host.
type HostType string

// Host types.
const (
	HostManaged     HostType = "managed"
	HostNest        HostType = "nest"
	HostWorkstation HostType = "workstation"
)

// Valid reports whether t is a known type.
func (t HostType) Valid() bool {
	switch t {
	case HostManaged, HostNest, HostWorkstation:
		return true
	}
	return false
}

// Host is a host's record.
type Host struct {
	ID              [16]byte // a UUIDv7
	Name            string
	Type            HostType
	Labels          map[string]string
	ProfileRevision uint64
	CreatedAt       time.Time
	LastSeenAt      *time.Time
}

// HostQuery selects hosts. Zero fields select everything.
type HostQuery struct {
	Text   string     // the name contains this
	Types  []HostType // one of these
	Labels map[string]string
	Limit  int    // at most this many; 0 is the implementation's default
	After  string // the name to start after, from HostPage.Next
}

// HostPage is a page of hosts by name.
type HostPage struct {
	Hosts []Host
	Next  string // "" on the last page
}

// Hosts are the hosts Rookery keeps.
type Hosts interface {
	List(ctx context.Context, q HostQuery) (HostPage, error)
	Get(ctx context.Context, id [16]byte) (Host, error)
	GetByName(ctx context.Context, name string) (Host, error)
	// Create adds a host. A zero ID or CreatedAt is filled in.
	Create(ctx context.Context, h Host) (Host, error)
	// Update gives a host a new name and labels; the other fields stay.
	// ErrExists when another host has the name.
	Update(ctx context.Context, h Host) (Host, error)
	Remove(ctx context.Context, id [16]byte) error
	// Seen records when hosts were last connected. A time only moves a
	// host's LastSeenAt forward; unknown hosts are skipped. It returns
	// how many hosts changed.
	Seen(ctx context.Context, seen map[[16]byte]time.Time) (int, error)
}

// HubLink is a node's dial-in credential at the hub. The hub stores
// secrets by name and never changes one, so a new credential gets a new
// secret name.
type HubLink struct {
	Node       string // the node ID, such as "rookery" or "host.<hex>"
	SecretName string // the hub's name for the credential
	Credential []byte // sealed at rest
	CreatedAt  time.Time
}

// HubLinks are the dial-in credentials of the nodes Rookery registers.
type HubLinks interface {
	List(ctx context.Context) ([]HubLink, error)
	Get(ctx context.Context, node string) (HubLink, error)
	// Put adds or replaces a node's link.
	Put(ctx context.Context, l HubLink) error
	Remove(ctx context.Context, node string) error
}

// Grant is a level on facets at the hub: a principal ("user:…",
// "group:…", "node:…" or "*") gets view, use or manage on a facet name,
// "prefix.*" or "*".
type Grant struct {
	Principal string
	Facet     string
	Level     string
}

// Grants are the hub grants Rookery keeps besides the ones it computes.
type Grants interface {
	List(ctx context.Context) ([]Grant, error)
	Put(ctx context.Context, g Grant) error
	Remove(ctx context.Context, g Grant) error
}

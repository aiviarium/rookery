// Package rk is the contract between Rookery's domain and its state. The
// hosts, hub links, hub grants, mesh and changes are defined here; the rest
// is aliases of platform/api until mono#139 moves it.
package rk

import (
	"context"
	"errors"
	"net/netip"
	"time"

	"github.com/aiviarium/rookery/platform/api"
)

// State is everything the domain keeps: one part per concern, so a part
// can grow or move without touching the others.
type State interface {
	Hosts() Hosts
	HubLinks() HubLinks
	Grants() Grants
	Mesh() Mesh
	Changes() Changes
	Jobs() Jobs
	Storage() Storage
	Secrets() Secrets
	Access() Access
	Audit() Audit
	Close()
}

// Types.
type (
	Access           = api.Access
	Account          = api.Account
	Actor            = api.Actor
	Audit            = api.Audit
	AuditEntry       = api.AuditEntry
	AuditPage        = api.AuditPage
	AuditQuery       = api.AuditQuery
	Claimed          = api.Claimed
	Entry            = api.Entry
	Failure          = api.Failure
	FailureError     = api.FailureError
	HandlerOptions   = api.HandlerOptions
	IdentityProvider = api.IdentityProvider
	Invite           = api.Invite
	Invited          = api.Invited
	Job              = api.Job
	JobHandler       = api.JobHandler
	JobHandlerFunc   = api.JobHandlerFunc
	JobPage          = api.JobPage
	JobQuery         = api.JobQuery
	JobRun           = api.JobRun
	JobState         = api.JobState
	Jobs             = api.Jobs
	Level            = api.Level
	LogItem          = api.LogItem
	LogLine          = api.LogLine
	NewJob           = api.NewJob
	Progress         = api.Progress
	Reported         = api.Reported
	ResourceGrant    = api.ResourceGrant
	ResourceGrants   = api.ResourceGrants
	SecretInfo       = api.SecretInfo
	SecretKey        = api.SecretKey
	SecretQuery      = api.SecretQuery
	Secrets          = api.Secrets
	Storage          = api.Storage
	StorageKey       = api.StorageKey
	StorageList      = api.StorageList
	UUID             = api.UUID
	Value            = api.Value
	Values           = api.Values
)

// Constants.
const (
	AccountActive    = api.AccountActive
	AccountInactive  = api.AccountInactive
	AccountInitial   = api.AccountInitial
	AccountLocked    = api.AccountLocked
	JobCancelled     = api.JobCancelled
	JobFailed        = api.JobFailed
	JobQueued        = api.JobQueued
	JobRunning       = api.JobRunning
	JobSucceeded     = api.JobSucceeded
	LevelManage      = api.LevelManage
	LevelNone        = api.LevelNone
	LevelUse         = api.LevelUse
	LevelView        = api.LevelView
	LogError         = api.LogError
	LogInfo          = api.LogInfo
	LogWarn          = api.LogWarn
	MaxSecret        = api.MaxSecret
	RookeryNamespace = api.RookeryNamespace
	StorageGlobal    = api.StorageGlobal
	StorageSpace     = api.StorageSpace
	StorageUser      = api.StorageUser
)

// Errors and functions.
var (
	ErrClosed       = api.ErrClosed
	ErrConflict     = api.ErrConflict
	ErrDenied       = api.ErrDenied
	ErrExists       = api.ErrExists
	ErrInvalid      = api.ErrInvalid
	ErrNotFound     = api.ErrNotFound
	ErrPrecondition = api.ErrPrecondition
	AdminGroup      = api.AdminGroup
	Fail            = api.Fail
	InAdminGroup    = api.InAdminGroup
	UserNamespace   = api.UserNamespace
	ParseLevel      = api.ParseLevel
	PersonSubject   = api.PersonSubject
	System          = api.System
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

// ErrFull means a range has no free address left.
var ErrFull = errors.New("no free address")

// MeshOwnerKind says what an overlay address or a certificate belongs to.
type MeshOwnerKind string

// Owners of overlay addresses and certificates.
const (
	// MeshOwnerInfra is infrastructure by role name, such as "control": the
	// hub, Rookery and the lighthouse.
	MeshOwnerInfra MeshOwnerKind = "infra"
	// MeshOwnerHost is a host, by the 32 hex digits of its id.
	MeshOwnerHost MeshOwnerKind = "host"
	// MeshOwnerMachine is a person's machine, by an id Rookery made when it
	// joined. One person may have several.
	MeshOwnerMachine MeshOwnerKind = "machine"
	// MeshOwnerInvite is an invite's bootstrap certificate, by the invite's id
	// in hex: it reaches only the hub, for joining.
	MeshOwnerInvite MeshOwnerKind = "invite"
)

// MeshOwner is who an address or a certificate is for.
type MeshOwner struct {
	Kind MeshOwnerKind
	ID   string
}

// MeshRange is the addresses First to Last, both included.
type MeshRange struct{ First, Last netip.Addr }

// MeshAddress is an allocated overlay address.
type MeshAddress struct {
	Address   netip.Addr
	Owner     MeshOwner
	CreatedAt time.Time
}

// MeshCertificate is a Nebula certificate Rookery signed, as recorded.
type MeshCertificate struct {
	// Fingerprint is the certificate's, in lower-case hex, as Nebula's
	// blocklist takes it.
	Fingerprint string
	Owner       MeshOwner
	// Principal is who renews it: node:host.<id> for a host, user:<sub>
	// for a person's machine once its first renewal claimed it, "" until
	// then.
	Principal string
	Name      string
	Address   netip.Addr
	Groups    []string
	// CA is the issuing CA's fingerprint.
	CA        string
	NotBefore time.Time
	NotAfter  time.Time
	RevokedAt *time.Time
	RevokedBy string
	Reason    string
}

// MeshCertQuery selects certificates, newest first. Zero fields select
// everything that has not expired.
type MeshCertQuery struct {
	Owner     *MeshOwner
	Principal string
	// Since keeps those signed at or after it (NotBefore).
	Since time.Time
	// Expired keeps those that expired too.
	Expired bool
	// Now is the time expiry is judged at; zero is the current time.
	Now   time.Time
	Limit int    // at most this many; 0 is the implementation's default
	After string // from MeshCertPage.Next
}

// MeshCertPage is a page of certificates.
type MeshCertPage struct {
	Certificates []MeshCertificate
	Next         string // "" on the last page
}

// MeshInvite is a one-time invite to join the mesh. Only a hash of its
// token is kept.
type MeshInvite struct {
	ID        [16]byte
	TokenHash []byte
	Kind      string // "person" or "host"
	Label     string
	Host      *[16]byte
	CreatedAt time.Time
	CreatedBy string
	ExpiresAt time.Time
	// Uses is how many times it can still be used.
	Uses int
	// Fingerprint is the invite's bootstrap certificate.
	Fingerprint string
}

// Mesh is what Rookery keeps of the Nebula mesh: the overlay addresses it
// allocated, the certificates it signed and revoked, and the invites. The
// CAs themselves are settings and secrets.
type Mesh interface {
	// Allocate returns the owner's address if it has one, else gives it
	// the lowest free address in r. ErrFull when r has none left.
	Allocate(ctx context.Context, owner MeshOwner, r MeshRange) (MeshAddress, error)
	Address(ctx context.Context, owner MeshOwner) (MeshAddress, error)
	// Release frees the owner's address.
	Release(ctx context.Context, owner MeshOwner) error
	Addresses(ctx context.Context) ([]MeshAddress, error)

	// PutCertificate records a certificate; a fingerprint is recorded
	// once (ErrExists).
	PutCertificate(ctx context.Context, c MeshCertificate) error
	Certificate(ctx context.Context, fingerprint string) (MeshCertificate, error)
	Certificates(ctx context.Context, q MeshCertQuery) (MeshCertPage, error)
	// Claim sets the principal of a certificate that has none. A
	// certificate already another principal's is ErrExists.
	Claim(ctx context.Context, fingerprint, principal string) (MeshCertificate, error)
	// Revoke puts certificates on the blocklist and returns those it
	// newly revoked; unknown fingerprints are ignored.
	Revoke(ctx context.Context, fingerprints []string, at time.Time, by, reason string) ([]MeshCertificate, error)
	// Blocklist is every revoked certificate that has not expired at now.
	Blocklist(ctx context.Context, now time.Time) ([]MeshCertificate, error)
	// PruneCertificates forgets the certificates that expired before before, revoked or not: no machine can use
	// them and the blocklist no longer needs them. It returns how many it forgot.
	PruneCertificates(ctx context.Context, before time.Time) (int, error)

	PutInvite(ctx context.Context, inv MeshInvite) error
	Invite(ctx context.Context, id [16]byte) (MeshInvite, error)
	InviteByToken(ctx context.Context, tokenHash []byte) (MeshInvite, error)
	// UseInvite takes one use of an invite, at once for every caller:
	// ErrNotFound when it does not exist, expired at now or is used up.
	UseInvite(ctx context.Context, id [16]byte, now time.Time) (MeshInvite, error)
	// Invites are those that still work at now, newest first.
	Invites(ctx context.Context, now time.Time) ([]MeshInvite, error)
	RemoveInvite(ctx context.Context, id [16]byte) error
}

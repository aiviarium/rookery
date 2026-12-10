// The facilities Rookery's code reaches: the platform's, by the names
// Rookery has always used, and the embedded issuer's.
package rk

import (
	"context"
	"time"

	"github.com/aiviarium/rookery/rookery/platform/api"
)

// The platform's facilities, which rookery/store backs.
type (
	Access         = api.Access
	Actor          = api.Actor
	Audit          = api.Audit
	AuditEntry     = api.AuditEntry
	AuditPage      = api.AuditPage
	AuditQuery     = api.AuditQuery
	Claimed        = api.Claimed
	Entry          = api.Entry
	Failure        = api.Failure
	FailureError   = api.FailureError
	HandlerOptions = api.HandlerOptions
	Job            = api.Job
	JobHandler     = api.JobHandler
	JobHandlerFunc = api.JobHandlerFunc
	JobPage        = api.JobPage
	JobQuery       = api.JobQuery
	JobRun         = api.JobRun
	JobState       = api.JobState
	Jobs           = api.Jobs
	Leases         = api.Leases
	FencedLease    = api.FencedLease
	Level          = api.Level
	LogItem        = api.LogItem
	LogLine        = api.LogLine
	NewJob         = api.NewJob
	Progress       = api.Progress
	Reported       = api.Reported
	ResourceGrant  = api.ResourceGrant
	ResourceGrants = api.ResourceGrants
	SecretInfo     = api.SecretInfo
	SecretKey      = api.SecretKey
	SecretQuery    = api.SecretQuery
	Secrets        = api.Secrets
	Step           = api.Step
	StepState      = api.StepState
	Storage        = api.Storage
	StorageKey     = api.StorageKey
	StorageList    = api.StorageList
	StorageScope   = api.StorageScope
	StorageSet     = api.StorageSet
	UUID           = api.UUID
	Value          = api.Value
	Values         = api.Values
)

// The platform's values and helpers, by these names.
var (
	ErrConflict     = api.ErrConflict
	ErrDenied       = api.ErrDenied
	ErrPrecondition = api.ErrPrecondition
	Fail            = api.Fail
	ParseLevel      = api.ParseLevel
	System          = api.System
)

// The platform's constants, by these names.
const (
	JobCancelled  = api.JobCancelled
	JobFailed     = api.JobFailed
	JobQueued     = api.JobQueued
	JobRunning    = api.JobRunning
	JobSucceeded  = api.JobSucceeded
	LevelManage   = api.LevelManage
	LevelNone     = api.LevelNone
	LevelUse      = api.LevelUse
	LevelView     = api.LevelView
	LogDebug      = api.LogDebug
	LogError      = api.LogError
	LogInfo       = api.LogInfo
	LogWarn       = api.LogWarn
	MaxSecret     = api.MaxSecret
	StepFailed    = api.StepFailed
	StepPending   = api.StepPending
	StepRunning   = api.StepRunning
	StepSkipped   = api.StepSkipped
	StepSucceeded = api.StepSucceeded
	StorageGlobal = api.StorageGlobal
	StorageSpace  = api.StorageSpace
	StorageUser   = api.StorageUser
)

// RookeryNamespace holds Rookery's own secrets and stored values. The
// rookery.secrets facet refuses it to every caller: Rookery's code reaches
// its secrets through Secrets alone.
const RookeryNamespace = api.Namespace

// ---- the identity provider

// AccountState is where an account at the embedded issuer is.
type AccountState string

// The states of an account.
const (
	// AccountActive may sign in.
	AccountActive AccountState = "active"
	// AccountInactive was deactivated.
	AccountInactive AccountState = "inactive"
	// AccountInitial was invited and has not set up a credential yet.
	AccountInitial AccountState = "initial"
	// AccountLocked has its password sign-in paused after too many
	// failures.
	AccountLocked AccountState = "locked"
)

// Account is a person's account at the embedded issuer.
type Account struct {
	// Subject is the subject of their tokens: they are user:<Subject>.
	Subject string
	Name    string
	Login   string
	Email   string
	// Role is admin, ops or member.
	Role  string
	State AccountState
}

// Invite is a person to add at the issuer.
type Invite struct {
	Email string
	Name  string
	// Role is member when empty.
	Role string
	// By is who invites, for the issuer's audit.
	By string
}

// Link is a one-time link to pass on, and when it stops working.
type Link struct {
	URL     string
	Expires time.Time
}

// Invited is a person just added.
type Invited struct {
	Account Account
	// Link sets the account's first credential, once.
	Link Link
}

// Credential is a way an account signs in.
type Credential struct {
	// ID is a passkey's id, or "password".
	ID string
	// Kind is "passkey" or "password".
	Kind      string
	Name      string
	CreatedAt time.Time
	LastUsed  *time.Time
}

// IdentityProvider manages the accounts of the issuer the server serves.
// Rookery's groups and grants stay Rookery's: this is only who exists
// there. Errors wrap ErrNotFound, ErrExists, ErrInvalid or
// ErrPrecondition where they apply.
type IdentityProvider interface {
	// Accounts lists the accounts, those who never signed in too, a page
	// at a time; next is "" on the last page.
	Accounts(ctx context.Context, limit int, after string) (accounts []Account, next string, err error)
	Invite(ctx context.Context, in Invite) (Invited, error)
	// SetActive deactivates an account, or reactivates it.
	SetActive(ctx context.Context, subject string, active bool) (Account, error)
	Remove(ctx context.Context, subject string) error
	// Reset ends an account's sessions and answers the link that sets new
	// credentials.
	Reset(ctx context.Context, subject, by string) (Link, error)
	SetRole(ctx context.Context, subject, role string) (Account, error)
	// Unlock ends the pause of an account's password sign-in.
	Unlock(ctx context.Context, subject string) (Account, error)
	// Own names the account a principal is at this issuer; ErrNotFound
	// when it is no one's here.
	Own(principal string) (subject string, err error)
	Credentials(ctx context.Context, subject string) ([]Credential, error)
	RemoveCredential(ctx context.Context, subject, id string) error
	CredentialLink(ctx context.Context, subject, by string) (Link, error)
	// FirstAdmin makes the invite for the first administrator, ending the
	// one made before that nobody redeemed. It answers ErrPrecondition
	// while an administrator is active.
	FirstAdmin(ctx context.Context) (Link, error)
}

package rk

import (
	"context"
	"errors"
	"time"

	"github.com/aiviarium/sparrow/go/value"
)

// More errors every implementation returns; test with errors.Is.
var (
	// ErrConflict means a condition the call named no longer holds: a
	// lease another holds, a fence or revision that moved on, a claim
	// that lapsed. The caller reads again and decides.
	ErrConflict = errors.New("conflict")
	// ErrPrecondition means the thing is not in the state the call needs,
	// such as retrying a job that has not ended.
	ErrPrecondition = errors.New("failed precondition")
	// ErrDenied means the caller may not do this.
	ErrDenied = errors.New("permission denied")
)

// Value is a value whose type is known only at run time, as the
// interfaces' Value carries it: nil, bool, int64, float64, string,
// []byte, time.Time, UUID, []any of values, or Values.
type Value = any

// Values are values by name.
type Values = map[string]any

// UUID is a UUID value inside a Value, told apart from bytes: Sparrow's
// own, so values pass between facets and the state unchanged.
type UUID = value.UUID

// Failure is an error as data: a core status code (core 8) and what went
// wrong, such as why a job failed.
type Failure struct {
	Code    uint64
	Message string
	// Reason is a stable dotted code for programs, when there is one.
	Reason string
	// Fix says what to do next, when there is something.
	Fix string
	// Retryable says the same work may succeed when tried again
	// unchanged.
	Retryable bool
}

// FailureError is an error that carries a failure as it is, such as a
// job handler's error with its own code and reason.
type FailureError struct{ Failure Failure }

func (e *FailureError) Error() string { return e.Failure.Message }

// Fail returns an error with a core status code and a reason.
func Fail(code uint64, reason, message string) error {
	return &FailureError{Failure{Code: code, Reason: reason, Message: message}}
}

// Progress says how far some work is.
type Progress struct {
	Done  uint64
	Total uint64 // 0 when not known
	Note  string
}

// StepState is how a step of a job stands.
type StepState string

// Step states.
const (
	StepPending   StepState = "pending"
	StepRunning   StepState = "running"
	StepSucceeded StepState = "succeeded"
	StepFailed    StepState = "failed"
	StepSkipped   StepState = "skipped"
)

// Step is a named part of a job's attempt.
type Step struct {
	ID        string // stable within the attempt, at most 100 bytes
	Ordinal   uint64 // from 1, in the order steps were first reported; set by the store
	Name      string // at most 200 bytes
	State     StepState
	Summary   string // one line, the cause first when it failed; at most 500 bytes
	StartedAt *time.Time
	EndedAt   *time.Time
}

// Actor is who a call acts for.
type Actor struct {
	// Principal is user:<sub>, node:<id>, or "local" on the local socket.
	Principal string
	// Groups are the groups the hub holds for the principal and
	// forwards with the call, such as group:admin.
	Groups []string
	// Local is set for the local socket: break-glass, root or the
	// rookery account, holding every level.
	Local bool
	// Plugin is set when a plugin's host half makes the call through the
	// extension host: the plugin's id. Principal is then the person the
	// invocation serves (user:<sub>), or "" when it serves no one, as in
	// a job. A plugin's own names are its namespace, and
	// it reaches what the person may reach, as far as its grants allow.
	Plugin string
	// Permissions are, for a plugin, those its manifest asks for: they
	// say which of Rookery's facets it may call.
	Permissions []string
}

// ForPlugin reports whether a plugin's host half acts.
func (a Actor) ForPlugin() bool { return a.Plugin != "" }

// System is the actor of Rookery's own work, such as its jobs. It holds
// every level.
var System = Actor{Principal: "node:rookery"}

// Trusted reports whether the actor holds every level whatever the
// grants say: the local socket and Rookery itself.
func (a Actor) Trusted() bool {
	return a.Plugin == "" && (a.Local || a.Principal == System.Principal)
}

// ---- jobs

// JobState is where a job is.
type JobState string

// Job states.
const (
	JobQueued    JobState = "queued"
	JobRunning   JobState = "running"
	JobSucceeded JobState = "succeeded"
	JobFailed    JobState = "failed"
	JobCancelled JobState = "cancelled"
)

// Done reports whether the state is final.
func (s JobState) Done() bool { return s == JobSucceeded || s == JobFailed || s == JobCancelled }

// Job is a job's record.
type Job struct {
	ID              [16]byte // a UUIDv7
	Kind            string
	Subject         string // a resource URI, or ""
	State           JobState
	Params          Values
	Result          Value
	Failure         *Failure
	Progress        *Progress
	Steps           []Step // filled by get and watch; empty in list
	Attempt         int    // the current or last attempt, from 1; 0 before the first
	MaxAttempts     int
	CancelRequested bool
	LogSize         uint64 // the seq of its last log item
	CreatedAt       time.Time
	CreatedBy       string // a principal
	RunAt           *time.Time
	StartedAt       *time.Time
	FinishedAt      *time.Time
	Parent          *[16]byte
}

// NewJob is a job to enqueue.
type NewJob struct {
	Kind    string
	Subject string
	Params  Values
	// IdempotencyKey, if set, makes enqueueing again with the same kind
	// and key return the first job.
	IdempotencyKey string
	// RunAt delays the job; zero runs it at once.
	RunAt time.Time
	// MaxAttempts is how many attempts it gets: 0 takes the handler's,
	// or 1 when no handler in this process runs the kind.
	MaxAttempts int
	CreatedBy   string
	Parent      *[16]byte
}

// JobQuery selects jobs, newest first. Zero fields select everything.
type JobQuery struct {
	Kinds     []string
	Subject   string
	States    []JobState
	CreatedBy string
	Parent    *[16]byte
	Limit     int    // 0 is the implementation's default (50); at most 500
	After     string // from JobPage.Next
}

// JobPage is a page of jobs.
type JobPage struct {
	Jobs []Job
	Next string // "" on the last page
}

// Log levels.
const (
	LogDebug = "debug"
	LogInfo  = "info"
	LogWarn  = "warn"
	LogError = "error"
)

// LogLine is a line a job writes.
type LogLine struct {
	Level  string // debug, info, warn or error
	Text   string
	Fields Values
	// Step is the step it belongs to, by id; "" for none.
	Step string
}

// LogItem is a line of a job's log, as kept.
type LogItem struct {
	Seq     uint64 // from 1
	At      time.Time
	Attempt int
	LogLine
}

// JobHandler runs the jobs of one kind inside this process.
type JobHandler interface {
	// Run runs one attempt. Its result is the job's result; an error
	// fails the attempt, and it runs again after a wait while attempts
	// are left. An error that wraps a *Failure keeps its code. ctx ends
	// when the job is cancelled or this process stops leading.
	Run(ctx context.Context, run JobRun) (Value, error)
}

// JobHandlerFunc is a JobHandler.
type JobHandlerFunc func(ctx context.Context, run JobRun) (Value, error)

// Run implements JobHandler.
func (f JobHandlerFunc) Run(ctx context.Context, run JobRun) (Value, error) { return f(ctx, run) }

// HandlerOptions say how the jobs of a kind run.
type HandlerOptions struct {
	// MaxAttempts is how many attempts a job gets (default 3).
	MaxAttempts int
	// Once marks work that is not safe to repeat, such as an apply: its
	// jobs get one attempt, and one that a stopped server left running
	// fails as interrupted for a person to retry.
	Once bool
}

// JobRun is one attempt of a job, as its handler sees it.
type JobRun interface {
	Job() Job
	// Log writes lines to the job's log.
	Log(ctx context.Context, lines ...LogLine) error
	// Progress says how far the job is.
	Progress(ctx context.Context, p Progress) error
	// Step reports a step of the job's attempt, replacing one with the
	// same id.
	Step(ctx context.Context, s Step) error
}

// Claimed is a job the worker took.
type Claimed struct {
	Job        Job
	Fence      uint64
	LeaseUntil time.Time
}

// Reported is what a worker learns when it renews its claim.
type Reported struct {
	LeaseUntil      time.Time
	CancelRequested bool
}

// Jobs are jobs and the handlers in this process that run them.
type Jobs interface {
	Enqueue(ctx context.Context, j NewJob) (Job, error)
	Get(ctx context.Context, id [16]byte) (Job, error)
	List(ctx context.Context, q JobQuery) (JobPage, error)
	// Cancel ends a queued job at once and asks a running one to stop.
	Cancel(ctx context.Context, id [16]byte) (Job, error)
	// Retry enqueues a failed or cancelled job again with the same
	// parameters, as a new job whose parent is the old one; ErrPrecondition
	// for a job that has not ended so.
	Retry(ctx context.Context, id [16]byte, by string) (Job, error)
	// Log returns log items after a seq, at most limit (0: 1000).
	Log(ctx context.Context, id [16]byte, after uint64, limit int) ([]LogItem, error)
	// Changed receives a value, coalesced, after the job changes: its
	// state, its log or its progress, until ctx ends.
	Changed(ctx context.Context, id [16]byte) <-chan struct{}

	// Handle registers the handler of a kind in this process, replacing
	// one before. Work runs it.
	Handle(kind string, h JobHandler, o HandlerOptions)
	// Unhandle removes the handler of a kind. Its queued jobs wait.
	Unhandle(kind string)
	// FailQueued fails every queued job whose kind starts with kindPrefix,
	// such as a plugin's on uninstall, and answers how many.
	FailQueued(ctx context.Context, kindPrefix string, why Failure) (int, error)
	// Handles reports whether a handler in this process runs a kind.
	Handles(kind string) bool
	// Work claims and runs the jobs of the registered kinds until ctx
	// ends. Only the leader works: it first ends what a stopped leader
	// left running.
	Work(ctx context.Context) error
}

// ---- storage

// StorageScope is whose a stored value is.
type StorageScope string

// Storage scopes.
const (
	StorageGlobal StorageScope = "global"
	StorageSpace  StorageScope = "space"
	StorageUser   StorageScope = "user"
)

// StorageKey names a stored value.
type StorageKey struct {
	Namespace string
	Scope     StorageScope
	Owner     string // the space's id in hex for space, the person's principal for user; "" for global
	Key       string
}

// Entry is a stored value.
type Entry struct {
	Key       string
	Value     Value
	Revision  uint64
	UpdatedAt time.Time
}

// StorageSet is one value of Storage.SetMany.
type StorageSet struct {
	Key        StorageKey
	Value      Value
	IfRevision *uint64
}

// StorageList selects stored values by prefix, in key order.
type StorageList struct {
	Namespace string
	Scope     StorageScope
	Owner     string
	Prefix    string
	After     string
	Limit     int // 0: 100, at most 1000
}

// Storage is values by key with revisions.
type Storage interface {
	// Get returns the entry, or nil.
	Get(ctx context.Context, k StorageKey) (*Entry, error)
	// Set stores a value and answers its new revision. With ifRevision,
	// only while the key is at that revision (0: not there); else
	// ErrConflict.
	Set(ctx context.Context, k StorageKey, v Value, ifRevision *uint64) (uint64, error)
	// SetMany stores values together, in one transaction: none is stored
	// when one fails, each under its own ifRevision rule. It answers the
	// new revision of each, in order.
	SetMany(ctx context.Context, sets []StorageSet) ([]uint64, error)
	// Delete removes a value and answers whether there was one;
	// ErrConflict when ifRevision does not hold.
	Delete(ctx context.Context, k StorageKey, ifRevision *uint64) (bool, error)
	List(ctx context.Context, l StorageList) (entries []Entry, next string, err error)
}

// ---- secrets

// RookeryNamespace holds Rookery's own secrets and stored values. The
// rookery.secrets facet refuses it to every caller: Rookery's code reaches
// its secrets through Secrets alone.
const RookeryNamespace = "rookery"

// MaxSecret is the largest secret.
const MaxSecret = 64 << 10

// SecretKey names a secret: its namespace (a plugin's id, or rookery for
// Rookery's own), its name, and its owner: "" for the namespace's own
// secret, a person's principal for theirs.
type SecretKey struct {
	Namespace string
	Name      string
	Owner     string
}

// Global reports whether the secret is the namespace's own.
func (k SecretKey) Global() bool { return k.Owner == "" }

// SecretInfo is a secret without its value.
type SecretInfo struct {
	Key       SecretKey
	UpdatedAt time.Time
	UpdatedBy string
}

// SecretQuery selects secrets. Zero fields select everything.
type SecretQuery struct {
	Namespace string
	// Owners are the owners to list: "" for the namespaces' own, a
	// principal for a person's. Nil lists every owner.
	Owners []string
}

// Secrets are values sealed at rest under a key Rookery holds outside the
// database (AES-256-GCM, naming the key by its id). Values come back only
// from Get; List names them. Who may reach which is the caller's to decide.
type Secrets interface {
	// Set stores a secret, new or changed; by is who set it.
	Set(ctx context.Context, k SecretKey, value []byte, by string) error
	// Get opens a secret; ErrNotFound when there is none.
	Get(ctx context.Context, k SecretKey) ([]byte, error)
	// List names secrets by namespace, name and owner.
	List(ctx context.Context, q SecretQuery) ([]SecretInfo, error)
	// Delete removes a secret and answers whether there was one.
	Delete(ctx context.Context, k SecretKey) (bool, error)
	// Rename gives a secret another name in its namespace and owner;
	// ErrExists when that name is taken, ErrNotFound when k is not there.
	Rename(ctx context.Context, k SecretKey, name, by string) error
}

// ---- access

// Level is a level on a resource. Each includes the ones before it.
type Level int

// Levels.
const (
	LevelNone Level = iota
	LevelView
	LevelUse
	LevelManage
)

// ParseLevel reads view, use or manage.
func ParseLevel(s string) (Level, bool) {
	switch s {
	case "view":
		return LevelView, true
	case "use":
		return LevelUse, true
	case "manage":
		return LevelManage, true
	}
	return LevelNone, false
}

func (l Level) String() string {
	switch l {
	case LevelView:
		return "view"
	case LevelUse:
		return "use"
	case LevelManage:
		return "manage"
	}
	return "none"
}

// ResourceGrant is a level a principal holds on a resource.
type ResourceGrant struct {
	Resource  string
	Principal string // user:…, group:…, node:… or * for everyone signed in
	Level     Level
	CreatedAt time.Time
	CreatedBy string
}

// ResourceGrants are who holds what on a resource.
type ResourceGrants struct {
	Owner     string
	Grants    []ResourceGrant
	Inherited []ResourceGrant // from the resources it is in
}

// Access is grants on resources, with owners and inheritance. A
// principal's level on a resource is the highest of the grants to it, to
// its groups and to * on the resource or one it is in, and manage for
// the owner of either; administrators hold manage everywhere.
type Access interface {
	// Grant gives a principal a level on a resource, replacing the one it
	// held there.
	Grant(ctx context.Context, g ResourceGrant) (ResourceGrant, error)
	// Revoke takes a grant away; ErrNotFound when there was none.
	Revoke(ctx context.Context, resource, principal string) error
	Grants(ctx context.Context, resource string) (ResourceGrants, error)
	// Level is the level a principal holds on a resource.
	Level(ctx context.Context, principal, resource string) (Level, error)
	// Filter returns those of resources the principal holds at least
	// level on, in their order.
	Filter(ctx context.Context, principal string, resources []string, level Level) ([]string, error)
	// SetOwner makes a principal the owner of a resource ("" clears it).
	SetOwner(ctx context.Context, resource, principal string) error
	// SetParent puts a resource in another, whose grants it inherits
	// ("" takes it out).
	SetParent(ctx context.Context, resource, parent string) error
	// Forget removes a resource's grants, owner and parent, as when it is
	// removed.
	Forget(ctx context.Context, resource string) error
}

// ---- audit

// AuditEntry is one thing done.
type AuditEntry struct {
	Seq     uint64
	At      time.Time
	Actor   string
	Via     string // the node it came through, when not the actor
	Action  string
	Subject string
	Details Values
	Outcome *Failure // nil: it succeeded
}

// AuditQuery selects entries, newest first.
type AuditQuery struct {
	Actor      string
	Actions    []string // names, or prefixes ending in *
	Subject    string
	Since      time.Time
	Until      time.Time
	FailedOnly bool
	Limit      int
	After      string
}

// AuditPage is a page of entries.
type AuditPage struct {
	Entries []AuditEntry
	Next    string
}

// Audit is the record of what was done. Entries are never changed.
type Audit interface {
	Record(ctx context.Context, e AuditEntry) (uint64, error)
	List(ctx context.Context, q AuditQuery) (AuditPage, error)
	// Since returns entries after a seq, oldest first, at most limit.
	Since(ctx context.Context, after uint64, actions []string, limit int) ([]AuditEntry, error)
	// Head is the seq of the newest entry.
	Head(ctx context.Context) (uint64, error)
	// Changed receives a value, coalesced, after an entry is recorded.
	Changed(ctx context.Context) <-chan struct{}
}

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

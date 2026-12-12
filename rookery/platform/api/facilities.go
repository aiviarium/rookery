package api

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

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
// own, so values pass between facets and the platform unchanged.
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

// System is the actor of the platform's own work, such as its jobs. It holds
// every level.
var System = Actor{Principal: "node:rookery"}

// Trusted reports whether the actor holds every level whatever the
// grants say: the local socket and the platform itself.
func (a Actor) Trusted() bool {
	return a.Plugin == "" && (a.Local || a.Principal == System.Principal)
}

// Facilities are the platform's parts that the domain, apps and other
// callers share: jobs and leases, events, notifications, stored
// values, secrets, grants on resources, the audit record, people and
// groups.
type Facilities interface {
	Jobs() Jobs
	Leases() Leases
	Events() Events
	Notify() Notify
	Storage() Storage
	Secrets() Secrets
	Access() Access
	Audit() Audit
	Users() Users
	Groups() Groups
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
	Subjects  []string // also restrict to this set, if non-nil. An empty set matches nothing.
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
	// such as an app's on removal, and answers how many.
	FailQueued(ctx context.Context, kindPrefix string, why Failure) (int, error)
	// Handles reports whether a handler in this process runs a kind.
	Handles(kind string) bool
	// Work claims and runs the jobs of the registered kinds until ctx
	// ends. Only the leader works: it first ends what a stopped leader
	// left running.
	Work(ctx context.Context) error
}

// ---- leases

// FencedLease is a held lease. The fence goes up each time it changes
// hands.
type FencedLease struct {
	Name      string
	Holder    string
	Fence     uint64
	ExpiresAt time.Time
}

// Leases are fenced locks for one worker at a time.
type Leases interface {
	// Acquire takes a lease that is free, lapsed or the holder's already
	// (which keeps its fence); ErrConflict while another holds it.
	Acquire(ctx context.Context, name, holder string, ttl time.Duration) (FencedLease, error)
	// Renew extends a lease the holder has at that fence; ErrConflict
	// once it lapsed or changed hands.
	Renew(ctx context.Context, name, holder string, fence uint64, ttl time.Duration) (FencedLease, error)
	// Release gives a lease up; releasing one not held is no error.
	Release(ctx context.Context, name, holder string, fence uint64) error
	// Inspect returns the lease, or nil when it is free.
	Inspect(ctx context.Context, name string) (*FencedLease, error)
}

// ---- events

// Audience is who may receive an event. Zero is everyone.
type Audience struct {
	Principals []string // only these, when set
	Space      string   // only those who may view this space (space://<hex>), when set
}

// Event is an event, delivered at most once.
type Event struct {
	Name     string
	At       time.Time
	Source   string // the principal that sent it
	Payload  Value
	Audience Audience
}

// Events are delivered at most once to whoever listens now, in this
// process. Nothing is kept.
type Events interface {
	// Publish sends an event and answers how many subscribers it reached
	// and how many were too far behind to take it.
	Publish(ctx context.Context, e Event) (delivered, dropped int)
	// Subscribe returns events whose names match (a name, or a prefix
	// ending in *) and whose audience includes the actor, until ctx ends.
	Subscribe(ctx context.Context, who Actor, names []string) <-chan Event
}

// ---- notify

// NotifyAction is an answer a notification offers.
type NotifyAction struct {
	ID    string
	Label string
}

// Notification is a notification in a person's inbox.
type Notification struct {
	ID        [16]byte
	To        string // the person's principal
	Kind      string
	Title     string
	Body      string
	Link      string
	Data      Values
	Actions   []NotifyAction
	From      string
	CreatedAt time.Time
	ReadAt    *time.Time
	Answer    string
}

// NotifyQuery selects a person's notifications, newest first.
type NotifyQuery struct {
	UnreadOnly bool
	Limit      int
	After      string
}

// NotificationPage is a page of notifications.
type NotificationPage struct {
	Notifications []Notification
	Unread        uint64
	Next          string
}

// NotifyPreference is how a person takes a kind of notification.
type NotifyPreference struct {
	Kind   string
	Muted  bool
	Native bool
}

// Notify is an inbox per person, by principal.
type Notify interface {
	// Send puts a notification in a person's inbox; nil when they muted
	// its kind. ErrNotFound for a person the platform does not know.
	Send(ctx context.Context, n Notification) (*Notification, error)
	List(ctx context.Context, person string, q NotifyQuery) (NotificationPage, error)
	// MarkRead marks some notifications read, or all with no ids, and
	// answers how many changed.
	MarkRead(ctx context.Context, person string, ids [][16]byte) (int, error)
	// Answer gives one of a notification's answers, once: ErrInvalid for
	// one it does not offer, ErrPrecondition once answered.
	Answer(ctx context.Context, person string, id [16]byte, action string) (Notification, error)
	SetPreference(ctx context.Context, person string, p NotifyPreference) error
	Preferences(ctx context.Context, person string) ([]NotifyPreference, error)
	// Watch returns the person's new notifications as they come, until
	// ctx ends.
	Watch(ctx context.Context, person string) <-chan Notification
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
	// Delete removes a value and answers whether there was one;
	// ErrConflict when ifRevision does not hold.
	Delete(ctx context.Context, k StorageKey, ifRevision *uint64) (bool, error)
	// SetMany stores values together, in one transaction: none is stored
	// when one fails, each under its own ifRevision rule. It answers the
	// new revision of each, in order.
	SetMany(ctx context.Context, sets []StorageSet) ([]uint64, error)
	List(ctx context.Context, l StorageList) (entries []Entry, next string, err error)
}

// ---- secrets

// Namespace holds Rookery's own secrets and stored values, the
// platform's among them. rookery.secrets refuses it to every caller but
// Rookery itself, whose code reaches them through Secrets.
const Namespace = "rookery"

// MaxSecret is the largest secret.
const MaxSecret = 64 << 10

// SecretKey names a secret: its namespace (an app's id, or rookery for
// The platform's own), its name, and its owner: "" for the namespace's own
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

// Secrets are values sealed at rest under a key the platform holds outside the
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
	// Level is the level a call holds on a resource: that of its principal
	// set, which Groups.PrincipalsOf gives from the principal and the
	// groups the hub forwarded with the call.
	Level(ctx context.Context, principal string, forwarded []string, resource string) (Level, error)
	// Filter returns those of resources the call holds at least level on,
	// by the same principal set, in their order.
	Filter(ctx context.Context, principal string, forwarded []string, resources []string, level Level) ([]string, error)
	// SetOwner makes a principal the owner of a resource ("" clears it).
	SetOwner(ctx context.Context, resource, principal string) error
	// SetParent puts a resource in another, whose grants it inherits
	// ("" takes it out).
	SetParent(ctx context.Context, resource, parent string) error
	// Forget removes a resource's grants, owner and parent, as when it is
	// removed.
	Forget(ctx context.Context, resource string) error
	// Named returns the principals starting with prefix that a grant
	// names, sorted.
	Named(ctx context.Context, prefix string) ([]string, error)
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

// ---- users

// User is a person, or a service account, as the platform knows them.
type User struct {
	ID        [16]byte
	Principal string
	Name      string
	// Login is how they sign in at the identity provider, such as
	// ada@example.com; empty until the provider said.
	Login      string
	Email      string
	Disabled   bool
	CreatedAt  time.Time
	LastSeenAt *time.Time
	// Handle is what @mentions call them, lowercase and unique; empty
	// until they or their login give one.
	Handle   string
	Pronouns string
	// Avatar is the blob of their picture, nil without one.
	Avatar *[16]byte
}

// ProfileChange is what a person changes about themselves; nil fields
// stay, and empty ones take the value away.
type ProfileChange struct {
	// Name is their name: 1 to 200 characters, trimmed.
	Name             *string
	Handle, Pronouns *string
	// Avatar is a blob for their picture; the zero id takes it away.
	Avatar *[16]byte
}

// MaxName is the longest name a person may give themself, in characters.
const MaxName = 200

// CheckName trims a person's name and checks it: 1 to MaxName characters.
func CheckName(name string) (string, error) {
	n := strings.TrimSpace(name)
	if n == "" || utf8.RuneCountInString(n) > MaxName || strings.ContainsAny(n, "\x00\n\r") {
		return "", fmt.Errorf("a name is 1 to %d characters on one line: %w", MaxName, ErrInvalid)
	}
	return n, nil
}

// Profile is what the identity provider says about a person.
type Profile struct {
	Name  string
	Login string
	Email string
}

// Group is a named set of members that grants can name.
type Group struct {
	Principal   string // group:<name>
	Name        string
	Description string
	Builtin     bool
	// Members is how many it holds directly, not counting a disabled
	// person.
	Members int
}

// Member is something a group holds, and the group that holds it directly.
type Member struct {
	// Principal is user:<sub>, peer:<hub>/user:<sub>, group:<name> or
	// group:<name>@<issuer>.
	Principal string
	// Name is a person's name; empty for the other kinds.
	Name string
	// Via is the principal of the group that holds it directly.
	Via string
}

// AdminsGroup is the built-in group whose members hold manage on the
// installation.
const AdminsGroup = "admins"

// MaxNesting is how many levels of groups a membership and a principal set
// follow.
const MaxNesting = 16

// IsAdmin is the one rule for who administers the platform: a person in the
// identity provider's admin group (AdminGroup), or in the built-in admins
// group, which serves installations without one and the first person seen,
// directly or through nesting.
func IsAdmin(ctx context.Context, groups Groups, a Actor) (bool, error) {
	if InAdminGroup(a.Principal, a.Groups) {
		return true, nil
	}
	return groups.IsAdmin(ctx, a.Principal, a.Groups)
}

// GuestOf reads a federated guest's principal, peer:<hub>/user:<sub>:
// someone a peer hub vouches for, who is not one of this server's people.
// A guest has no record and no personal settings, and reaches what grants
// to that principal give.
func GuestOf(principal string) (hub, sub string, ok bool) {
	rest, ok := strings.CutPrefix(principal, "peer:")
	if !ok {
		return "", "", false
	}
	hub, user, ok := strings.Cut(rest, "/")
	if !ok || hub == "" {
		return "", "", false
	}
	sub, ok = strings.CutPrefix(user, "user:")
	if !ok || sub == "" || strings.Contains(sub, "/") {
		return "", "", false
	}
	return hub, sub, true
}

// GuestMethods are what a guest from another hub may call, as
// <facet>/<method>: finding people, the spaces they were let into and the
// settings there.
var GuestMethods = map[string]bool{
	"rookery.users/Users.search":           true,
	"rookery.directory/Directory.lookup":   true,
	"rookery.directory/Directory.search":   true,
	"rookery.directory/Directory.avatar":   true,
	"rookery.spaces/Spaces.list":           true,
	"rookery.spaces/Spaces.get":            true,
	"rookery.settings/Settings.get":        true,
	"rookery.settings/Settings.list":       true,
	"rookery.settings/Settings.namespaces": true,
}

// GuestFacets are the facets of GuestMethods, sorted.
func GuestFacets() []string {
	var out []string
	for m := range GuestMethods {
		f, _, _ := strings.Cut(m, "/")
		if !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	slices.Sort(out)
	return out
}

// CheckPrincipal checks that p is one of the forms of a principal:
// user:<sub>, group:<name>, node:<id>, key:<fingerprint>, plugin:<id>,
// peer:<hub>/user:<sub> or *.
func CheckPrincipal(p string) error {
	if _, _, guest := GuestOf(p); p == "*" || guest {
		return nil
	}
	kind, id, ok := strings.Cut(p, ":")
	switch {
	case ok && kind == "plugin" && pluginID.MatchString(id) && id != "rookery":
		return nil
	case ok && id != "" && (kind == "user" || kind == "group" || kind == "node" || kind == "key"):
		return nil
	}
	return fmt.Errorf("%q is not a principal such as user:<sub>, group:<name>, node:<id>, key:<fingerprint>, plugin:<id>, peer:<hub>/user:<sub> or *: %w", p, ErrInvalid)
}

// pluginID is a plugin's id: lower-case letters, digits and -, starting
// with a letter, at most 40 of them.
var pluginID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)

// UserQuery selects people, by name.
type UserQuery struct {
	IncludeDisabled bool
	Limit           int
	After           string
}

// UserPage is a page of people.
type UserPage struct {
	Users []User
	Next  string
}

// Users are the people who call the platform.
type Users interface {
	// Seen records a call from a person: it makes their row on the first
	// one and keeps when they were last seen. While admins has no member,
	// the first person seen joins it.
	Seen(ctx context.Context, principal string) (User, error)
	// Record keeps what the identity provider says about a person: their
	// row is made when it is missing (someone invited who has not signed
	// in yet), and empty fields of p leave theirs as they are.
	Record(ctx context.Context, principal string, p Profile) (User, error)
	// Ensure makes the row of a person who has not signed in yet, with
	// p's name and email, or returns theirs as it is.
	Ensure(ctx context.Context, principal string, p Profile) (User, error)
	Get(ctx context.Context, id [16]byte) (User, error)
	GetByPrincipal(ctx context.Context, principal string) (User, error)
	List(ctx context.Context, q UserQuery) (UserPage, error)
	// Search finds people by words in their handle, name or email
	// address: handles that start with the text first, then names.
	Search(ctx context.Context, text string, limit int) ([]User, error)
	// SetProfile changes a person's own name, handle or pronouns; ErrExists for
	// a handle someone else has, ErrInvalid for a malformed one.
	SetProfile(ctx context.Context, id [16]byte, ch ProfileChange) (User, error)
	// SetDisabled stops a person, or lets them in again; ErrPrecondition
	// for the last administrator who is not disabled.
	SetDisabled(ctx context.Context, id [16]byte, disabled bool) (User, error)
	// IsAvatar reports whether a blob is someone's picture, which
	// everyone on the server may see.
	IsAvatar(ctx context.Context, blob [16]byte) (bool, error)
}

// Groups are named sets of members that grants name. A member is a person,
// a guest, another group or a group the identity provider holds, which
// the hub forwards with a call and Rookery keeps no members of. Groups
// nest, so a grant to a group reaches everyone in the groups inside it,
// up to MaxNesting levels. A group is addressed by its principal,
// group:<name>.
type Groups interface {
	// List answers the groups, by name.
	List(ctx context.Context) ([]Group, error)
	// Get answers a group with its direct members; ErrNotFound for none.
	Get(ctx context.Context, group string) (Group, []Member, error)
	// Members answers everyone in a group, directly or through nesting,
	// each with the group that holds it, by principal; ErrNotFound for no
	// such group.
	Members(ctx context.Context, group string) ([]Member, error)
	// Of answers the groups that hold a principal, directly or through
	// nesting, by name.
	Of(ctx context.Context, principal string) ([]Group, error)
	// Create makes a group; ErrExists for a name taken, ErrInvalid for a
	// bad one.
	Create(ctx context.Context, name, description string) (Group, error)
	// Delete removes a group with its memberships, those it has and those
	// it is a member by, and the grants that name it; ErrPrecondition for
	// a built-in group or when no administrator would be left. A group
	// that is not there is no error.
	Delete(ctx context.Context, group string) error
	// AddMember puts a member in a group; adding one that is in is no
	// error. ErrNotFound for a group, person or group member there is
	// none of, ErrInvalid for a member of no kind a group holds, for a
	// group that the identity provider holds, or one that would put a
	// group inside itself.
	AddMember(ctx context.Context, group, member string) error
	// RemoveMember takes a member out of a group; ErrPrecondition when no
	// administrator who is not disabled would be left.
	RemoveMember(ctx context.Context, group, member string) error
	// PrincipalsOf is the principal set of a call: the principal, the
	// groups the hub forwarded with it, every group that holds one of
	// them, directly or through nesting, and * for a person or a node.
	// A disabled person is in no group.
	PrincipalsOf(ctx context.Context, principal string, forwarded []string) ([]string, error)
	// IsAdmin reports whether the principal set holds the built-in admins
	// group.
	IsAdmin(ctx context.Context, principal string, forwarded []string) (bool, error)
}

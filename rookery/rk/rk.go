// Package rk is the contract between Rookery's domain and its state. Most
// identifiers are aliases of platform/api until the platform lets go of
// them (mono#134, mono#139).
package rk

import "github.com/aiviarium/rookery/platform/api"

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
	Changes          = api.Changes
	Claimed          = api.Claimed
	Entry            = api.Entry
	Failure          = api.Failure
	FailureError     = api.FailureError
	Grant            = api.Grant
	Grants           = api.Grants
	HandlerOptions   = api.HandlerOptions
	Host             = api.Host
	HostPage         = api.HostPage
	HostQuery        = api.HostQuery
	HostType         = api.HostType
	Hosts            = api.Hosts
	HubLink          = api.HubLink
	HubLinks         = api.HubLinks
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
	Mesh             = api.Mesh
	MeshAddress      = api.MeshAddress
	MeshCertPage     = api.MeshCertPage
	MeshCertQuery    = api.MeshCertQuery
	MeshCertificate  = api.MeshCertificate
	MeshInvite       = api.MeshInvite
	MeshOwner        = api.MeshOwner
	MeshOwnerKind    = api.MeshOwnerKind
	MeshRange        = api.MeshRange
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
	HostManaged      = api.HostManaged
	HostNest         = api.HostNest
	HostWorkstation  = api.HostWorkstation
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
	MeshOwnerHost    = api.MeshOwnerHost
	MeshOwnerInfra   = api.MeshOwnerInfra
	MeshOwnerInvite  = api.MeshOwnerInvite
	MeshOwnerMachine = api.MeshOwnerMachine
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
	ErrFull         = api.ErrFull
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

// The platform's store still satisfies State.
var _ State = api.Platform(nil)

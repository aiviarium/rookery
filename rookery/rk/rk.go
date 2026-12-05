// Package rk is the contract between Rookery's domain and its state. Most
// identifiers are aliases of platform/api until the platform lets go of
// them (mono#134, mono#139).
package rk

import "github.com/aiviarium/rookery/platform/api"

// State is everything the domain keeps: one part per concern, so a part
// can grow or move without touching the others. Leader and Notify go in
// a later change.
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
	Leader() Leader
	Notify() Notify
	Close()
}

// Types.
type (
	Access           = api.Access
	Account          = api.Account
	Actor            = api.Actor
	Audit            = api.Audit
	AuditEntry       = api.AuditEntry
	Changes          = api.Changes
	Entry            = api.Entry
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
	JobQuery         = api.JobQuery
	JobRun           = api.JobRun
	JobState         = api.JobState
	Jobs             = api.Jobs
	Leader           = api.Leader
	Lease            = api.Lease
	Level            = api.Level
	LogLine          = api.LogLine
	Mesh             = api.Mesh
	MeshAddress      = api.MeshAddress
	MeshCertPage     = api.MeshCertPage
	MeshCertQuery    = api.MeshCertQuery
	MeshCertificate  = api.MeshCertificate
	MeshInvite       = api.MeshInvite
	MeshOwner        = api.MeshOwner
	MeshRange        = api.MeshRange
	Notify           = api.Notify
	NewJob           = api.NewJob
	NotifyQuery      = api.NotifyQuery
	Progress         = api.Progress
	ResourceGrant    = api.ResourceGrant
	SecretKey        = api.SecretKey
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
	MeshOwnerHost    = api.MeshOwnerHost
	MeshOwnerInfra   = api.MeshOwnerInfra
	MeshOwnerInvite  = api.MeshOwnerInvite
	MeshOwnerMachine = api.MeshOwnerMachine
	RookeryNamespace = api.RookeryNamespace
	StorageGlobal    = api.StorageGlobal
)

// Errors and functions.
var (
	ErrConflict     = api.ErrConflict
	ErrDenied       = api.ErrDenied
	ErrExists       = api.ErrExists
	ErrFull         = api.ErrFull
	ErrInvalid      = api.ErrInvalid
	ErrNotFound     = api.ErrNotFound
	ErrPrecondition = api.ErrPrecondition
	Fail            = api.Fail
	ParseLevel      = api.ParseLevel
	System          = api.System
)

// The platform's store still satisfies State.
var _ State = api.Platform(nil)

package serve

import (
	"context"

	"github.com/aiviarium/sparrow/signin"

	"github.com/aiviarium/rookery/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/platform/seal"
)

// SigninClientID is the id of the one client Magpie's own sign-in knows;
// the hub's issuer entry names it too.
const SigninClientID = "magpie-client"

// SigninBrand and SigninCookiePrefix keep the sign-in's pages, passkey
// prompt and __Host- cookies as Magpie named them before the sign-in was a
// module of its own.
const (
	SigninBrand        = "Magpie"
	SigninCookiePrefix = "magpie"
)

// The roles of Magpie's accounts, named as Magpie named them before the
// sign-in was a module of its own.
const (
	SigninAdmin  signin.Role = "admin"
	SigninMember signin.Role = "member"
)

// SigninRoles are Magpie's roles: an administrator, who is in the groups
// admin and member and administers accounts, and a member, in the group
// member, which an invite gives unless it says otherwise.
var SigninRoles = signin.Roles{
	Defs: []signin.RoleDef{
		{Name: SigninAdmin, Groups: []string{"admin", "member"}},
		{Name: SigninMember, Groups: []string{"member"}},
	},
	Administrator: SigninAdmin,
	Default:       SigninMember,
}

// signinSchema is the Postgres schema Magpie's tables are in.
const signinSchema = "magpie"

// signinSealContext binds a sealed signing key to what it is: the context
// Magpie sealed them with before the sign-in was a module of its own, so
// they still open.
const signinSealContext = "magpie.signin.signing-key"

// SigninSealer is the shared sign-in's Sealer on Magpie's sealing key.
func SigninSealer(key *seal.Key) signin.Sealer { return signinSealer{key} }

// signinSealer is the shared sign-in's Sealer on Magpie's sealing key.
type signinSealer struct{ key *seal.Key }

func (s signinSealer) Seal(b []byte) ([]byte, error) { return s.key.Seal(b, signinSealContext), nil }
func (s signinSealer) Open(b []byte) ([]byte, error) { return s.key.Open(b, signinSealContext) }

// SigninAudit is the shared sign-in's Audit on Magpie's audit log.
func SigninAudit(audit api.Audit) signin.Audit { return signinAudit{audit} }

// signinAudit is the shared sign-in's Audit on Magpie's audit log.
type signinAudit struct{ audit api.Audit }

func (a signinAudit) Record(ctx context.Context, e signin.AuditEntry) (uint64, error) {
	out := api.AuditEntry{At: e.At, Actor: e.Actor, Via: e.Via, Action: e.Action, Subject: e.Subject, Details: e.Details}
	if e.Outcome != nil {
		out.Outcome = &api.Failure{Code: e.Outcome.Code, Message: e.Outcome.Message, Reason: e.Outcome.Reason}
	}
	return a.audit.Record(ctx, out)
}

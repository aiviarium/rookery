// Package accountsfacet is the facet rookery.accounts (interface
// rookery.accounts@1): the accounts at the identity provider Rookery
// installed, for administrators. A server with another OIDC provider
// serves none.
package accountsfacet

import (
	"context"
	"strings"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/rk"
)

// Name is the facet's name.
const Name = "rookery.accounts"

// Module is the facet as rookery serve publishes it; without an identity
// provider it builds none.
var Module = facet.Module{Name: Name, Build: Build}

// maxPage is the most accounts a page holds.
const maxPage = 500

type accountsFacet struct {
	facet.Base
	idp rk.IdentityProvider
}

// Build makes the facet, or none (nil) when Rookery manages no identity
// provider.
func Build(d facet.Deps) (*node.Facet, error) {
	if d.Identity == nil {
		return nil, nil
	}
	f := &accountsFacet{Base: facet.NewBase(d, interfaces.Accounts, Name), idp: d.Identity}
	return f.Bind(map[string]facet.Handler{
		"Accounts.list":       f.list,
		"Accounts.invite":     f.invite,
		"Accounts.deactivate": f.setActive(false),
		"Accounts.reactivate": f.setActive(true),
		"Accounts.remove":     f.remove,
		"Accounts.reset":      f.reset,
	})
}

func (f *accountsFacet) accountOut(a rk.Account) value.Struct {
	return f.Struct("Account", map[string]any{"subject": a.Subject, "name": a.Name, "login": a.Login, "email": facet.Opt(a.Email),
		"state": f.T.Enum("AccountState." + string(a.State)), "machine": a.Machine})
}

// subject reads the account a call names, which is not the caller's own
// when what changes would lock them out.
func (f *accountsFacet) subject(c facet.Caller, call *session.ServerCall, self string) (string, error) {
	in, err := call.Input()
	if err != nil {
		return "", err
	}
	sub, _ := in.(string)
	if sub == "" {
		return "", facet.Invalid("name the account by its subject")
	}
	if own, _ := rk.PersonSubject(c.Principal); self != "" && own == sub {
		return "", session.Errorf(status.FailedPrecondition, "you cannot %s your own account; ask another administrator", self)
	}
	return sub, nil
}

func (f *accountsFacet) list(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
	if err := facet.NeedAdmin(c); err != nil {
		return nil, err
	}
	in, err := f.Input(call, "AccountQuery")
	if err != nil {
		return nil, err
	}
	as, next, err := f.idp.Accounts(ctx, int(min(sval.Uint(in, "limit"), maxPage)), cursor(in["after"]))
	if err != nil {
		return nil, err
	}
	out := make([]any, 0, len(as))
	for _, a := range as {
		out = append(out, f.accountOut(a))
	}
	return f.Struct("AccountPage", map[string]any{"accounts": out, "next": cursorOut(next)}), nil
}

func cursorOut(s string) any {
	if s == "" {
		return nil
	}
	return []byte(s)
}

// The cursor is the provider's, opaque to callers.
func cursor(v any) string {
	b, _ := v.([]byte)
	return string(b)
}

func (f *accountsFacet) invite(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
	if err := facet.NeedAdmin(c); err != nil {
		return nil, err
	}
	in, err := f.Input(call, "Invite")
	if err != nil {
		return nil, err
	}
	inv := rk.Invite{Email: strings.TrimSpace(sval.String(in, "email")), Name: strings.TrimSpace(sval.String(in, "name")), Mail: in["mail"] == true}
	if !strings.Contains(inv.Email, "@") || inv.Name == "" {
		return nil, facet.Invalid("an invite needs an email address and a name")
	}
	res, err := f.idp.Invite(ctx, inv)
	f.Audit(ctx, c, "account.invite", "account://"+res.Account.Subject, rk.Values{"email": inv.Email, "mail": inv.Mail}, err)
	if err != nil {
		return nil, err
	}
	return f.Struct("Invited", map[string]any{"account": f.accountOut(res.Account), "link": facet.Opt(res.Link)}), nil
}

func (f *accountsFacet) setActive(active bool) facet.Handler {
	verb := map[bool]string{true: "reactivate", false: "deactivate"}[active]
	self := verb
	if active {
		self = ""
	}
	return func(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
		if err := facet.NeedAdmin(c); err != nil {
			return nil, err
		}
		sub, err := f.subject(c, call, self)
		if err != nil {
			return nil, err
		}
		a, err := f.idp.SetActive(ctx, sub, active)
		f.Audit(ctx, c, "account."+verb, "account://"+sub, nil, err)
		if err != nil {
			return nil, err
		}
		return f.accountOut(a), nil
	}
}

func (f *accountsFacet) remove(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
	if err := facet.NeedAdmin(c); err != nil {
		return nil, err
	}
	sub, err := f.subject(c, call, "remove")
	if err != nil {
		return nil, err
	}
	err = f.idp.Remove(ctx, sub)
	f.Audit(ctx, c, "account.remove", "account://"+sub, nil, err)
	return nil, err
}

func (f *accountsFacet) reset(ctx context.Context, call *session.ServerCall, c facet.Caller) (any, error) {
	if err := facet.NeedAdmin(c); err != nil {
		return nil, err
	}
	in, err := f.Input(call, "PasswordReset")
	if err != nil {
		return nil, err
	}
	sub, mail := sval.String(in, "subject"), in["mail"] == true
	if sub == "" {
		return nil, facet.Invalid("name the account by its subject")
	}
	link, err := f.idp.ResetPassword(ctx, sub, mail)
	f.Audit(ctx, c, "account.reset", "account://"+sub, rk.Values{"mail": mail}, err)
	if err != nil {
		return nil, err
	}
	return f.Struct("ResetStarted", map[string]any{"link": facet.Opt(link)}), nil
}

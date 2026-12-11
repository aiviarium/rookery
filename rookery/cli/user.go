package cli

import (
	"context"
	"fmt"
	"strings"
	"text/tabwriter"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"

	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/rk"
)

// `rookery user ...`: the accounts at the issuer the server serves, through
// rookery.accounts, for administrators.

const accountsFacet = "rookery.accounts"

// userConn is a session with rookery.accounts' types.
type userConn struct {
	n *node.Node
	t *sval.Types
}

func userConnect(ctx context.Context, e *Env, local bool) (*userConn, error) {
	n, err := connect(ctx, e, local)
	if err != nil {
		return nil, err
	}
	t, err := facetTypes(n, accountsFacet, local)
	if err != nil {
		missing := n.Session() != nil && n.Session().PeerFacet(accountsFacet) == nil
		n.Close()
		if missing {
			return nil, fmt.Errorf("this server does not serve %s: upgrade it with `rookery server upgrade`", accountsFacet)
		}
		return nil, err
	}
	return &userConn{n: n, t: t}, nil
}

func (c *userConn) call(ctx context.Context, what, method string, in any) (any, error) {
	cctx, cancel := context.WithTimeout(ctx, CallTimeout)
	defer cancel()
	res, err := c.n.Call(cctx, accountsFacet, method, in)
	if err != nil {
		if session.Code(err) == status.Unavailable && strings.Contains(err.Error(), "trusts another issuer") {
			return nil, fmt.Errorf("cannot %s: this server trusts another issuer, which manages its accounts: manage people there", what)
		}
		return nil, callError(what, err)
	}
	return res, nil
}

// accounts lists every account, page by page.
func (c *userConn) accounts(ctx context.Context) ([]map[string]any, error) {
	var out []map[string]any
	var after any
	for {
		res, err := c.call(ctx, "list the accounts", "Accounts.list", c.t.MustStruct("AccountQuery", map[string]any{"after": after}))
		if err != nil {
			return nil, err
		}
		page, err := c.t.Fields("AccountPage", res)
		if err != nil {
			return nil, err
		}
		out = append(out, plainList(c.t, "Account", page["accounts"])...)
		if after = page["next"]; after == nil {
			return out, nil
		}
	}
}

// find is the account a person named by its subject, login or email.
func (c *userConn) find(ctx context.Context, who string) (map[string]any, error) {
	as, err := c.accounts(ctx)
	if err != nil {
		return nil, err
	}
	if sub, ok := rk.PersonSubject(who); ok && strings.HasPrefix(who, "user:") {
		who = sub
	}
	var match []map[string]any
	for _, a := range as {
		if a["subject"] == who || strings.EqualFold(fmt.Sprint(a["login"]), who) || a["email"] != nil && strings.EqualFold(fmt.Sprint(a["email"]), who) {
			match = append(match, a)
		}
	}
	switch len(match) {
	case 0:
		return nil, fmt.Errorf("no account is %q; `rookery user list` lists them", who)
	case 1:
		return match[0], nil
	}
	return nil, fmt.Errorf("%q names %d accounts; name one by its subject", who, len(match))
}

func runUserList(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "user list")
	asJSON := fs.Bool("json", false, "print JSON")
	local := fs.Bool("local", false, "use the local socket on the server (root or the rookery account), not the hub")
	if err := parse(fs, args); err != nil {
		return err
	}
	c, err := userConnect(ctx, e, *local)
	if err != nil {
		return err
	}
	defer c.n.Close()
	as, err := c.accounts(ctx)
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(e.Stdout, as)
	}
	tw := tabwriter.NewWriter(e.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tLOGIN\tEMAIL\tSTATE\tSUBJECT")
	for _, a := range as {
		state := fmt.Sprint(a["state"])
		if a["machine"] == true {
			state += " (service account)"
		}
		email, _ := a["email"].(string)
		if email == "" {
			email = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", a["name"], a["login"], email, state, a["subject"])
	}
	return tw.Flush()
}

func runUserInvite(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "user invite")
	name := fs.String("name", "", "their name (required)")
	mail := fs.Bool("mail", false, "have the identity provider email the invitation, which needs mail (SMTP) set up there; without it a one-time link is printed to pass on")
	local := fs.Bool("local", false, "use the local socket on the server (root or the rookery account), not the hub")
	pos, err := words(fs, args, 1, "user invite EMAIL --name NAME [--mail]")
	if err != nil {
		return err
	}
	if len(pos) != 1 || !strings.Contains(pos[0], "@") {
		return usagef("usage: rookery user invite EMAIL --name NAME [--mail]")
	}
	if strings.TrimSpace(*name) == "" {
		return usagef("--name is required: the name people see")
	}
	c, err := userConnect(ctx, e, *local)
	if err != nil {
		return err
	}
	defer c.n.Close()
	res, err := c.call(ctx, "invite "+pos[0], "Accounts.invite", c.t.MustStruct("Invite", map[string]any{
		"email": pos[0], "name": strings.TrimSpace(*name), "mail": *mail}))
	if err != nil {
		return err
	}
	inv, err := c.t.Fields("Invited", res)
	if err != nil {
		return err
	}
	a := plainOf(c.t, "Account", inv["account"])
	fmt.Fprintf(e.Stdout, "Invited %s <%s> (subject %s).\n", a["name"], a["login"], a["subject"])
	if link := sval.String(inv, "link"); link != "" {
		fmt.Fprintf(e.Stdout, "Send them this link to set up their account; it works once:\n  %s\n", link)
	} else {
		fmt.Fprintln(e.Stdout, "The identity provider emails them the invitation.")
	}
	return nil
}

// userAction is deactivate, reactivate, remove and reset: one account,
// named by its subject, login or email.
func userAction(name, usage string, run func(ctx context.Context, e *Env, c *userConn, a map[string]any, mail bool) error) func(ctx context.Context, e *Env, args []string) error {
	return func(ctx context.Context, e *Env, args []string) error {
		fs := flags(e, "user "+name)
		var mail *bool
		if name == "reset" {
			mail = fs.Bool("mail", false, "have the identity provider email the link, which needs mail (SMTP) set up there; without it the link is printed to pass on")
		}
		local := fs.Bool("local", false, "use the local socket on the server (root or the rookery account), not the hub")
		pos, err := words(fs, args, 1, "user "+name+" "+usage)
		if err != nil {
			return err
		}
		if len(pos) != 1 {
			return usagef("usage: rookery user %s %s", name, usage)
		}
		c, err := userConnect(ctx, e, *local)
		if err != nil {
			return err
		}
		defer c.n.Close()
		a, err := c.find(ctx, pos[0])
		if err != nil {
			return err
		}
		return run(ctx, e, c, a, mail != nil && *mail)
	}
}

func setActive(active bool) func(ctx context.Context, e *Env, c *userConn, a map[string]any, _ bool) error {
	return func(ctx context.Context, e *Env, c *userConn, a map[string]any, _ bool) error {
		verb := map[bool]string{true: "reactivate", false: "deactivate"}[active]
		if _, err := c.call(ctx, verb+" "+accountName(a), "Accounts."+verb, a["subject"]); err != nil {
			return err
		}
		if active {
			fmt.Fprintf(e.Stdout, "%s may sign in again.\n", accountName(a))
		} else {
			fmt.Fprintf(e.Stdout, "%s is deactivated: they cannot sign in.\n", accountName(a))
		}
		return nil
	}
}

func userRemove(ctx context.Context, e *Env, c *userConn, a map[string]any, _ bool) error {
	if _, err := c.call(ctx, "remove "+accountName(a), "Accounts.remove", a["subject"]); err != nil {
		return err
	}
	fmt.Fprintf(e.Stdout, "Removed %s from the identity provider.\n", accountName(a))
	return nil
}

// accountName names an account by its login, or by its subject while an
// invite that was never set up leaves the login empty.
func accountName(a map[string]any) string {
	if l, _ := a["login"].(string); l != "" {
		return l
	}
	return fmt.Sprint(a["subject"])
}

// runUserRole sets an account's role: member, or admin to administer.
func runUserRole(ctx context.Context, e *Env, args []string) error {
	const usage = "user role ACCOUNT admin|ops|member"
	fs := flags(e, "user role")
	local := fs.Bool("local", false, "use the local socket on the server (root or the rookery account), not the hub")
	pos, err := words(fs, args, 2, usage)
	if err != nil {
		return err
	}
	if len(pos) != 2 {
		return usagef("usage: rookery %s", usage)
	}
	c, err := userConnect(ctx, e, *local)
	if err != nil {
		return err
	}
	defer c.n.Close()
	a, err := c.find(ctx, pos[0])
	if err != nil {
		return err
	}
	if _, err := c.call(ctx, "set the role of "+accountName(a), "Accounts.setRole",
		c.t.MustStruct("RoleChange", map[string]any{"subject": a["subject"], "role": pos[1]})); err != nil {
		return err
	}
	fmt.Fprintf(e.Stdout, "%s is now %s.\n", accountName(a), pos[1])
	return nil
}

func userReset(ctx context.Context, e *Env, c *userConn, a map[string]any, mail bool) error {
	res, err := c.call(ctx, "reset the password of "+accountName(a), "Accounts.reset",
		c.t.MustStruct("PasswordReset", map[string]any{"subject": a["subject"], "mail": mail}))
	if err != nil {
		return err
	}
	r, err := c.t.Fields("ResetStarted", res)
	if err != nil {
		return err
	}
	if link := sval.String(r, "link"); link != "" {
		fmt.Fprintf(e.Stdout, "Send %s this link to set a new password; it works once:\n  %s\n", accountName(a), link)
	} else {
		fmt.Fprintf(e.Stdout, "The identity provider emails %s a link to set a new password.\n", accountName(a))
	}
	return nil
}

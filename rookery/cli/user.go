package cli

import (
	"context"
	"fmt"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/aiviarium/sparrow/go/node"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/rk"
)

// `rookery user ...`: the identity provider's accounts, through
// rookery.users Directory, for administrators.

const usersFacet = "rookery.users"

// userConn is a session with rookery.users' types.
type userConn struct {
	n *node.Node
	t *sval.Types
}

func userConnect(ctx context.Context, e *Env, local bool) (*userConn, error) {
	n, err := connect(ctx, e, local)
	if err != nil {
		return nil, err
	}
	t, err := facetTypes(n, usersFacet, local)
	if err != nil {
		missing := n.Session() != nil && n.Session().PeerFacet(usersFacet) == nil
		n.Close()
		if missing {
			return nil, fmt.Errorf("this server does not serve %s: rookery serve no longer manages people; manage them at the identity provider", usersFacet)
		}
		return nil, err
	}
	return &userConn{n: n, t: t}, nil
}

func (c *userConn) call(ctx context.Context, what, method string, in any) (any, error) {
	cctx, cancel := context.WithTimeout(ctx, CallTimeout)
	defer cancel()
	res, err := c.n.Call(cctx, usersFacet, method, in)
	if err != nil {
		return nil, callError(what, err)
	}
	return res, nil
}

// accounts lists every account, page by page.
func (c *userConn) accounts(ctx context.Context) ([]map[string]any, error) {
	var out []map[string]any
	var after any
	for {
		res, err := c.call(ctx, "list the accounts", "Directory.accounts", c.t.MustStruct("AccountQuery", map[string]any{"after": after}))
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
	res, err := c.call(ctx, "ask whether people are managed here", "Directory.directory", nil)
	if err != nil {
		return err
	}
	d, err := c.t.Fields("Directory", res)
	if err != nil {
		return err
	}
	if d["available"] != true {
		return fmt.Errorf("%s", sval.String(d, "reason"))
	}
	as, err := c.accounts(ctx)
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(e.Stdout, as)
	}
	tw := tabwriter.NewWriter(e.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tLOGIN\tEMAIL\tSTATE\tLAST SEEN\tSUBJECT")
	for _, a := range as {
		state, seen := fmt.Sprint(a["state"]), "never"
		if a["machine"] == true {
			state += " (service account)"
		}
		if u, ok := a["user"].(map[string]any); ok {
			if u["disabled"] == true {
				state += ", disabled in Rookery"
			}
			if s, ok := u["lastSeenAt"].(string); ok {
				if at, err := time.Parse(time.RFC3339Nano, s); err == nil {
					seen = at.Local().Format("2006-01-02 15:04")
				}
			}
		}
		email, _ := a["email"].(string)
		if email == "" {
			email = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", a["name"], a["login"], email, state, seen, a["subject"])
	}
	return tw.Flush()
}

func runUserInvite(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "user invite")
	name := fs.String("name", "", "their name (required)")
	var groups multiFlag
	fs.Var(&groups, "group", "a Rookery group to put them in (repeatable)")
	mail := fs.Bool("mail", false, "have the identity provider email the invitation, which needs mail (SMTP) set up there; without it a one-time link is printed to pass on")
	local := fs.Bool("local", false, "use the local socket on the server (root or the rookery account), not the hub")
	pos, err := words(fs, args, 1, "user invite EMAIL --name NAME [--group G]... [--mail]")
	if err != nil {
		return err
	}
	if len(pos) != 1 || !strings.Contains(pos[0], "@") {
		return usagef("usage: rookery user invite EMAIL --name NAME [--group G]... [--mail]")
	}
	if strings.TrimSpace(*name) == "" {
		return usagef("--name is required: the name people see")
	}
	c, err := userConnect(ctx, e, *local)
	if err != nil {
		return err
	}
	defer c.n.Close()
	ids := []any{}
	if len(groups) > 0 {
		res, err := c.call(ctx, "list the groups", "Groups.groups", nil)
		if err != nil {
			return err
		}
		have := map[string]any{}
		list, _ := res.([]any)
		for _, g := range list {
			f, err := c.t.Fields("Group", g)
			if err != nil {
				return err
			}
			have[sval.String(f, "name")] = f["id"]
		}
		for _, g := range groups {
			id, ok := have[strings.TrimPrefix(g, "group:")]
			if !ok {
				return fmt.Errorf("there is no group %q", g)
			}
			ids = append(ids, id)
		}
	}
	res, err := c.call(ctx, "invite "+pos[0], "Directory.invite", c.t.MustStruct("Invite", map[string]any{
		"email": pos[0], "name": strings.TrimSpace(*name), "groups": ids, "mail": *mail}))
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
		if _, err := c.call(ctx, verb+" "+fmt.Sprint(a["login"]), "Directory.setActive",
			c.t.MustStruct("SetActive", map[string]any{"subject": a["subject"], "active": active})); err != nil {
			return err
		}
		if active {
			fmt.Fprintf(e.Stdout, "%s may sign in again.\n", a["login"])
		} else {
			fmt.Fprintf(e.Stdout, "%s is deactivated: they cannot sign in, and Rookery refuses their calls.\n", a["login"])
		}
		return nil
	}
}

func userRemove(ctx context.Context, e *Env, c *userConn, a map[string]any, _ bool) error {
	if _, err := c.call(ctx, "remove "+fmt.Sprint(a["login"]), "Directory.remove", a["subject"]); err != nil {
		return err
	}
	fmt.Fprintf(e.Stdout, "Removed %s from the identity provider; Rookery keeps their record, disabled.\n", a["login"])
	return nil
}

func userReset(ctx context.Context, e *Env, c *userConn, a map[string]any, mail bool) error {
	res, err := c.call(ctx, "reset the password of "+fmt.Sprint(a["login"]), "Directory.resetPassword",
		c.t.MustStruct("PasswordReset", map[string]any{"subject": a["subject"], "mail": mail}))
	if err != nil {
		return err
	}
	r, err := c.t.Fields("ResetStarted", res)
	if err != nil {
		return err
	}
	if link := sval.String(r, "link"); link != "" {
		fmt.Fprintf(e.Stdout, "Send %s this link to set a new password; it works once:\n  %s\n", a["login"], link)
	} else {
		fmt.Fprintf(e.Stdout, "The identity provider emails %s a link to set a new password.\n", a["login"])
	}
	return nil
}

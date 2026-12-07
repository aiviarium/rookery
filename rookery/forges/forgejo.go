package forges

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

// forgejo is Gitea's and Forgejo's driver through tea.
type forgejo struct{ p *provider }

func (d *forgejo) forge() string { return "forgejo" }
func (d *forgejo) cli() string   { return "tea" }
func (d *forgejo) env() map[string]string {
	return map[string]string{"NO_COLOR": "1", "GIT_TERMINAL_PROMPT": "0"}
}

// teaLogin is one login tea holds.
type teaLogin struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	User string `json:"user"`
}

// logins reads the logins tea holds.
func (d *forgejo) logins(ctx context.Context) ([]teaLogin, error) {
	out, err := d.p.o.Host.Run(ctx, []string{"tea", "logins", "list", "--output", "json"}, d.env())
	if err != nil {
		return nil, cliFailure(d.cli(), "", err)
	}
	var logins []teaLogin
	if err := json.Unmarshal(out, &logins); err != nil {
		return nil, fmt.Errorf("tea logins: %w", err)
	}
	return logins, nil
}

// loginFor is the login tea holds for a host.
func (d *forgejo) loginFor(ctx context.Context, host string) (teaLogin, error) {
	logins, err := d.logins(ctx)
	if err != nil {
		return teaLogin{}, err
	}
	for _, l := range logins {
		if hostOf(l.URL) == host {
			return l, nil
		}
	}
	return teaLogin{}, notSignedIn(host)
}

func (d *forgejo) accounts(ctx context.Context) ([]account, error) {
	logins, err := d.logins(ctx)
	if err != nil {
		return nil, err
	}
	list := make([]account, 0, len(logins))
	for _, l := range logins {
		host := hostOf(l.URL)
		if host == "" || l.User == "" {
			continue
		}
		list = append(list, account{Forge: d.forge(), Host: host, Login: l.User, CLI: d.cli()})
	}
	return list, nil
}

func (d *forgejo) owners(ctx context.Context, host string) ([]string, error) {
	l, err := d.loginFor(ctx, host)
	if err != nil {
		return nil, err
	}
	names := []string{l.User}
	out, err := d.p.o.Host.Run(ctx, []string{"tea", "organizations", "list", "--login", l.Name, "--output", "json"}, d.env())
	if err != nil {
		return nil, cliFailure(d.cli(), host, err)
	}
	var orgs []struct {
		Username string `json:"username"`
		Name     string `json:"name"`
	}
	if err := json.Unmarshal(out, &orgs); err != nil {
		return nil, fmt.Errorf("tea organizations: %w", err)
	}
	for _, o := range orgs {
		if o.Username != "" {
			names = append(names, o.Username)
		} else if o.Name != "" {
			names = append(names, o.Name)
		}
	}
	return names, nil
}

// teaOwner is a repository's owner, which tea may give as a login or an
// object.
type teaOwner struct {
	Login    string `json:"login"`
	Username string `json:"username"`
	Name     string `json:"name"`
}

func (o *teaOwner) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		return json.Unmarshal(b, &o.Login)
	}
	type plain teaOwner
	var p plain
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*o = teaOwner(p)
	return nil
}

func (o teaOwner) login() string {
	if o.Login != "" {
		return o.Login
	}
	if o.Username != "" {
		return o.Username
	}
	return o.Name
}

// teaRepo is what tea repos list gives.
type teaRepo struct {
	Owner       teaOwner `json:"owner"`
	Name        string   `json:"name"`
	FullName    string   `json:"full_name"`
	Description string   `json:"description"`
	Type        string   `json:"type"`
	SSH         string   `json:"ssh"`
	URL         string   `json:"url"`
	HTMLURL     string   `json:"html_url"`
	Updated     string   `json:"updated"`
}

func (d *forgejo) repositories(ctx context.Context, q query) ([]remote, error) {
	l, err := d.loginFor(ctx, q.Host)
	if err != nil {
		return nil, err
	}
	out, err := d.p.o.Host.Run(ctx, []string{"tea", "repos", "list", "--login", l.Name, "--output", "json",
		"--limit", "1000", "--fields", "owner,name,description,type,ssh,url,updated"}, d.env())
	if err != nil {
		return nil, cliFailure(d.cli(), q.Host, err)
	}
	var list []teaRepo
	if err := json.Unmarshal(out, &list); err != nil {
		return nil, fmt.Errorf("tea repos: %w", err)
	}
	repos := []remote{}
	for _, r := range list {
		owner := r.Owner.login()
		full := r.FullName
		if full == "" && owner != "" && r.Name != "" {
			full = owner + "/" + r.Name
		}
		if !matches(q, owner, full, r.Description) {
			continue
		}
		web := r.URL
		if web == "" {
			web = r.HTMLURL
		}
		repos = append(repos, remote{Forge: d.forge(), Host: q.Host, Owner: owner, Name: r.Name, FullName: full,
			Description: r.Description, Private: strings.EqualFold(r.Type, "private"),
			CloneURL: web + ".git", SSHURL: r.SSH, WebURL: web, UpdatedAt: parseTime(r.Updated)})
		if len(repos) == maxRepositories {
			break
		}
	}
	return repos, nil
}

// hostOf is a login's host name from its URL.
func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err == nil && u.Host != "" {
		return u.Host
	}
	return raw
}

package forges

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// github is the code host's driver through gh.
type github struct{ p *provider }

func (d *github) forge() string { return "github" }
func (d *github) cli() string   { return "gh" }
func (d *github) env() map[string]string {
	return map[string]string{"GH_PROMPT_DISABLED": "1", "GIT_TERMINAL_PROMPT": "0", "NO_COLOR": "1"}
}

// authHosts is gh auth status --json hosts.
type authHosts struct {
	Hosts map[string][]struct {
		Active bool   `json:"active"`
		Host   string `json:"host"`
		Login  string `json:"login"`
		State  string `json:"state"`
	} `json:"hosts"`
}

func (d *github) accounts(ctx context.Context) ([]account, error) {
	out, err := d.p.o.Host.Run(ctx, []string{"gh", "auth", "status", "--json", "hosts"}, d.env())
	var auth authHosts
	if len(out) > 0 && json.Unmarshal(out, &auth) == nil && len(auth.Hosts) > 0 {
		hosts := make([]string, 0, len(auth.Hosts))
		for host := range auth.Hosts {
			hosts = append(hosts, host)
		}
		sort.Strings(hosts)
		var list []account
		for _, host := range hosts {
			var login string
			for _, a := range auth.Hosts[host] {
				if a.Active && a.Login != "" {
					login = a.Login
					break
				}
			}
			if login == "" {
				for _, a := range auth.Hosts[host] {
					if a.Login != "" {
						login = a.Login
						break
					}
				}
			}
			if login != "" {
				list = append(list, account{Forge: d.forge(), Host: host, Login: login, CLI: d.cli()})
			}
		}
		return list, nil
	}
	if err != nil {
		return nil, cliFailure(d.cli(), "", err)
	}
	return nil, fmt.Errorf("%s auth status: %w", d.cli(), errNoOutput)
}

func (d *github) owners(ctx context.Context, host string) ([]string, error) {
	out, err := d.p.o.Host.Run(ctx, []string{"gh", "api", "--hostname", host, "user", "--jq", ".login"}, d.env())
	if err != nil {
		return nil, cliFailure(d.cli(), host, err)
	}
	login := strings.TrimSpace(string(out))
	if login == "" {
		return nil, notSignedIn(host)
	}
	names := []string{login}
	orgs, err := d.p.o.Host.Run(ctx, []string{"gh", "api", "--hostname", host, "--paginate", "user/orgs",
		"--jq", ".[].login"}, d.env())
	if err != nil {
		return nil, cliFailure(d.cli(), host, err)
	}
	for _, l := range strings.Split(string(orgs), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			names = append(names, l)
		}
	}
	return names, nil
}

// ghRepo is what gh api user/repos gives.
type ghRepo struct {
	FullName      string `json:"full_name"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	Private       bool   `json:"private"`
	DefaultBranch string `json:"default_branch"`
	CloneURL      string `json:"clone_url"`
	SSHURL        string `json:"ssh_url"`
	HTMLURL       string `json:"html_url"`
	Owner         struct {
		Login string `json:"login"`
	} `json:"owner"`
	PushedAt  string `json:"pushed_at"`
	UpdatedAt string `json:"updated_at"`
}

func (d *github) repositories(ctx context.Context, q query) ([]remote, error) {
	out, err := d.p.o.Host.Run(ctx, []string{"gh", "api", "--hostname", q.Host, "--paginate",
		"user/repos?per_page=100&sort=pushed&affiliation=owner,collaborator,organization_member"}, d.env())
	if err != nil {
		return nil, cliFailure(d.cli(), q.Host, err)
	}
	repos := []remote{}
	err = decodeArrays(out, func(raw json.RawMessage) bool {
		var r ghRepo
		if json.Unmarshal(raw, &r) != nil {
			return true
		}
		full := r.FullName
		if full == "" && r.Owner.Login != "" && r.Name != "" {
			full = r.Owner.Login + "/" + r.Name
		}
		if !matches(q, r.Owner.Login, full, r.Description) {
			return true
		}
		at := r.PushedAt
		if at == "" {
			at = r.UpdatedAt
		}
		repos = append(repos, remote{Forge: d.forge(), Host: q.Host, Owner: r.Owner.Login, Name: r.Name,
			FullName: full, Description: r.Description, Private: r.Private, DefaultBranch: r.DefaultBranch,
			CloneURL: r.CloneURL, SSHURL: r.SSHURL, WebURL: r.HTMLURL, UpdatedAt: parseTime(at)})
		return len(repos) < maxRepositories
	})
	if err != nil {
		return nil, fmt.Errorf("%s repositories: %w", d.cli(), err)
	}
	return repos, nil
}

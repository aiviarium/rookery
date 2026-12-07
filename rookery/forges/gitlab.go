package forges

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// gitlab is the code host's driver through glab.
type gitlab struct{ p *provider }

func (d *gitlab) forge() string { return "gitlab" }
func (d *gitlab) cli() string   { return "glab" }
func (d *gitlab) env() map[string]string {
	return map[string]string{"GLAB_NO_PROMPT": "1", "NO_PROMPT": "1", "GIT_TERMINAL_PROMPT": "0", "NO_COLOR": "1"}
}

// signedIn is the line glab auth status prints for each host it holds.
var signedIn = regexp.MustCompile(`Logged in to ([^\s]+) as ([^\s]+)`)

func (d *gitlab) accounts(ctx context.Context) ([]account, error) {
	out, err := d.p.o.Host.Run(ctx, []string{"glab", "auth", "status"}, d.env())
	if err != nil && len(out) == 0 {
		return nil, cliFailure(d.cli(), "", err)
	}
	var list []account
	for _, m := range signedIn.FindAllStringSubmatch(string(out), -1) {
		list = append(list, account{Forge: d.forge(), Host: m[1], Login: m[2], CLI: d.cli()})
	}
	return list, nil
}

// glabUser is what glab api user gives.
type glabUser struct {
	Username string `json:"username"`
}

func (d *gitlab) owners(ctx context.Context, host string) ([]string, error) {
	out, err := d.p.o.Host.Run(ctx, []string{"glab", "api", "--hostname", host, "user"}, d.env())
	if err != nil {
		return nil, cliFailure(d.cli(), host, err)
	}
	var user glabUser
	if err := json.Unmarshal(out, &user); err != nil {
		return nil, fmt.Errorf("%s user: %w", d.cli(), err)
	}
	if user.Username == "" {
		return nil, notSignedIn(host)
	}
	names := []string{user.Username}
	out, err = d.p.o.Host.Run(ctx, []string{"glab", "api", "--hostname", host, "--paginate",
		"groups?min_access_level=10&per_page=100"}, d.env())
	if err != nil {
		return nil, cliFailure(d.cli(), host, err)
	}
	var groups []struct {
		FullPath string `json:"full_path"`
	}
	err = decodeArrays(out, func(raw json.RawMessage) bool {
		var g struct {
			FullPath string `json:"full_path"`
		}
		if json.Unmarshal(raw, &g) == nil && g.FullPath != "" {
			groups = append(groups, g)
		}
		return true
	})
	if err != nil {
		return nil, fmt.Errorf("%s groups: %w", d.cli(), err)
	}
	for _, g := range groups {
		names = append(names, g.FullPath)
	}
	return names, nil
}

// glRepo is what glab api projects gives.
type glRepo struct {
	PathWithNamespace string `json:"path_with_namespace"`
	Namespace         struct {
		FullPath string `json:"full_path"`
	} `json:"namespace"`
	Path           string `json:"path"`
	Description    string `json:"description"`
	Visibility     string `json:"visibility"`
	DefaultBranch  string `json:"default_branch"`
	HTTPURL        string `json:"http_url_to_repo"`
	SSHURL         string `json:"ssh_url_to_repo"`
	WebURL         string `json:"web_url"`
	LastActivityAt string `json:"last_activity_at"`
}

func (d *gitlab) repositories(ctx context.Context, q query) ([]remote, error) {
	out, err := d.p.o.Host.Run(ctx, []string{"glab", "api", "--hostname", q.Host, "--paginate",
		"projects?membership=true&per_page=100&order_by=last_activity_at"}, d.env())
	if err != nil {
		return nil, cliFailure(d.cli(), q.Host, err)
	}
	repos := []remote{}
	err = decodeArrays(out, func(raw json.RawMessage) bool {
		var r glRepo
		if json.Unmarshal(raw, &r) != nil {
			return true
		}
		full := r.PathWithNamespace
		owner := r.Namespace.FullPath
		name := r.Path
		if full == "" && owner != "" && name != "" {
			full = owner + "/" + name
		}
		if owner == "" && name != "" {
			owner = strings.TrimSuffix(full, "/"+name)
		}
		if !matches(q, owner, full, r.Description) {
			return true
		}
		repos = append(repos, remote{Forge: d.forge(), Host: q.Host, Owner: owner, Name: name, FullName: full,
			Description: r.Description, Private: r.Visibility != "public", DefaultBranch: r.DefaultBranch,
			CloneURL: r.HTTPURL, SSHURL: r.SSHURL, WebURL: r.WebURL, UpdatedAt: parseTime(r.LastActivityAt)})
		return len(repos) < maxRepositories
	})
	if err != nil {
		return nil, fmt.Errorf("%s repositories: %w", d.cli(), err)
	}
	return repos, nil
}

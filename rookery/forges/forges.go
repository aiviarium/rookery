// Package forges is rookery.forges@1: the code hosts an agent account is
// signed in to through their official CLIs, their owners and repositories,
// and cloning a repository into the agent's file roots. Every CLI and git
// run through a Host, as the agent, and no token leaves the CLI.
package forges

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"

	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
)

// Host is where the facet runs the CLIs and git.
type Host interface {
	// Run runs a program as the agent and answers its standard output.
	Run(ctx context.Context, argv []string, env map[string]string) ([]byte, error)
	// Stream runs a program as the agent, giving each line of its output
	// to line.
	Stream(ctx context.Context, argv []string, env map[string]string, line func(string)) error
	// Locate checks a path against the agent's file roots and answers the
	// absolute folder it names.
	Locate(path string) (string, error)
	// Has reports whether a program is on the agent's PATH.
	Has(cli string) bool
}

// Options are a provider's.
type Options struct {
	Host Host
	// Wire turns the Host's own errors into errors for the caller; nil
	// leaves them as they are.
	Wire func(error) error
}

type provider struct {
	o Options
	t *sval.Types
	// now is the clock the clone's progress rate is kept by.
	now func() time.Time
}

// Facet is the provider's rookery.forges@1 facet, published under name.
func Facet(name string, o Options) (*node.Facet, error) {
	return newProvider(o).facet(name)
}

func newProvider(o Options) *provider {
	if o.Wire == nil {
		o.Wire = func(err error) error { return err }
	}
	return &provider{o: o, now: time.Now}
}

// facet binds the provider's handlers and publishes them under name.
func (p *provider) facet(name string) (*node.Facet, error) {
	p.t = sval.New(conform.Facet(interfaces.Forges, name))
	return conform.Bind(interfaces.Forges, name, map[string]session.Handler{
		"Forges.accounts":     p.handler("", p.accounts),
		"Forges.owners":       p.handler("ForgeHost", p.owners),
		"Forges.repositories": p.handler("RepoQuery", p.repositories),
		"Forges.clone":        p.handler("Clone", p.clone),
	})
}

// handler reads a call's input as typ, or none for "", and wires its error.
func (p *provider) handler(typ string, body func(ctx context.Context, call *session.ServerCall, in map[string]any) (any, error)) session.Handler {
	return session.HandlerFunc(func(ctx context.Context, call *session.ServerCall) (any, error) {
		var in map[string]any
		if typ != "" {
			v, err := call.Input()
			if err != nil {
				return nil, err
			}
			if in, err = p.t.Fields(typ, v); err != nil {
				return nil, err
			}
		}
		out, err := body(ctx, call, in)
		return out, p.wire(err)
	})
}

func (p *provider) wire(err error) error {
	if err == nil {
		return nil
	}
	var se *session.Error
	if errors.As(err, &se) {
		return err
	}
	switch {
	case errors.Is(err, context.Canceled):
		return session.Errorf(status.Cancelled, "cancelled")
	case errors.Is(err, context.DeadlineExceeded):
		return session.Errorf(status.DeadlineExceeded, "timed out")
	case errors.Is(err, fs.ErrNotExist):
		return session.Errorf(status.NotFound, "%v", err)
	case errors.Is(err, fs.ErrPermission):
		return session.Errorf(status.PermissionDenied, "%v", err)
	}
	return p.o.Wire(err)
}

// drivers are the code hosts, one per official CLI.
func (p *provider) drivers() []driver {
	return []driver{&github{p: p}, &gitlab{p: p}, &forgejo{p: p}}
}

// driver is the driver of a forge kind, or invalid_argument when there is none.
func (p *provider) driver(forge string) (driver, error) {
	for _, d := range p.drivers() {
		if d.forge() == forge {
			return d, nil
		}
	}
	return nil, session.Errorf(status.InvalidArgument, "%q is not a code host: github, gitlab or forgejo", forge)
}

// driver is one code host's official CLI.
type driver interface {
	forge() string
	cli() string
	env() map[string]string
	accounts(ctx context.Context) ([]account, error)
	owners(ctx context.Context, host string) ([]string, error)
	repositories(ctx context.Context, q query) ([]remote, error)
}

// account is a host an installed CLI is signed in to.
type account struct {
	Forge, Host, Login, CLI string
}

// query is what to list of a code host's repositories.
type query struct {
	Forge, Host, Owner, Search string
}

// remote is a repository on a code host.
type remote struct {
	Forge, Host, Owner, Name, FullName string
	Description                        string
	Private                            bool
	DefaultBranch, CloneURL, SSHURL    string
	WebURL                             string
	UpdatedAt                          *time.Time
}

// maxRepositories is the most one listing answers.
const maxRepositories = 1000

// errNoOutput is a CLI that answered nothing.
var errNoOutput = errors.New("no output")

// accounts lists every installed CLI's signed-in hosts.
func (p *provider) accounts(ctx context.Context, _ *session.ServerCall, _ map[string]any) (any, error) {
	out := []any{}
	for _, d := range p.drivers() {
		if !p.o.Host.Has(d.cli()) {
			continue
		}
		as, err := d.accounts(ctx)
		if err != nil {
			// A CLI nobody is signed in to has nothing to list; a broken
			// one leaves the others' accounts answerable.
			continue
		}
		for _, a := range as {
			out = append(out, p.t.MustStruct("ForgeAccount", map[string]any{
				"forge": a.Forge, "host": a.Host, "login": a.Login, "cli": a.CLI,
			}))
		}
	}
	return out, nil
}

// owners lists a signed-in account's login and organisations or groups.
func (p *provider) owners(ctx context.Context, _ *session.ServerCall, in map[string]any) (any, error) {
	q := query{Forge: sval.String(in, "forge"), Host: sval.String(in, "host")}
	d, err := p.checked(q)
	if err != nil {
		return nil, err
	}
	names, err := d.owners(ctx, q.Host)
	if err != nil {
		return nil, err
	}
	out := make([]any, len(names))
	for i, n := range names {
		out[i] = n
	}
	return out, nil
}

// repositories lists a signed-in account's repositories.
func (p *provider) repositories(ctx context.Context, _ *session.ServerCall, in map[string]any) (any, error) {
	q := query{Forge: sval.String(in, "forge"), Host: sval.String(in, "host"),
		Owner: sval.String(in, "owner"), Search: sval.String(in, "search")}
	d, err := p.checked(q)
	if err != nil {
		return nil, err
	}
	repos, err := d.repositories(ctx, q)
	if err != nil {
		return nil, err
	}
	out := make([]any, len(repos))
	for i, r := range repos {
		m := map[string]any{"forge": r.Forge, "host": r.Host, "owner": r.Owner, "name": r.Name,
			"fullName": r.FullName, "private": r.Private, "cloneUrl": r.CloneURL, "webUrl": r.WebURL}
		if r.Description != "" {
			m["description"] = r.Description
		}
		if r.DefaultBranch != "" {
			m["defaultBranch"] = r.DefaultBranch
		}
		if r.SSHURL != "" {
			m["sshUrl"] = r.SSHURL
		}
		if r.UpdatedAt != nil {
			m["updatedAt"] = *r.UpdatedAt
		}
		out[i] = p.t.MustStruct("RemoteRepo", m)
	}
	return out, nil
}

// checked finds the forge's driver and checks the host and its CLI.
func (p *provider) checked(q query) (driver, error) {
	d, err := p.driver(q.Forge)
	if err != nil {
		return nil, err
	}
	if q.Host == "" {
		return nil, session.Errorf(status.InvalidArgument, "a code host's host name is required")
	}
	if strings.HasPrefix(q.Host, "-") {
		return nil, session.Errorf(status.InvalidArgument, "%q is not a host name", q.Host)
	}
	if !p.o.Host.Has(d.cli()) {
		return nil, notInstalled(d.cli())
	}
	return d, nil
}

// notInstalled refuses a method of a CLI that is not on the host.
func notInstalled(cli string) error {
	return session.Errorf(status.FailedPrecondition, "%s is not installed on this machine", cli)
}

// notSignedIn refuses a host whose CLI holds no sign-in.
func notSignedIn(host string) error {
	return session.Errorf(status.FailedPrecondition, "not signed in to %s", host)
}

// cliFailure maps a CLI's error to the caller's: no sign-in for the host, or
// what the CLI said.
func cliFailure(cli, host string, err error) error {
	if err == nil {
		return nil
	}
	s := strings.ToLower(err.Error())
	for _, m := range []string{"not logged in", "not signed in", "not authenticated", "authentication required",
		"unauthenticated", "unauthorized", "401", "gh auth login", "glab auth login", "tea login"} {
		if strings.Contains(s, m) {
			return notSignedIn(host)
		}
	}
	return session.Errorf(status.FailedPrecondition, "%s: %v", cli, err)
}

// matches filters a repository by owner, case-insensitively, and by a text
// in its full name or description.
func matches(q query, owner, fullName, description string) bool {
	if q.Owner != "" && !strings.EqualFold(q.Owner, owner) {
		return false
	}
	if q.Search != "" {
		s := strings.ToLower(q.Search)
		if !strings.Contains(strings.ToLower(fullName), s) && !strings.Contains(strings.ToLower(description), s) {
			return false
		}
	}
	return true
}

// parseTime reads a code host's timestamp; an empty or unreadable one is
// absent.
func parseTime(s string) *time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05Z0700", "2006-01-02 15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			t = t.UTC()
			return &t
		}
	}
	return nil
}

// decodeArrays walks a CLI's output of one JSON array after another, as
// paginated output gives it, and gives each element to fn, which answers
// false to stop.
func decodeArrays(data []byte, fn func(json.RawMessage) bool) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	for {
		var page []json.RawMessage
		if err := dec.Decode(&page); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		for _, raw := range page {
			if !fn(raw) {
				return nil
			}
		}
	}
}

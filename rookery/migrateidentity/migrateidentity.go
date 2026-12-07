// Package migrateidentity moves the people of the Zitadel that an earlier
// release installed into the built-in issuer, keeping each person's
// subject so that every principal, grant and record that names them stays
// the same. It is the part of the migration that rookery serve does: it
// reads the people, imports them and keeps their invites. Stopping the
// stack and switching the server to the issuer is the upgrade unit's, as
// root.
package migrateidentity

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/issuer"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/zitadelread"
)

// Importer is the built-in issuer, as the move uses it.
type Importer interface {
	Accounts(ctx context.Context, limit int, after string) ([]rk.Account, string, error)
	Import(ctx context.Context, in issuer.Imported, by string) (rk.Link, error)
}

// Mover reads the stack's people and imports them.
type Mover struct {
	// Read lists the people of Rookery's project at the Zitadel.
	Read func(ctx context.Context) ([]zitadelread.Account, error)
	// Issuer opens the built-in issuer that takes them, once Zitadel has
	// answered: the move touches nothing before that.
	Issuer func(ctx context.Context) (Importer, error)
	// InvitesFile keeps their invites, readable by root and the rookery
	// account only.
	InvitesFile string
	// Docker says the server runs as a Compose project, whose identity
	// stack the upgrade unit cannot move: Move refuses before it reads
	// anyone.
	Docker bool
	// Now is the time (default time.Now).
	Now func() time.Time
}

// Invite is the link that sets one imported person's first credential.
type Invite struct {
	Subject string    `json:"subject"`
	Name    string    `json:"name"`
	Login   string    `json:"login"`
	Email   string    `json:"email,omitempty"`
	Role    string    `json:"role"`
	Link    string    `json:"link"`
	Expires time.Time `json:"expires"`
}

// File is what InvitesFile holds: the invites of every run of the move
// that has not ended, and how the last run went, which is what its job
// answers when a restart cut it short.
type File struct {
	Invites  []Invite `json:"invites"`
	Imported int      `json:"imported,omitempty"`
	Skipped  int      `json:"skipped,omitempty"`
}

// Problem is something that stops the move before it changes anything,
// with what to do about it.
type Problem struct{ What, Fix string }

// Problems are what Move found; it changed nothing.
type Problems []Problem

func (p Problems) Error() string {
	var b strings.Builder
	b.WriteString("the move cannot start:")
	for _, x := range p {
		fmt.Fprintf(&b, "\n  %s: %s", x.What, x.Fix)
	}
	return b.String()
}

// Move imports every person that is not imported yet, and answers each
// one's invite, those made by an earlier run that have not ended too. It
// changes nothing when it finds a problem: the server is a Compose
// project, Zitadel does not answer, two people share a login, or a login
// belongs to an account the issuer has already.
func (m *Mover) Move(ctx context.Context, by string, log func(level, text string)) (*Result, error) {
	now := time.Now
	if m.Now != nil {
		now = m.Now
	}
	if m.Docker {
		return nil, Problems{{"the server runs as a Docker Compose project, whose identity stack the upgrade unit does not move",
			"nothing was changed; keep the stack for now, or move the people with a new install of the built-in issuer"}}
	}
	people, err := m.Read(ctx)
	if err != nil {
		return nil, Problems{{"Zitadel cannot be read: " + err.Error(), "check that the identity stack runs (docker ps) and that its key file is readable by the rookery account, then run the migration again"}}
	}
	if len(people) == 0 {
		return nil, Problems{{"Rookery's project at Zitadel has no people", "nothing is left to move: the server can serve the built-in issuer as installed, with `rookery server install`"}}
	}
	iss, err := m.Issuer(ctx)
	if err != nil {
		return nil, fmt.Errorf("opening the built-in issuer: %w", err)
	}
	have, err := accounts(ctx, iss)
	if err != nil {
		return nil, err
	}
	if p := problems(people, have); len(p) > 0 {
		return nil, p
	}
	if !slices.ContainsFunc(people, func(a zitadelread.Account) bool { return a.Role == zitadelread.RoleAdmin }) {
		log(rk.LogWarn, "no person of the project is an administrator: the first administrator's invite, which the server keeps while there is none, is the way in after the move")
	}
	file, err := m.read()
	if err != nil {
		return nil, err
	}
	// Invites that have ended are of no use: the person is imported, and
	// an administrator's reset makes a new one.
	file.Invites = slices.DeleteFunc(file.Invites, func(i Invite) bool { return !i.Expires.After(now()) })
	res := &Result{}
	for _, p := range people {
		link, err := iss.Import(ctx, issuer.Imported{Subject: p.Subject, Name: p.Name, Login: p.Login, Email: p.Email, Role: p.Role}, by)
		if errors.Is(err, issuer.ErrImported) {
			res.Skipped++
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("importing %s: %w; the %d people before were imported, and a second run skips them", p.Login, err, len(res.New))
		}
		inv := Invite{Subject: p.Subject, Name: p.Name, Login: strings.ToLower(strings.TrimSpace(p.Login)), Email: p.Email, Role: p.Role, Link: link.URL, Expires: link.Expires}
		file.Invites = append(slices.DeleteFunc(file.Invites, func(i Invite) bool { return i.Subject == p.Subject }), inv)
		res.New = append(res.New, inv)
		// Kept as it is made: a link is shown once, and the run may stop.
		if err := config.Write(m.InvitesFile, file, 0o600); err != nil {
			return nil, fmt.Errorf("keeping the invites in %s: %w", m.InvitesFile, err)
		}
	}
	res.Invites, res.Imported = file.Invites, len(res.New)
	file.Imported, file.Skipped = res.Imported, res.Skipped
	if err := config.Write(m.InvitesFile, file, 0o600); err != nil {
		return nil, fmt.Errorf("keeping the invites in %s: %w", m.InvitesFile, err)
	}
	log(rk.LogInfo, fmt.Sprintf("imported %d people, skipped %d that were imported before; their invites are in %s", res.Imported, res.Skipped, m.InvitesFile))
	return res, nil
}

// Migrate is Move, answering what a job answers.
func (m *Mover) Migrate(ctx context.Context, by string, log func(level, text string)) (rk.Values, error) {
	res, err := m.Move(ctx, by, log)
	if err != nil {
		return nil, err
	}
	return res.Values(m.InvitesFile), nil
}

// Result is what a run of Move did.
type Result struct {
	// New are the invites this run made, Invites all that have not ended
	// (those of an earlier run included), Imported how many people it
	// imported and Skipped the people imported before.
	New, Invites      []Invite
	Imported, Skipped int
}

// Values is the result as a job answers it.
func (r *Result) Values(file string) rk.Values {
	list := make([]any, 0, len(r.Invites))
	for _, i := range r.Invites {
		list = append(list, rk.Values{"subject": i.Subject, "name": i.Name, "login": i.Login, "email": i.Email, "role": i.Role, "link": i.Link, "expires": i.Expires.UTC().Format(time.RFC3339)})
	}
	return rk.Values{"invites": list, "imported": int64(r.Imported), "skipped": int64(r.Skipped), "file": file}
}

// Kept is what the last run of the move left in file: the invites that have
// not ended, and how it went. A job that a restart cut short answers it,
// once the server serves the issuer and Zitadel is gone. A file that is not
// there is a run that kept nothing.
func Kept(file string, now func() time.Time) (*Result, error) {
	m := Mover{InvitesFile: file}
	f, err := m.read()
	if err != nil {
		return nil, err
	}
	if now == nil {
		now = time.Now
	}
	f.Invites = slices.DeleteFunc(f.Invites, func(i Invite) bool { return !i.Expires.After(now()) })
	return &Result{Invites: f.Invites, Imported: f.Imported, Skipped: f.Skipped}, nil
}

// KeptValues is Kept as a job answers it.
func KeptValues(file string) (rk.Values, error) {
	r, err := Kept(file, nil)
	if err != nil {
		return nil, err
	}
	return r.Values(file), nil
}

// read is the invites file as it is, or empty.
func (m *Mover) read() (*File, error) {
	var f File
	if err := config.Read(m.InvitesFile, &f); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &File{}, nil
		}
		return nil, fmt.Errorf("reading the invites in %s: %w", m.InvitesFile, err)
	}
	return &f, nil
}

// accounts lists the issuer's.
func accounts(ctx context.Context, iss Importer) ([]rk.Account, error) {
	var all []rk.Account
	for after := ""; ; {
		as, next, err := iss.Accounts(ctx, 200, after)
		if err != nil {
			return nil, fmt.Errorf("listing the built-in issuer's accounts: %w", err)
		}
		all = append(all, as...)
		if next == "" {
			return all, nil
		}
		after = next
	}
}

// problems are what stops a move: a login that is empty or that two people
// have, or that an account of the issuer has with another subject.
func problems(people []zitadelread.Account, have []rk.Account) Problems {
	var out Problems
	login := func(s string) string { return strings.ToLower(strings.TrimSpace(s)) }
	owner := map[string]string{}
	for _, a := range have {
		owner[login(a.Login)] = a.Subject
	}
	seen := map[string]string{}
	for _, p := range people {
		l := login(p.Login)
		switch other, dup := seen[l]; {
		case l == "":
			out = append(out, Problem{"the person " + p.Subject + " has no login", "give them one at Zitadel, then run the migration again"})
		case dup:
			out = append(out, Problem{fmt.Sprintf("the people %s and %s share the login %s", other, p.Subject, l), "rename one of them at Zitadel, then run the migration again"})
		case owner[l] != "" && owner[l] != p.Subject:
			out = append(out, Problem{fmt.Sprintf("the login %s is taken by another account of the built-in issuer", l), "remove that account with `rookery user`, or rename the person at Zitadel, then run the migration again"})
		}
		seen[l] = p.Subject
	}
	return out
}

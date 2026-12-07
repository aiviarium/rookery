package migrateidentity

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/issuer"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/zitadelread"
)

// fake is an issuer that keeps what it is given, as the built-in one does:
// a subject twice is ErrImported and a login that another account has is
// rk.ErrExists.
type fake struct {
	accounts []rk.Account
	failAt   string
}

func (f *fake) Accounts(ctx context.Context, limit int, after string) ([]rk.Account, string, error) {
	if after != "" {
		return nil, "", nil
	}
	return f.accounts, "", nil
}

func (f *fake) Import(ctx context.Context, in issuer.Imported, by string) (rk.Link, error) {
	if in.Login == f.failAt {
		return rk.Link{}, errors.New("the store is gone")
	}
	for _, a := range f.accounts {
		if a.Subject == in.Subject {
			return rk.Link{}, issuer.ErrImported
		}
	}
	f.accounts = append(f.accounts, rk.Account{Subject: in.Subject, Name: in.Name, Login: strings.ToLower(in.Login), Email: in.Email, Role: in.Role})
	return rk.Link{URL: "https://login.example.test/invite#" + in.Subject, Expires: time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)}, nil
}

var people = []zitadelread.Account{
	{Subject: "281474976710656", Name: "Ada Example", Login: "ada@example.test", Email: "ada@example.test", Role: "admin"},
	{Subject: "281474976710657", Name: "Bo Example", Login: "bo@example.test", Role: "member"},
	{Subject: "281474976710658", Name: "Cy Example", Login: "cy@example.test", Role: "ops"},
}

func mover(t *testing.T, f *fake, read []zitadelread.Account) *Mover {
	t.Helper()
	now := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	return &Mover{
		Read:        func(context.Context) ([]zitadelread.Account, error) { return read, nil },
		Issuer:      func(context.Context) (Importer, error) { return f, nil },
		InvitesFile: filepath.Join(t.TempDir(), "migrate-invites.json"),
		Now:         func() time.Time { return now },
	}
}

func quiet(string, string) {}

// Every person is imported with their subject, and each invite is kept in a
// file only the owner reads, as it is made.
func TestMoveImportsEveryone(t *testing.T) {
	f := &fake{}
	m := mover(t, f, people)
	res, err := m.Move(context.Background(), "user:test", quiet)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.New) != 3 || res.Skipped != 0 || len(res.Invites) != 3 {
		t.Fatalf("result: %+v", res)
	}
	for i, p := range people {
		if f.accounts[i].Subject != p.Subject || f.accounts[i].Role != p.Role {
			t.Fatalf("account %d: %+v", i, f.accounts[i])
		}
		if res.New[i].Subject != p.Subject || !strings.HasSuffix(res.New[i].Link, "#"+p.Subject) {
			t.Fatalf("invite %d: %+v", i, res.New[i])
		}
	}
	fi, err := os.Stat(m.InvitesFile)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("the invites file: %v, %v", fi, err)
	}
	var kept File
	if err := config.Read(m.InvitesFile, &kept); err != nil || len(kept.Invites) != 3 {
		t.Fatalf("the file holds %+v, %v", kept, err)
	}
}

// A second run skips the people the first imported and answers the invites
// that are still good, and a new person of the stack is imported.
func TestMoveSkipsWhatIsImported(t *testing.T) {
	f := &fake{}
	m := mover(t, f, people[:2])
	if _, err := m.Move(context.Background(), "user:test", quiet); err != nil {
		t.Fatal(err)
	}
	m.Read = func(context.Context) ([]zitadelread.Account, error) { return people, nil }
	res, err := m.Move(context.Background(), "user:test", quiet)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.New) != 1 || res.New[0].Subject != people[2].Subject || res.Skipped != 2 || len(res.Invites) != 3 || len(f.accounts) != 3 {
		t.Fatalf("result: %+v, accounts %d", res, len(f.accounts))
	}
	// A third run changes nothing.
	again, err := m.Move(context.Background(), "user:test", quiet)
	if err != nil || len(again.New) != 0 || again.Skipped != 3 || len(again.Invites) != 3 {
		t.Fatalf("third run: %+v, %v", again, err)
	}
}

// An invite that has ended is dropped from the file, and the person it was
// for stays imported.
func TestMoveDropsEndedInvites(t *testing.T) {
	f := &fake{}
	m := mover(t, f, people[:1])
	if _, err := m.Move(context.Background(), "user:test", quiet); err != nil {
		t.Fatal(err)
	}
	m.Now = func() time.Time { return time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC) }
	res, err := m.Move(context.Background(), "user:test", quiet)
	if err != nil || len(res.Invites) != 0 || res.Skipped != 1 {
		t.Fatalf("result: %+v, %v", res, err)
	}
}

// A server that runs as a Compose project is refused before anyone is read
// or imported, and the issuer is not even opened.
func TestMoveRefusesADockerProject(t *testing.T) {
	f := &fake{}
	m := mover(t, f, people)
	m.Docker = true
	m.Read = func(context.Context) ([]zitadelread.Account, error) { t.Fatal("Zitadel was read"); return nil, nil }
	m.Issuer = func(context.Context) (Importer, error) { t.Fatal("the issuer was opened"); return nil, nil }
	_, err := m.Move(context.Background(), "user:test", quiet)
	var ps Problems
	if !errors.As(err, &ps) || len(ps) != 1 || !strings.Contains(ps[0].What, "Docker Compose project") || !strings.Contains(ps[0].Fix, "nothing was changed") {
		t.Fatalf("error: %v", err)
	}
	if len(f.accounts) != 0 {
		t.Fatalf("imported %+v", f.accounts)
	}
	if _, err := os.Stat(m.InvitesFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the invites file: %v", err)
	}
}

// What a run left in its file is what a job that a restart cut short
// answers: the invites that have not ended, and how the run went. A file
// that is not there is a run that kept nothing.
func TestKeptIsWhatTheRunLeft(t *testing.T) {
	f := &fake{}
	m := mover(t, f, people)
	if _, err := m.Move(context.Background(), "user:test", quiet); err != nil {
		t.Fatal(err)
	}
	m.Read = func(context.Context) ([]zitadelread.Account, error) { return people[:2], nil }
	ran, err := m.Move(context.Background(), "user:test", quiet)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Kept(m.InvitesFile, m.Now)
	if err != nil || len(got.Invites) != 3 || got.Imported != 0 || got.Skipped != 2 {
		t.Fatalf("kept: %+v, %v", got, err)
	}
	if v := got.Values(m.InvitesFile); v["imported"] != int64(0) || v["skipped"] != int64(2) || len(v["invites"].([]any)) != len(ran.Invites) {
		t.Fatalf("values: %+v", v)
	}
	late := func() time.Time { return time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC) }
	if got, err := Kept(m.InvitesFile, late); err != nil || len(got.Invites) != 0 {
		t.Fatalf("kept after the invites ended: %+v, %v", got, err)
	}
	if got, err := Kept(filepath.Join(t.TempDir(), "none.json"), nil); err != nil || len(got.Invites) != 0 {
		t.Fatalf("kept without a file: %+v, %v", got, err)
	}
}

// What stops the move says so before anything is imported.
func TestMoveStopsOnProblems(t *testing.T) {
	dup := append(slices.Clone(people), zitadelread.Account{Subject: "281474976710659", Name: "Dee", Login: "BO@example.test", Role: "member"})
	noLogin := append(slices.Clone(people), zitadelread.Account{Subject: "281474976710660", Name: "Eve"})
	for name, c := range map[string]struct {
		read  []zitadelread.Account
		have  []rk.Account
		cause string
	}{
		"two people share a login":   {dup, nil, "share the login bo@example.test"},
		"a person has no login":      {noLogin, nil, "has no login"},
		"a login of another account": {people, []rk.Account{{Subject: "other", Login: "Cy@Example.test"}}, "taken by another account"},
		"nobody is left":             {nil, nil, "has no people"},
	} {
		t.Run(name, func(t *testing.T) {
			f := &fake{accounts: c.have}
			m := mover(t, f, c.read)
			_, err := m.Move(context.Background(), "user:test", quiet)
			var p Problems
			if !errors.As(err, &p) || !strings.Contains(err.Error(), c.cause) {
				t.Fatalf("error: %v", err)
			}
			if len(f.accounts) != len(c.have) {
				t.Fatalf("accounts were imported: %+v", f.accounts)
			}
			if _, err := os.Stat(m.InvitesFile); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("an invites file was written: %v", err)
			}
		})
	}
}

// A person who is already imported does not clash with themself.
func TestMoveLoginOfTheSameSubjectIsNoProblem(t *testing.T) {
	f := &fake{accounts: []rk.Account{{Subject: people[0].Subject, Login: "ada@example.test"}}}
	m := mover(t, f, people)
	res, err := m.Move(context.Background(), "user:test", quiet)
	if err != nil || res.Skipped != 1 || len(res.New) != 2 {
		t.Fatalf("result: %+v, %v", res, err)
	}
}

// When Zitadel cannot be read the issuer is not opened and nothing changes.
func TestMoveWhenZitadelIsDown(t *testing.T) {
	m := mover(t, &fake{}, nil)
	m.Read = func(context.Context) ([]zitadelread.Account, error) { return nil, errors.New("connection refused") }
	m.Issuer = func(context.Context) (Importer, error) { t.Fatal("the issuer was opened"); return nil, nil }
	_, err := m.Move(context.Background(), "user:test", quiet)
	var p Problems
	if !errors.As(err, &p) || !strings.Contains(err.Error(), "connection refused") {
		t.Fatalf("error: %v", err)
	}
}

// An import that fails part-way says how many were imported, and the
// invites of those are in the file, so a second run goes on from there.
func TestMoveStopsPartWay(t *testing.T) {
	f := &fake{failAt: "cy@example.test"}
	m := mover(t, f, people)
	_, err := m.Move(context.Background(), "user:test", quiet)
	if err == nil || !strings.Contains(err.Error(), "the 2 people before were imported") {
		t.Fatalf("error: %v", err)
	}
	var kept File
	if err := config.Read(m.InvitesFile, &kept); err != nil || len(kept.Invites) != 2 {
		t.Fatalf("the file holds %+v, %v", kept, err)
	}
	f.failAt = ""
	res, err := m.Move(context.Background(), "user:test", quiet)
	if err != nil || len(res.New) != 1 || res.Skipped != 2 || len(res.Invites) != 3 {
		t.Fatalf("second run: %+v, %v", res, err)
	}
}

// A move with no administrator among the people warns, because the first
// administrator's invite is the way in.
func TestMoveWarnsWithoutAnAdministrator(t *testing.T) {
	var warned []string
	m := mover(t, &fake{}, people[1:])
	if _, err := m.Move(context.Background(), "user:test", func(level, text string) {
		if level == rk.LogWarn {
			warned = append(warned, text)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if len(warned) != 1 || !strings.Contains(warned[0], "administrator") {
		t.Fatalf("warnings: %q", warned)
	}
}

// The job's answer holds each invite and the counts, in the shape the
// interface names.
func TestValues(t *testing.T) {
	m := mover(t, &fake{}, people[:1])
	v, err := m.Migrate(context.Background(), "user:test", quiet)
	if err != nil {
		t.Fatal(err)
	}
	list, _ := v["invites"].([]any)
	if len(list) != 1 || v["imported"] != int64(1) || v["skipped"] != int64(0) || v["file"] != m.InvitesFile {
		t.Fatalf("values: %+v", v)
	}
	inv, _ := list[0].(rk.Values)
	if inv["subject"] != people[0].Subject || inv["role"] != "admin" || inv["expires"] != "2026-12-14T00:00:00Z" || !strings.Contains(inv["link"].(string), "#") {
		t.Fatalf("invite: %+v", inv)
	}
}

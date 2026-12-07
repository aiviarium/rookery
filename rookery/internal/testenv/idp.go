package testenv

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/aiviarium/rookery/rookery/rk"
)

// IdentityProvider is an rk.IdentityProvider that keeps its accounts in memory, with
// the subjects s1, s2... for those invited; its links are on id.example.test.
type IdentityProvider struct {
	mu sync.Mutex
	// People are the accounts, to start with some.
	People []rk.Account
	next   int
}

func (*IdentityProvider) Name() string { return "Fake" }

func (p *IdentityProvider) find(sub string) (*rk.Account, error) {
	for i := range p.People {
		if p.People[i].Subject == sub {
			return &p.People[i], nil
		}
	}
	return nil, fmt.Errorf("account %s: %w", sub, rk.ErrNotFound)
}

func (p *IdentityProvider) Accounts(_ context.Context, limit int, after string) ([]rk.Account, string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	start := 0
	if after != "" {
		_, _ = fmt.Sscan(after, &start)
	}
	end := len(p.People)
	if limit > 0 && start+limit < end {
		end = start + limit
	}
	next := ""
	if end < len(p.People) {
		next = fmt.Sprint(end)
	}
	return append([]rk.Account(nil), p.People[start:end]...), next, nil
}

func (p *IdentityProvider) Account(_ context.Context, sub string) (rk.Account, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	a, err := p.find(sub)
	if err != nil {
		return rk.Account{}, err
	}
	return *a, nil
}

func (p *IdentityProvider) Invite(_ context.Context, in rk.Invite) (rk.Invited, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, a := range p.People {
		if a.Login == in.Email {
			return rk.Invited{}, fmt.Errorf("%s: %w", in.Email, rk.ErrExists)
		}
	}
	p.next++
	a := rk.Account{Subject: fmt.Sprintf("s%d", p.next), Name: in.Name, Login: in.Email, Email: in.Email, State: rk.AccountInitial}
	p.People = append(p.People, a)
	a.Role = in.Role
	if a.Role == "" {
		a.Role = "member"
	}
	p.People[len(p.People)-1] = a
	return rk.Invited{Account: a, Link: rk.Link{URL: "https://id.example.test/setup/" + a.Subject}}, nil
}

func (p *IdentityProvider) SetActive(_ context.Context, sub string, active bool) (rk.Account, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	a, err := p.find(sub)
	if err != nil {
		return rk.Account{}, err
	}
	a.State = rk.AccountInactive
	if active {
		a.State = rk.AccountActive
	}
	return *a, nil
}

func (p *IdentityProvider) Remove(_ context.Context, sub string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, err := p.find(sub); err != nil {
		return err
	}
	for i := range p.People {
		if p.People[i].Subject == sub {
			p.People = append(p.People[:i], p.People[i+1:]...)
			break
		}
	}
	return nil
}

func (p *IdentityProvider) Reset(_ context.Context, sub, _ string) (rk.Link, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, err := p.find(sub); err != nil {
		return rk.Link{}, err
	}
	return rk.Link{URL: "https://id.example.test/reset/" + sub}, nil
}

func (p *IdentityProvider) SetRole(_ context.Context, sub, role string) (rk.Account, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	a, err := p.find(sub)
	if err != nil {
		return rk.Account{}, err
	}
	if role != "admin" && role != "member" {
		return rk.Account{}, fmt.Errorf("the role %q: %w", role, rk.ErrInvalid)
	}
	a.Role = role
	return *a, nil
}

func (p *IdentityProvider) Unlock(_ context.Context, sub string) (rk.Account, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	a, err := p.find(sub)
	if err != nil {
		return rk.Account{}, err
	}
	if a.State == rk.AccountLocked {
		a.State = rk.AccountActive
	}
	return *a, nil
}

// Own finds the account of a person's principal, user:<subject>.
func (p *IdentityProvider) Own(principal string) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	sub, _ := rk.PersonSubject(principal)
	if _, err := p.find(sub); err != nil {
		return "", err
	}
	return sub, nil
}

// Credentials are one password each, made when the account is.
func (p *IdentityProvider) Credentials(_ context.Context, sub string) ([]rk.Credential, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, err := p.find(sub); err != nil {
		return nil, err
	}
	return []rk.Credential{{ID: "c-" + sub, Kind: "password", Name: "Password", CreatedAt: time.Unix(1700000000, 0).UTC()}}, nil
}

// RemoveCredential refuses the last credential, as the issuer does.
func (p *IdentityProvider) RemoveCredential(_ context.Context, sub, _ string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, err := p.find(sub); err != nil {
		return err
	}
	return fmt.Errorf("the last credential stays: %w", rk.ErrPrecondition)
}

func (p *IdentityProvider) CredentialLink(_ context.Context, sub, _ string) (rk.Link, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, err := p.find(sub); err != nil {
		return rk.Link{}, err
	}
	return rk.Link{URL: "https://id.example.test/credential/" + sub, Expires: time.Unix(1700086400, 0).UTC()}, nil
}

// FirstAdmin makes the first administrator's invite, and refuses while an
// administrator is active.
func (p *IdentityProvider) FirstAdmin(context.Context) (rk.Link, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, a := range p.People {
		if a.Role == "admin" && a.State == rk.AccountActive {
			return rk.Link{}, fmt.Errorf("an administrator is active: %w", rk.ErrPrecondition)
		}
	}
	p.next++
	return rk.Link{URL: fmt.Sprintf("https://id.example.test/first/%d", p.next), Expires: time.Unix(1700086400, 0).UTC()}, nil
}

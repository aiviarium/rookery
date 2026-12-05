package testenv

import (
	"context"
	"fmt"
	"sync"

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
	link := ""
	if !in.Mail {
		link = "https://id.example.test/setup/" + a.Subject
	}
	return rk.Invited{Account: a, Link: link}, nil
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

func (p *IdentityProvider) ResetPassword(_ context.Context, sub string, mail bool) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, err := p.find(sub); err != nil {
		return "", err
	}
	if mail {
		return "", nil
	}
	return "https://id.example.test/reset/" + sub, nil
}

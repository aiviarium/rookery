// Package platformshim is an api.Platform on a real state.Store, for the
// few tests and the development hub that still build the platform's own
// facets (rookery.users and the rest). Rookery's parts come from the store;
// topics, events, notifications and people come from
// apitest's fake. It goes with the platform's facets (mono#134 PR7).
package platformshim

import (
	"context"
	"errors"
	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/platform/api/apitest"
	"github.com/aiviarium/rookery/rookery/state"
)

// Platform is the store with the fake's remaining parts.
type Platform struct {
	*state.Store
	*apitest.Fake
}

// New wraps st. Closing the platform closes st.
func New(st *state.Store) *Platform {
	return &Platform{Store: st, Fake: apitest.NewFake().Open()}
}

// Methods both embedded types have are the store's.
func (p *Platform) Jobs() api.Jobs       { return p.Store.Jobs() }
func (p *Platform) Storage() api.Storage { return p.Store.Storage() }
func (p *Platform) Secrets() api.Secrets { return p.Store.Secrets() }
func (p *Platform) Access() api.Access   { return p.Store.Access() }
func (p *Platform) Audit() api.Audit     { return p.Store.Audit() }

// Leader has no lock to give: nothing in Rookery takes it.
func (p *Platform) Leader() api.Leader { return leader{} }

type leader struct{}

func (leader) Acquire(ctx context.Context) (api.Lease, error) {
	return nil, errors.New("this platform has no leader lock")
}

var _ api.Platform = (*Platform)(nil)

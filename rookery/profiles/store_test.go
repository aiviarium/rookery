package profiles_test

import (
	"context"
	"errors"
	"testing"

	"github.com/aiviarium/rookery/rookery/profiles"
	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/store/storetest"
)

// TestRevisionZeroIsNotFound: revisions start at 1, so 0 is not the current
// profile, and a revision that was never written is not found either.
func TestRevisionZeroIsNotFound(t *testing.T) {
	ctx := context.Background()
	p := storetest.New(t)
	h, err := p.Hosts().Create(ctx, rk.Host{Name: "forge", Type: rk.HostNest})
	if err != nil {
		t.Fatal(err)
	}
	s := profiles.Store{P: p}
	if _, err := s.Put(ctx, h, 0, provision.Profile{Type: "nest"}, "user:ada"); err != nil {
		t.Fatal(err)
	}
	for _, rev := range []uint64{0, 9} {
		if _, err := s.Revision(ctx, h, rev); !errors.Is(err, rk.ErrNotFound) {
			t.Errorf("revision %d: %v", rev, err)
		}
	}
}

// failingStorage refuses SetMany, as a backend that cannot write does.
type failingStorage struct{ rk.Storage }

func (failingStorage) SetMany(context.Context, []rk.StorageSet) ([]uint64, error) {
	return nil, errors.New("injected failure")
}

// stateWithStorage serves a state whose storage refuses writes.
type stateWithStorage struct {
	rk.State
	storage rk.Storage
}

func (s stateWithStorage) Storage() rk.Storage { return s.storage }

// TestPutIsAtomic: the revision and the current pointer are one write, so a
// failed write leaves neither.
func TestPutIsAtomic(t *testing.T) {
	ctx := context.Background()
	p := storetest.New(t)
	h, err := p.Hosts().Create(ctx, rk.Host{Name: "forge", Type: rk.HostNest})
	if err != nil {
		t.Fatal(err)
	}
	s := profiles.Store{P: stateWithStorage{State: p, storage: failingStorage{p.Storage()}}}
	if _, err := s.Put(ctx, h, 0, provision.Profile{Type: "nest"}, "user:ada"); err == nil {
		t.Fatal("the write did not fail")
	}
	good := profiles.Store{P: p}
	cur, err := good.Current(ctx, h)
	if err != nil || cur.Revision != 0 {
		t.Fatalf("current after a failed write: %+v %v", cur, err)
	}
	if _, err := good.Revision(ctx, h, 1); !errors.Is(err, rk.ErrNotFound) {
		t.Fatalf("revision 1 after a failed write: %v", err)
	}
}

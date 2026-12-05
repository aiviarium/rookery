// Package signal tells subscribers, by key, that something changed. A
// subscriber gets a coalesced value per change and reads the new state
// itself, so a slow one never blocks a sender and misses nothing it can't
// read back.
package signal

import (
	"context"
	"encoding/hex"
	"sync"
)

// Broker holds the subscriptions.
type Broker struct {
	mu   sync.Mutex
	subs map[string]map[chan struct{}]struct{}
}

// New returns an empty broker.
func New() *Broker { return &Broker{subs: map[string]map[chan struct{}]struct{}{}} }

// Subscribe returns a channel that receives a value after each Notify of
// key, coalesced, until ctx ends.
func (b *Broker) Subscribe(ctx context.Context, key string) <-chan struct{} {
	ch := make(chan struct{}, 1)
	b.mu.Lock()
	m := b.subs[key]
	if m == nil {
		m = map[chan struct{}]struct{}{}
		b.subs[key] = m
	}
	m[ch] = struct{}{}
	b.mu.Unlock()
	go func() {
		<-ctx.Done()
		b.mu.Lock()
		delete(b.subs[key], ch)
		if len(b.subs[key]) == 0 {
			delete(b.subs, key)
		}
		b.mu.Unlock()
	}()
	return ch
}

// Notify tells the subscribers of key.
func (b *Broker) Notify(key string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for ch := range b.subs[key] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// Keys of the store's signals, notified after the commit that caused them.
const (
	// Changes is told of every change to what the hub's document is
	// computed from: hosts, hub links and grants, resource grants and owners.
	Changes = "changes"
	// Queued is told when a job may be ready to claim.
	Queued = "jobs:queued"
	// Audit is told when an entry is recorded.
	Audit = "audit"
)

// Job is the key of one job's changes.
func Job(id [16]byte) string { return "job:" + hex.EncodeToString(id[:]) }

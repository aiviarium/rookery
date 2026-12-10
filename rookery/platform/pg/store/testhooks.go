package store

// signal delivers a key to its subscribers, unless the store is muted for
// the conformance tests.
func (s *Store) signal(key string) {
	if s.muted.Load() {
		return
	}
	s.sig.Notify(key)
}

// signalAll tells every current subscriber of every key of a change, as
// after a lost connection that may have missed one.
func (s *Store) signalAll() {
	if s.muted.Load() {
		return
	}
	s.sig.NotifyAll()
}

// SignalAllForTest tells every current subscriber of every key of a change,
// as after lost notices. For conformance tests only.
func (s *Store) SignalAllForTest() { s.signalAll() }

// MuteSignalsForTest stops the store's signals reaching any subscriber, so
// only polling finds changes. For conformance tests only.
func (s *Store) MuteSignalsForTest() { s.muted.Store(true) }

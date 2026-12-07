package state

import "github.com/aiviarium/rookery/rookery/jobs"

// Queue is the store's jobs queue, for tests that report steps at a fence.
func Queue(s *Store) jobs.Queue { return queue{s} }

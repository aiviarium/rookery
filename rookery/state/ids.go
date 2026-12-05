package state

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"sync"
	"time"
)

var (
	idMu   sync.Mutex
	lastID [16]byte
)

// newID returns a UUIDv7 that sorts after every one made before in this
// process, so ids made in a row keep their order.
func newID() [16]byte {
	var u [16]byte
	ms := uint64(time.Now().UnixMilli())
	binary.BigEndian.PutUint64(u[:8], ms<<16)
	_, _ = rand.Read(u[6:])
	u[6] = 0x70 | u[6]&0x0f
	u[8] = 0x80 | u[8]&0x3f
	idMu.Lock()
	defer idMu.Unlock()
	if string(u[:]) <= string(lastID[:]) {
		u = lastID
		for i := 15; i >= 9; i-- {
			u[i]++
			if u[i] != 0 {
				break
			}
		}
	}
	lastID = u
	return u
}

func hexID(id [16]byte) string { return hex.EncodeToString(id[:]) }

// parseID reads 32 hex digits, or a UUID with dashes.
func parseID(s string) ([16]byte, bool) {
	var u [16]byte
	clean := make([]byte, 0, 32)
	for i := 0; i < len(s); i++ {
		if s[i] != '-' {
			clean = append(clean, s[i])
		}
	}
	if len(clean) != 32 {
		return u, false
	}
	if _, err := hex.Decode(u[:], clean); err != nil {
		return u, false
	}
	return u, true
}

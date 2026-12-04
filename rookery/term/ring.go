package term

// Ring keeps the last bytes a program wrote, with their offsets in all it
// ever wrote, for Sessions.output and for a viewer that attaches from an
// offset. It is not safe for concurrent use.
type Ring struct {
	buf   []byte
	start uint64 // the offset of buf[0]
	max   int
}

// NewRing keeps at most max bytes.
func NewRing(max int) *Ring { return &Ring{max: max} }

// Write keeps p, dropping the oldest bytes beyond the bound.
func (r *Ring) Write(p []byte) {
	r.buf = append(r.buf, p...)
	// Dropping in halves keeps the copying linear in what is written.
	if over := len(r.buf) - r.max; over > 0 && len(r.buf) >= r.max+r.max/2 {
		r.start += uint64(over)
		r.buf = append(r.buf[:0:0], r.buf[over:]...)
	}
}

// Total is how many bytes were ever written: the offset of the next one.
func (r *Ring) Total() uint64 { return r.start + uint64(len(r.buf)) }

// First is the offset of the oldest byte kept.
func (r *Ring) First() uint64 {
	if over := len(r.buf) - r.max; over > 0 {
		return r.start + uint64(over)
	}
	return r.start
}

// Since returns what was written from off on, or from the oldest byte
// kept when off is older, at most limit bytes (0: all), with the offset it
// starts at and the one after it.
func (r *Ring) Since(off uint64, limit int) (data []byte, from, next uint64) {
	from = min(max(off, r.First()), r.Total())
	data = r.buf[from-r.start:]
	if limit > 0 && len(data) > limit {
		data = data[:limit]
	}
	return append([]byte(nil), data...), from, from + uint64(len(data))
}

// Tail returns the last lines kept, at most limit bytes of them (0: all),
// with their offsets.
func (r *Ring) Tail(lines, limit int) (data []byte, from, next uint64) {
	all, start, end := r.Since(0, 0)
	cut := TailLines(all, lines)
	if limit > 0 && len(cut) > limit {
		cut = cut[len(cut)-limit:]
	}
	return cut, start + uint64(len(all)-len(cut)), end
}

// TailLines is the last n lines of b; a final newline ends the last line.
func TailLines(b []byte, n int) []byte {
	end := len(b)
	if end > 0 && b[end-1] == '\n' {
		end--
	}
	for i := end - 1; i >= 0; i-- {
		if b[i] == '\n' {
			n--
			if n == 0 {
				return b[i+1:]
			}
		}
	}
	return b
}

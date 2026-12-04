package term

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// Cast is an asciinema v2 recording: a header line, then an event a line.
// Recordings of real programs are the corpus the emulator is held to.
type Cast struct {
	Cols, Rows int
	Command    string
	Events     []CastEvent
}

// CastEvent is one event of a cast: output ("o"), input ("i"), a resize
// ("r", Data is COLSxROWS) or a marker ("m", Data names a moment).
type CastEvent struct {
	Time float64
	Kind string
	Data string
}

// ReadCast reads an asciinema v2 cast.
func ReadCast(r io.Reader) (*Cast, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	if !sc.Scan() {
		return nil, fmt.Errorf("a cast without a header: %v", sc.Err())
	}
	var h struct {
		Version int    `json:"version"`
		Width   int    `json:"width"`
		Height  int    `json:"height"`
		Command string `json:"command"`
	}
	if err := json.Unmarshal(sc.Bytes(), &h); err != nil || h.Version != 2 {
		return nil, fmt.Errorf("not an asciinema v2 header: %q", sc.Text())
	}
	c := &Cast{Cols: h.Width, Rows: h.Height, Command: h.Command}
	for line := 2; sc.Scan(); line++ {
		if strings.TrimSpace(sc.Text()) == "" {
			continue
		}
		var ev [3]any
		if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
			return nil, fmt.Errorf("line %d: %w", line, err)
		}
		t, ok1 := ev[0].(float64)
		k, ok2 := ev[1].(string)
		d, ok3 := ev[2].(string)
		if !ok1 || !ok2 || !ok3 {
			return nil, fmt.Errorf("line %d: an event is [time, kind, data]", line)
		}
		c.Events = append(c.Events, CastEvent{Time: t, Kind: k, Data: d})
	}
	return c, sc.Err()
}

// Size reads a resize event's COLSxROWS.
func (ev CastEvent) Size() (cols, rows int, ok bool) {
	a, b, found := strings.Cut(ev.Data, "x")
	if !found {
		return 0, 0, false
	}
	c, err1 := strconv.Atoi(a)
	r, err2 := strconv.Atoi(b)
	return c, r, err1 == nil && err2 == nil && c > 0 && r > 0
}

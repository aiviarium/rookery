//go:build !race

// Replaying recordings is one goroutine's work, which the race detector
// only slows (13 times); make test runs this package without it too.

package tui

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/aiviarium/rookery/rookery/term"
)

// Measuring state detection against labelled recordings. A truth file says which state a person sees over a whole
// recording, as spans [start, state] ("none" for no state, "*" for a
// stretch that is not scored), and which state each marker shows. The
// recording is replayed into a Tracker, settling as rookeryd does, and the
// detected timeline is scored against the truth.

const (
	// tolerance: within this long of a true transition a detection that is
	// late, or early, counts as timing, not as a wrong state.
	tolerance = 1.0
	// markerDelay: a marker is checked up to this long after its time, one
	// settle interval and a margin, but before the true state changes.
	markerDelay = 0.35
	// Settling: a frame once output has been quiet this long, or this long
	// after the first change since the last frame.
	settleQuiet = 0.05
	settleMax   = 0.3
)

type truth struct {
	Profile string            `yaml:"profile"`
	Holdout bool              `yaml:"holdout"`
	Spans   [][2]any          `yaml:"spans"`
	Markers map[string]string `yaml:"markers"`
	spans   []span
}

type span struct {
	at    float64
	state string
}

func (t *truth) at(x float64) string {
	s := "none"
	for _, sp := range t.spans {
		if sp.at <= x {
			s = sp.state
		}
	}
	return s
}

type frame struct {
	at     float64
	screen *term.Screen
}

// settled replays a cast and answers the screens a live tracker would see:
// one once output has been quiet a moment, or a while after the first
// change, but none in the middle of a synchronized update (mode 2026)
// unless it runs too long; its end makes one at once.
func settled(c *term.Cast) []frame {
	e := term.NewEmulator(c.Cols, c.Rows, nil)
	defer e.Close()
	var out []frame
	var last []byte
	dirty, lastOut, syncSince := -1.0, 0.0, -1.0
	emit := func(at float64) {
		dirty = -1
		s := e.Screen(0)
		key, _ := json.Marshal(struct {
			L []Line
			C term.Cursor
			T string
			A bool
		}{s.Lines, s.Cursor, s.Title, s.Alt})
		if reflect.DeepEqual(key, last) {
			return
		}
		last = key
		out = append(out, frame{at, s})
	}
	fire := func(now float64) {
		for {
			var d float64
			switch {
			case syncSince >= 0:
				d = syncSince + syncTimeout
			case dirty >= 0:
				d = math.Min(math.Max(lastOut, dirty)+settleQuiet, dirty+settleMax)
			default:
				return
			}
			if d > now {
				return
			}
			syncSince = -1
			emit(d)
		}
	}
	for _, ev := range c.Events {
		fire(ev.Time)
		switch ev.Kind {
		case "o":
			lastOut = ev.Time
			if dirty < 0 {
				dirty = ev.Time
			}
			// Each synchronized update that ends in the output is a frame.
			rest := ev.Data
			for rest != "" {
				part := rest
				i := strings.Index(rest, endSync)
				if i >= 0 {
					part, rest = rest[:i+len(endSync)], rest[i+len(endSync):]
				} else {
					rest = ""
				}
				e.Write([]byte(part))
				switch {
				case e.Synchronizing() && syncSince < 0:
					syncSince = ev.Time
				case !e.Synchronizing() && syncSince >= 0:
					syncSince = -1
					emit(ev.Time)
					if rest != "" {
						dirty = ev.Time
					}
				}
			}
		case "r":
			if cols, rows, ok := ev.Size(); ok {
				e.Resize(cols, rows)
				if dirty < 0 {
					dirty = ev.Time
				}
			}
		}
	}
	fire(math.Inf(1))
	return out
}

const (
	endSync     = "\x1b[?2026l"
	syncTimeout = 0.15
)

type Line = term.Line

type change struct {
	at    float64
	state string
}

type detected struct {
	changes []change
	frames  int
	end     float64
}

func (d *detected) at(x float64) string {
	s := ""
	for _, c := range d.changes {
		if c.at <= x {
			s = c.state
		}
	}
	if s == "" {
		return "none"
	}
	return s
}

func detect(c *term.Cast, p *Profile) *detected {
	tr := NewTracker(p)
	d := &detected{}
	if n := len(c.Events); n > 0 {
		d.end = c.Events[n-1].Time
	}
	// A live tracker reads the screen at once, before any output.
	blank := term.NewEmulator(c.Cols, c.Rows, nil)
	tr.Update(0, blank.Screen(0))
	blank.Close()
	d.changes = append(d.changes, change{0, tr.State()})
	lastState := tr.State()
	for _, f := range settled(c) {
		tr.Update(time.Duration(f.at*float64(time.Second)), f.screen)
		d.frames++
		if s := tr.State(); s != lastState {
			d.changes = append(d.changes, change{f.at, s})
			lastState = s
		}
	}
	return d
}

type interval struct {
	start, end      float64
	truth, detected string
	timing          bool
}

type transition struct {
	at       float64
	from, to string
	latency  float64 // NaN: missed
}

type report struct {
	name        string
	scored      float64
	states      map[string]*[3]float64 // truth, detected, both seconds
	intervals   []interval
	transitions []transition
	markers     [][3]string // marker, expected, detected
}

func (r *report) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s (%.1f s scored)\n", r.name, r.scored)
	for _, i := range r.intervals {
		kind := "WRONG "
		if i.timing {
			kind = "timing"
		}
		fmt.Fprintf(&b, "  %s %7.3f..%-7.3f truth %s detected %s\n", kind, i.start, i.end, i.truth, i.detected)
	}
	for _, t := range r.transitions {
		fmt.Fprintf(&b, "  %7.3f %s → %s: %+.3f s\n", t.at, t.from, t.to, t.latency)
	}
	for _, m := range r.markers {
		if m[1] != m[2] {
			fmt.Fprintf(&b, "  marker %s: expected %s, detected %s\n", m[0], m[1], m[2])
		}
	}
	return b.String()
}

func compare(name string, t *truth, d *detected, c *term.Cast) *report {
	end := d.end
	if n := len(t.spans); n > 0 {
		end = math.Max(end, t.spans[n-1].at)
	}
	points := []float64{0, end}
	for _, s := range t.spans {
		points = append(points, s.at)
	}
	for _, ch := range d.changes {
		points = append(points, ch.at)
	}
	sort.Float64s(points)
	var ps []float64
	for _, p := range points {
		if p <= end && (len(ps) == 0 || p != ps[len(ps)-1]) {
			ps = append(ps, p)
		}
	}
	// The start counts as a transition from none; after a "*" stretch a
	// change counts from the state before it.
	var changes []transition
	if len(t.spans) > 0 && t.spans[0].state != "none" {
		changes = append(changes, transition{at: t.spans[0].at, from: "none", to: t.spans[0].state})
	}
	prev := ""
	if len(t.spans) > 0 {
		prev = t.spans[0].state
	}
	for i := 1; i < len(t.spans); i++ {
		if t.spans[i-1].state != "*" {
			prev = t.spans[i-1].state
		}
		if t.spans[i].state != t.spans[i-1].state && t.spans[i].state != prev {
			changes = append(changes, transition{at: t.spans[i].at, from: prev, to: t.spans[i].state})
		}
	}
	r := &report{name: name, states: map[string]*[3]float64{}}
	add := func(state string, k int, v float64) {
		if r.states[state] == nil {
			r.states[state] = &[3]float64{}
		}
		r.states[state][k] += v
	}
	var cur *interval
	for i := 0; i+1 < len(ps); i++ {
		a, b := ps[i], ps[i+1]
		if b-a < 0.001 {
			continue
		}
		mid := (a + b) / 2
		ts, ds := t.at(mid), d.at(mid)
		if ts == "*" {
			if cur != nil {
				r.intervals = append(r.intervals, *cur)
				cur = nil
			}
			continue
		}
		r.scored += b - a
		add(ts, 0, b-a)
		add(ds, 1, b-a)
		if ts == ds {
			add(ts, 2, b-a)
			if cur != nil {
				r.intervals = append(r.intervals, *cur)
				cur = nil
			}
			continue
		}
		if cur != nil && cur.truth == ts && cur.detected == ds && math.Abs(cur.end-a) < 1e-9 {
			cur.end = b
			continue
		}
		if cur != nil {
			r.intervals = append(r.intervals, *cur)
		}
		cur = &interval{start: a, end: b, truth: ts, detected: ds}
	}
	if cur != nil {
		r.intervals = append(r.intervals, *cur)
	}
	for k := range r.intervals {
		i := &r.intervals[k]
		for _, c := range changes {
			late := c.to == i.truth && c.from == i.detected && i.start >= c.at-1e-6 && i.end <= c.at+tolerance
			early := c.from == i.truth && c.to == i.detected && i.end <= c.at+1e-6 && i.start >= c.at-tolerance
			i.timing = i.timing || late || early
		}
	}
	for k, c := range changes {
		if c.to == "*" {
			continue
		}
		until := end
		if k+1 < len(changes) {
			until = changes[k+1].at
		}
		c.latency = math.NaN()
		if d.at(c.at) == c.to {
			for _, x := range d.changes {
				if x.at <= c.at {
					c.latency = x.at - c.at
				}
			}
		} else {
			for _, x := range d.changes {
				if x.at > c.at && x.at < until && nameOf(x.state) == c.to {
					c.latency = x.at - c.at
					break
				}
			}
		}
		r.transitions = append(r.transitions, c)
	}
	marks := map[string]float64{}
	for _, ev := range c.Events {
		if ev.Kind == "m" {
			marks[ev.Data] = ev.Time
		}
	}
	names := make([]string, 0, len(t.Markers))
	for m := range t.Markers {
		names = append(names, m)
	}
	sort.Strings(names)
	for _, m := range names {
		want := t.Markers[m]
		if want == "*" {
			continue
		}
		at, ok := marks[m]
		if !ok {
			r.markers = append(r.markers, [3]string{m, want, "(no such marker)"})
			continue
		}
		next := math.Inf(1)
		for _, c := range changes {
			if c.at > at {
				next = c.at
				break
			}
		}
		check := math.Max(math.Min(at+markerDelay, next-0.02), at)
		r.markers = append(r.markers, [3]string{m, want, d.at(check)})
	}
	return r
}

func nameOf(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

func loadTruth(t *testing.T, path string) *truth {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var tr truth
	if err := yaml.Unmarshal(b, &tr); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	for _, s := range tr.Spans {
		at, _ := s[0].(float64)
		if i, ok := s[0].(int); ok {
			at = float64(i)
		}
		tr.spans = append(tr.spans, span{at, fmt.Sprint(s[1])})
	}
	return &tr
}

func loadCast(t *testing.T, path string) *term.Cast {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	c, err := term.ReadCast(f)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return c
}

// The built-in profiles find what a person sees on recordings of Claude
// Code and Codex: every marker shows its state, no transition is missed or
// later than half a second, disagreement is only detection lag, and
// detection agrees with the truth at least 95% of the time, also on
// recordings held out while the profiles were written.
func TestProfilesMeasureAgainstLabelledCasts(t *testing.T) {
	profiles := map[string]*Profile{}
	for _, p := range Builtin() {
		profiles[p.ID()] = p
	}
	for _, sub := range []string{"testdata/casts", "testdata/casts/holdout"} {
		files, _ := filepath.Glob(filepath.Join(sub, "*.truth.yaml"))
		if len(files) == 0 {
			t.Fatalf("no truth files in %s", sub)
		}
		agree, scored := map[string]float64{}, map[string]float64{}
		for _, f := range files {
			tr := loadTruth(t, f)
			name := strings.TrimSuffix(filepath.Base(f), ".truth.yaml")
			c := loadCast(t, strings.TrimSuffix(f, ".truth.yaml")+".cast")
			p := profiles[tr.Profile]
			if p == nil {
				t.Fatalf("%s: no profile %s", f, tr.Profile)
			}
			r := compare(name, tr, detect(c, p), c)
			for _, i := range r.intervals {
				if !i.timing && i.end-i.start > 0.1 {
					t.Errorf("%s", r)
					break
				}
			}
			for _, x := range r.transitions {
				if math.IsNaN(x.latency) || x.latency >= 0.5 {
					t.Errorf("transition %s → %s at %.3f: latency %.3f\n%s", x.from, x.to, x.at, x.latency, r)
				}
			}
			if !tr.Holdout {
				for _, m := range r.markers {
					if m[1] != m[2] {
						t.Errorf("%s", r)
						break
					}
				}
			}
			for _, v := range r.states {
				agree[tr.Profile] += v[2]
			}
			scored[tr.Profile] += r.scored
		}
		for p, s := range scored {
			if a := agree[p] / s; a < 0.95 {
				t.Errorf("%s on %s agrees %.1f%% of the time", p, sub, a*100)
			}
		}
	}
}

// The prompt keeps its id from frame to frame.
func TestIDsStayAcrossFrames(t *testing.T) {
	var p *Profile
	for _, x := range Builtin() {
		if x.ID() == "claude-code" {
			p = x
		}
	}
	tr := NewTracker(p)
	var ids []string
	for _, f := range settled(loadCast(t, "testdata/casts/claude-prompt.cast")) {
		tr.Update(time.Duration(f.at*float64(time.Second)), f.screen)
		if n := tr.Tree().FindTag("prompt"); n != nil {
			ids = append(ids, n.ID)
		}
	}
	same := 0
	for _, id := range ids {
		if id == ids[0] {
			same++
		}
	}
	if len(ids) < 10 || same*10 < len(ids)*9 {
		t.Fatalf("prompt ids: %v", ids)
	}
}

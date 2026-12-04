package tui

import (
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/term"
)

// Tracker follows one terminal: fed screens, it segments them, applies its
// profile, keeps node ids stable from frame to frame, and finds the
// current state. Times are offsets on any clock that is the same for every
// call. It is not safe for concurrent use.
type Tracker struct {
	base    *Profile // as given; the variants are applied to profile
	profile *Profile
	version string

	tree    *Tree
	grid    *grid
	text    string
	counter uint64
	seen    map[string]bool
	eval    Eval
	since   time.Duration
	at      time.Duration
	frames  int

	unknownSince  time.Duration
	unknown       bool
	unrecognised  bool
	unrecognisedT time.Duration
}

// NewTracker follows a terminal with a profile, or with none (the raw tree
// only).
func NewTracker(p *Profile) *Tracker {
	t := &Tracker{seen: map[string]bool{}}
	t.SetProfile(p)
	return t
}

// SetProfile uses another profile from the next screen on; ids and the
// states seen stay.
func (t *Tracker) SetProfile(p *Profile) {
	t.base = p
	t.profile = nil
	t.unrecognisedT = DefaultUnrecognisedAfter
	if p != nil {
		t.profile = p.Resolve(t.version)
		t.unrecognisedT = p.UnrecognisedAfter()
	}
}

// Profile is the profile in use, with its variants applied, or nil.
func (t *Tracker) Profile() *Profile { return t.profile }

// Version is the program's version, read from its screen.
func (t *Tracker) Version() string { return t.version }

// Update reads a new screen and reports whether the state changed.
func (t *Tracker) Update(at time.Duration, s *term.Screen) (changed bool) {
	g := newGrid(s)
	text := strings.Join(g.lines(), "\n")
	if t.version == "" && t.base != nil {
		if v := t.base.VersionFromScreen(text); v != "" {
			t.version = v
			t.profile = t.base.Resolve(v)
		}
	}
	tree := Segment(s)
	if t.profile != nil {
		t.profile.Label(tree, g)
	}
	assignIDs(t.tree, tree, &t.counter)
	var e Eval
	if t.profile != nil {
		e = t.profile.Evaluate(&Ctx{Tree: tree, Text: text, Seen: t.seen})
	}
	changed = e.Current != t.eval.Current || t.frames == 0
	if e.Current != t.eval.Current {
		t.since = at
	}
	if e.Current != "" {
		t.seen[e.Current] = true
	}
	t.eval, t.tree, t.grid, t.text = e, tree, g, text
	t.frames++
	t.Tick(at)
	return changed
}

// Tick moves the clock on between screens, which is when a program with no
// state turns unrecognised.
func (t *Tracker) Tick(at time.Duration) {
	t.at = max(t.at, at)
	if t.profile == nil {
		return
	}
	if t.eval.Current != "" {
		t.unknown, t.unrecognised = false, false
		return
	}
	if !t.unknown {
		t.unknown, t.unknownSince = true, at
	}
	if at-t.unknownSince >= t.unrecognisedT {
		t.unrecognised = true
	}
}

// Tree is the labelled tree of the last screen, or nil.
func (t *Tracker) Tree() *Tree { return t.tree }

// State is the current state, or "".
func (t *Tracker) State() string { return t.eval.Current }

// States are the states that hold.
func (t *Tracker) States() []string { return t.eval.Holding }

// Since is when the current state (or the lack of one) began.
func (t *Tracker) Since() time.Duration { return t.since }

// Unrecognised reports whether no state has held for the profile's
// threshold.
func (t *Tracker) Unrecognised() bool { return t.unrecognised }

// Frames is how many screens the tracker read.
func (t *Tracker) Frames() int { return t.frames }

// Check evaluates a condition on the last screen, where state: X means the
// current state is X. before is the tags' texts from when an action
// started, for changed.
func (t *Tracker) Check(c *Cond, before map[string]string) error {
	if t.tree == nil {
		return errNoScreen
	}
	return eval(c, &Ctx{Tree: t.tree, Text: t.text, Seen: t.seen, Before: before}, func(s string) bool { return s == t.eval.Current })
}

// TagTexts are the text of each tag's first node now.
func (t *Tracker) TagTexts() map[string]string {
	if t.tree == nil {
		return map[string]string{}
	}
	return tagTexts(t.tree)
}

// Locate finds text on the last screen.
func (t *Tracker) Locate(q TextQuery) []TextMatch {
	if t.grid == nil {
		return nil
	}
	return locate(t.grid, q)
}

type trackerError string

func (e trackerError) Error() string { return string(e) }

const errNoScreen = trackerError("no screen yet")

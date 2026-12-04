package tui

import (
	"bytes"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// A profile is a YAML file for one program, with kebab-case keys;
// docs/content/docs/(guide)/extend/terminal-profiles.mdx describes them.
//
//	profile: {id: claude-code, match: {command: claude, version: ">=2.1"}}
//	node:
//	  - tag: prompt
//	    last: true
//	    where: {role: input, source: "auto:rule-input"}
//	state:
//	  - name: idle
//	    when: {exists: prompt}
//	action:
//	  - name: submit
//	    require: {state: idle, hold: 300ms}
//	    steps: [{paste: $text}, {key: enter}]
//	    expect: {not: [idle], within: 15s}

// Re is a regular expression in a profile, compiled when it is read.
type Re struct{ *regexp.Regexp }

// UnmarshalYAML compiles the regular expression.
func (r *Re) UnmarshalYAML(n *yaml.Node) error {
	var s string
	if err := n.Decode(&s); err != nil {
		return err
	}
	re, err := regexp.Compile(s)
	if err != nil {
		return fmt.Errorf("line %d: the regular expression %q: %v", n.Line, s, err)
	}
	r.Regexp = re
	return nil
}

// Dur is a duration such as 300ms or 10s, or seconds as a number.
type Dur time.Duration

// UnmarshalYAML reads a duration.
func (d *Dur) UnmarshalYAML(n *yaml.Node) error {
	if f, err := strconv.ParseFloat(n.Value, 64); err == nil && n.Tag != "!!str" {
		*d = Dur(time.Duration(f * float64(time.Second)))
		return nil
	}
	v, err := time.ParseDuration(n.Value)
	if err != nil || v < 0 {
		return fmt.Errorf("line %d: %q is not a duration such as 300ms or 10s", n.Line, n.Value)
	}
	*d = Dur(v)
	return nil
}

// Index is a position, written as a number or, after a variable is
// filled in, as a string.
type Index int

// UnmarshalYAML reads a number from any scalar.
func (x *Index) UnmarshalYAML(n *yaml.Node) error {
	v, err := strconv.Atoi(strings.TrimSpace(n.Value))
	if err != nil {
		return fmt.Errorf("line %d: %q is not an index", n.Line, n.Value)
	}
	*x = Index(v)
	return nil
}

// Strings is one string or a list of them.
type Strings []string

// UnmarshalYAML reads one string or a list.
func (s *Strings) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		*s = Strings{n.Value}
		return nil
	}
	var l []string
	if err := n.Decode(&l); err != nil {
		return err
	}
	*s = l
	return nil
}

// Roles is one role or a list of them.
type Roles []Role

// UnmarshalYAML reads one role or a list, refusing unknown ones.
func (r *Roles) UnmarshalYAML(n *yaml.Node) error {
	var s Strings
	if err := s.UnmarshalYAML(n); err != nil {
		return err
	}
	for _, x := range s {
		role := Role(x)
		if !slices.Contains(AllRoles, role) {
			return fmt.Errorf("line %d: no role %q", n.Line, x)
		}
		*r = append(*r, role)
	}
	return nil
}

// Matcher is conditions on one node; every key given must hold.
type Matcher struct {
	Role   Roles  `yaml:"role"`
	Tag    string `yaml:"tag"`
	Source string `yaml:"source"`
	// Box: drawn as a box.
	Box            *bool     `yaml:"box"`
	ContainsCursor *bool     `yaml:"contains-cursor"`
	Focused        *bool     `yaml:"focused"`
	Selected       *bool     `yaml:"selected"`
	Busy           *bool     `yaml:"busy"`
	Position       string    `yaml:"position"` // top or bottom third of the screen
	TextMatches    *Re       `yaml:"text-matches"`
	TextContains   string    `yaml:"text-contains"`
	StartsWith     string    `yaml:"starts-with"`
	FirstLineMatch *Re       `yaml:"first-line-matches"`
	LabelMatches   *Re       `yaml:"label-matches"`
	ValueMatches   *Re       `yaml:"value-matches"`
	Bold           *bool     `yaml:"bold"`
	Dim            *bool     `yaml:"dim"`
	Italic         *bool     `yaml:"italic"`
	Reverse        *bool     `yaml:"reverse"`
	Fg             string    `yaml:"fg"`
	Bg             string    `yaml:"bg"`
	MinRows        int       `yaml:"min-rows"`
	MaxRows        int       `yaml:"max-rows"`
	Below          string    `yaml:"below"`
	Above          string    `yaml:"above"`
	Has            *Matcher  `yaml:"has"`
	Not            *Matcher  `yaml:"not"`
	Any            []Matcher `yaml:"any"`
}

// LinesSpec groups rows into a new node: from the first row matching from
// to the first at or after it matching to, the last matching through, or
// the last non-blank row of the scope.
type LinesSpec struct {
	From    *Re  `yaml:"from"`
	To      *Re  `yaml:"to"`
	Through *Re  `yaml:"through"`
	Last    bool `yaml:"last"` // the last row matching from
}

// LineMatcher matches one row.
type LineMatcher struct {
	StartsWith string `yaml:"starts-with"`
	Matches    *Re    `yaml:"matches"`
	Reverse    *bool  `yaml:"reverse"`
	Bold       *bool  `yaml:"bold"`
	Fg         string `yaml:"fg"`
}

// ItemSpec reads a node's rows again as items.
type ItemSpec struct {
	// LineMatches starts an item; other non-blank rows continue the last.
	LineMatches  *Re          `yaml:"line-matches"`
	SelectedWhen *LineMatcher `yaml:"selected-when"`
	Label        *Re          `yaml:"label"`
	Key          *Re          `yaml:"key"`
	Ignore       *Re          `yaml:"ignore"`
}

// NodeRule tags nodes of the raw tree, and can change their role, group rows
// into a new node, or read a node's rows again as items.
type NodeRule struct {
	Tag    string     `yaml:"tag"`
	Name   string     `yaml:"name"`
	Role   Role       `yaml:"role"`
	Where  *Matcher   `yaml:"where"`
	Inside string     `yaml:"inside"`
	Lines  *LinesSpec `yaml:"lines"`
	Item   *ItemSpec  `yaml:"item"`
	First  bool       `yaml:"first"`
	Last   bool       `yaml:"last"`
	Label  *Re        `yaml:"label"`
}

// NotCond is a list of states none of which holds, or a condition that
// does not.
type NotCond struct {
	States []string
	Cond   *Cond
}

// UnmarshalYAML reads a list of states or a condition.
func (c *NotCond) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.SequenceNode || n.Kind == yaml.ScalarNode {
		var s Strings
		if err := s.UnmarshalYAML(n); err != nil {
			return err
		}
		c.States = s
		return nil
	}
	c.Cond = &Cond{}
	return n.Decode(c.Cond)
}

// Cond is a condition over the labelled tree, the screen and what a tracker
// remembers; every key given must hold.
type Cond struct {
	// State: in a state's rule, that state's rule holds; elsewhere, the
	// current state is one of these.
	State          Strings  `yaml:"state"`
	Exists         Strings  `yaml:"exists"`
	NotExists      Strings  `yaml:"not-exists"`
	Find           *Matcher `yaml:"find"`
	AnyTextMatches *Re      `yaml:"any-text-matches"`
	NoTextMatches  *Re      `yaml:"no-text-matches"`
	TitleMatches   *Re      `yaml:"title-matches"`
	AltScreen      *bool    `yaml:"alt-screen"`
	CursorVisible  *bool    `yaml:"cursor-visible"`
	Focused        string   `yaml:"focused"`
	// TextIn with Contains or Matches: the text (an input's value) of the
	// node with this tag. Contains ignores whitespace and wrapping.
	TextIn   string `yaml:"text-in"`
	Contains string `yaml:"contains"`
	Matches  *Re    `yaml:"matches"`
	// Empty: the node with this tag has an empty value.
	Empty string `yaml:"empty"`
	// SelectedIn with Index or Label: what the menu with this tag selects.
	SelectedIn string `yaml:"selected-in"`
	Index      *Index `yaml:"index"`
	Label      string `yaml:"label"`
	// Changed, in an action's expect: the node with this tag is gone, or its
	// text differs from when the action started.
	Changed   string   `yaml:"changed"`
	UntilSeen string   `yaml:"until-seen"`
	Seen      string   `yaml:"seen"`
	Not       *NotCond `yaml:"not"`
	Any       []Cond   `yaml:"any"`
	All       []Cond   `yaml:"all"`
	Within    *Dur     `yaml:"within"`
	// Hold: the condition must hold this long without a break before it
	// counts, so a screen seen for one frame is not acted on.
	Hold *Dur `yaml:"hold"`
}

// StateRule names a state and when it holds.
type StateRule struct {
	Name        string `yaml:"name"`
	When        Cond   `yaml:"when"`
	Description string `yaml:"description"`
}

// ActionDef is a named input sequence. Its require, steps and expect may use
// $name variables, filled in when it runs.
type ActionDef struct {
	Name        string      `yaml:"name"`
	Description string      `yaml:"description"`
	Require     yaml.Node   `yaml:"require"`
	Steps       []yaml.Node `yaml:"steps"`
	Expect      yaml.Node   `yaml:"expect"`
	// Variables are the names its $variables use, found when it is read.
	variables []string
}

// Variant holds rules for a range of the program's versions: a rule with
// the tag, state or action name of a base rule replaces it.
type Variant struct {
	Version string      `yaml:"version"`
	Node    []NodeRule  `yaml:"node"`
	State   []StateRule `yaml:"state"`
	Action  []ActionDef `yaml:"action"`
}

// Meta is what a profile is for.
type Meta struct {
	ID          string `yaml:"id"`
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
	Match       struct {
		// Command is the program's name, as the terminal's foreground
		// process is called.
		Command string `yaml:"command"`
		Version string `yaml:"version"`
	} `yaml:"match"`
	// VersionFromScreen: group 1 is the program's version, read from the
	// screen.
	VersionFromScreen *Re `yaml:"version-from-screen"`
	// UnrecognisedAfter: no state for this long marks the program
	// unrecognised; 10 s by default.
	UnrecognisedAfter *Dur `yaml:"unrecognised-after"`
	// Agent maps the profile's states to a coding agent's: working, idle,
	// or blocked on permission, question or auth.
	Agent map[string]string `yaml:"agent"`
}

// Profile is a parsed profile.
type Profile struct {
	Meta    Meta        `yaml:"profile"`
	Node    []NodeRule  `yaml:"node"`
	State   []StateRule `yaml:"state"`
	Action  []ActionDef `yaml:"action"`
	Variant []Variant   `yaml:"variant"`
	// Source says where it was read from.
	Source string `yaml:"-"`
}

// DefaultUnrecognisedAfter is how long no state may hold before a program
// counts as unrecognised.
const DefaultUnrecognisedAfter = 10 * time.Second

// ParseProfile reads a profile and checks every rule, the actions with
// their variables filled in.
func ParseProfile(b []byte, source string) (*Profile, error) {
	p := &Profile{Source: source}
	if err := decodeStrict(b, p); err != nil {
		return nil, fmt.Errorf("%s: %w", source, err)
	}
	if err := p.check(); err != nil {
		return nil, fmt.Errorf("%s: %w", source, err)
	}
	return p, nil
}

func decodeStrict(b []byte, out any) error {
	d := yaml.NewDecoder(bytes.NewReader(b))
	d.KnownFields(true)
	return d.Decode(out)
}

// ID is the profile's id.
func (p *Profile) ID() string { return p.Meta.ID }

// UnrecognisedAfter is the profile's threshold.
func (p *Profile) UnrecognisedAfter() time.Duration {
	if p.Meta.UnrecognisedAfter != nil {
		return time.Duration(*p.Meta.UnrecognisedAfter)
	}
	return DefaultUnrecognisedAfter
}

func (p *Profile) check() error {
	if p.Meta.ID == "" {
		return fmt.Errorf("profile: the profile has no id")
	}
	if v := p.Meta.Match.Version; v != "" && parseRange(v) == nil {
		return fmt.Errorf("profile: match: the version range %q", v)
	}
	for _, s := range p.Meta.Agent {
		switch s {
		case "working", "idle", "permission", "question", "auth":
		default:
			return fmt.Errorf("profile: agent: %q is working, idle, permission, question or auth", s)
		}
	}
	rules := [][]NodeRule{p.Node}
	actions := [][]ActionDef{p.Action}
	for _, v := range p.Variant {
		if parseRange(v.Version) == nil {
			return fmt.Errorf("variant: the version range %q", v.Version)
		}
		rules, actions = append(rules, v.Node), append(actions, v.Action)
	}
	for _, rs := range rules {
		for _, r := range rs {
			if r.Tag == "" {
				return fmt.Errorf("node: a rule without a tag")
			}
			if r.Role != "" && !slices.Contains(AllRoles, r.Role) {
				return fmt.Errorf("node %s: no role %q", r.Tag, r.Role)
			}
			if r.Where == nil && r.Lines == nil {
				return fmt.Errorf("node %s: a rule needs where or lines", r.Tag)
			}
			if r.Lines != nil && r.Lines.From == nil {
				return fmt.Errorf("node %s: lines needs from", r.Tag)
			}
			if r.Item != nil && r.Item.LineMatches == nil {
				return fmt.Errorf("node %s: item needs line-matches", r.Tag)
			}
		}
	}
	for _, as := range actions {
		for i := range as {
			a := &as[i]
			vars := map[string]bool{}
			if _, err := a.compile(nil, vars); err != nil {
				return fmt.Errorf("action %s: %w", a.Name, err)
			}
			for v := range vars {
				a.variables = append(a.variables, v)
			}
		}
	}
	return nil
}

// Resolve is the profile with the variants for a version applied.
func (p *Profile) Resolve(version string) *Profile {
	out := *p
	out.Node = append([]NodeRule(nil), p.Node...)
	out.State = append([]StateRule(nil), p.State...)
	out.Action = append([]ActionDef(nil), p.Action...)
	if version == "" {
		return &out
	}
	for _, v := range p.Variant {
		if !versionInRange(version, v.Version) {
			continue
		}
		for _, r := range v.Node {
			out.Node = replaceOrAdd(out.Node, r, func(x NodeRule) bool { return x.Tag == r.Tag })
		}
		for _, r := range v.State {
			out.State = replaceOrAdd(out.State, r, func(x StateRule) bool { return x.Name == r.Name })
		}
		for _, r := range v.Action {
			out.Action = replaceOrAdd(out.Action, r, func(x ActionDef) bool { return x.Name == r.Name })
		}
	}
	return &out
}

func replaceOrAdd[T any](l []T, v T, same func(T) bool) []T {
	for i := range l {
		if same(l[i]) {
			l[i] = v
			return l
		}
	}
	return append(l, v)
}

// VersionFromScreen reads the program's version from a screen's text, when
// the profile says how.
func (p *Profile) VersionFromScreen(text string) string {
	if p.Meta.VersionFromScreen == nil {
		return ""
	}
	if m := p.Meta.VersionFromScreen.FindStringSubmatch(text); len(m) > 1 {
		return m[1]
	}
	return ""
}

// Matches reports whether the profile is for a program: its process name,
// and its version when known.
func (p *Profile) Matches(command, version string) bool {
	if p.Meta.Match.Command == "" || p.Meta.Match.Command != command {
		return false
	}
	return version == "" || p.Meta.Match.Version == "" || versionInRange(version, p.Meta.Match.Version)
}

// StateNames are the states, in order, each once.
func (p *Profile) StateNames() []string {
	var out []string
	seen := map[string]bool{}
	for _, s := range p.State {
		if !seen[s.Name] {
			seen[s.Name] = true
			out = append(out, s.Name)
		}
	}
	return out
}

// ActionDef is a named action, or nil.
func (p *Profile) ActionDef(name string) *ActionDef {
	for i := range p.Action {
		if p.Action[i].Name == name {
			return &p.Action[i]
		}
	}
	return nil
}

// Variables are the names an action's $variables use.
func (a *ActionDef) Variables() []string { return a.variables }

// ---- versions

func parseVersion(v string) []int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	var out []int
	for _, part := range strings.FieldsFunc(v, func(r rune) bool { return r < '0' || r > '9' }) {
		n, _ := strconv.Atoi(part)
		out = append(out, n)
	}
	return out
}

func cmpVersion(a, b []int) int {
	for i := range max(len(a), len(b)) {
		x, y := 0, 0
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}

type bound struct {
	op string
	v  []int
}

func parseRange(r string) []bound {
	var out []bound
	for _, part := range strings.Split(r, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		i := strings.IndexFunc(part, func(c rune) bool { return (c >= '0' && c <= '9') || c == 'v' })
		if i < 0 {
			return nil
		}
		op := strings.TrimSpace(part[:i])
		switch op {
		case "", "=", ">=", "<=", ">", "<":
		default:
			return nil
		}
		v := parseVersion(part[i:])
		if len(v) == 0 {
			return nil
		}
		out = append(out, bound{op, v})
	}
	return out
}

// versionInRange reports whether a version is in a range such as
// ">=2.1, <2.2"; "=2.1" holds for 2.1.x.
func versionInRange(version, r string) bool {
	bounds := parseRange(r)
	if bounds == nil {
		return false
	}
	v := parseVersion(version)
	for _, b := range bounds {
		o := cmpVersion(v, b.v)
		ok := false
		switch b.op {
		case "", "=":
			ok = len(v) >= len(b.v) && cmpVersion(v[:len(b.v)], b.v) == 0
		case ">=":
			ok = o >= 0
		case "<=":
			ok = o <= 0
		case ">":
			ok = o > 0
		case "<":
			ok = o < 0
		}
		if !ok {
			return false
		}
	}
	return true
}

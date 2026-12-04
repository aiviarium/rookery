package tui

import (
	"fmt"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/aiviarium/rookery/rookery/term"
)

// StepKind is what a step of an action does.
type StepKind string

// The steps.
const (
	StepKey    StepKind = "key"
	StepType   StepKind = "type"
	StepPaste  StepKind = "paste"
	StepSelect StepKind = "select"
	StepWait   StepKind = "wait"
)

// Step is one step of an action, its variables filled in.
type Step struct {
	Kind StepKind
	// Keys are key names, for key.
	Keys []string
	// Text is what type or paste sends.
	Text   string
	Select *SelectStep
	// Wait is the condition a wait step waits for, at most Timeout.
	Wait    *Cond
	Timeout time.Duration
}

// SelectStep moves a menu's selection onto an item.
type SelectStep struct {
	// In is the menu's tag.
	In string `yaml:"in"`
	// Index is the item's position, from 0.
	Index *Index `yaml:"index"`
	// Label is a part of the item's label or text, in any case.
	Label string `yaml:"label"`
	// Option is the item's key (1), its shortcut, or a part of its label.
	Option string `yaml:"option"`
	// Confirm presses Enter once the item is selected.
	Confirm bool `yaml:"confirm"`
	// Hold is how long the selection has to stay on the item; 200 ms by
	// default, since a program redrawing as it starts can reset it.
	Hold    *Dur `yaml:"hold"`
	Timeout *Dur `yaml:"timeout"`
}

// Action is an action with its variables filled in.
type Action struct {
	Name    string
	Require *Cond
	Steps   []Step
	Expect  *Cond
}

// DefaultStepTimeout bounds a wait step without a timeout of its own.
const DefaultStepTimeout = 5 * time.Second

// Compile fills an action's variables in and reads its steps.
func (p *Profile) Compile(name string, vars map[string]string) (*Action, error) {
	a := p.ActionDef(name)
	if a == nil {
		return nil, fmt.Errorf("the profile %s has no action %q", p.ID(), name)
	}
	if vars == nil {
		vars = map[string]string{}
	}
	return a.compile(vars, nil)
}

// compile reads an action with vars; with vars nil every variable is a
// placeholder and its name goes into names, which is how a profile is
// checked when it is read.
func (a *ActionDef) compile(vars map[string]string, names map[string]bool) (*Action, error) {
	sub := func(n *yaml.Node) (*yaml.Node, error) { return substitute(n, vars, names) }
	out := &Action{Name: a.Name}
	if a.Name == "" {
		return nil, fmt.Errorf("an action without a name")
	}
	for _, c := range []struct {
		n   *yaml.Node
		dst **Cond
		why string
	}{{&a.Require, &out.Require, "require"}, {&a.Expect, &out.Expect, "expect"}} {
		if c.n.Kind == 0 {
			continue
		}
		n, err := sub(c.n)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", c.why, err)
		}
		cond := &Cond{}
		if err := decodeNode(n, cond); err != nil {
			return nil, fmt.Errorf("%s: %w", c.why, err)
		}
		*c.dst = cond
	}
	for i := range a.Steps {
		n, err := sub(&a.Steps[i])
		if err != nil {
			return nil, fmt.Errorf("step %d: %w", i+1, err)
		}
		st, err := readStep(n)
		if err != nil {
			return nil, fmt.Errorf("step %d: %w", i+1, err)
		}
		out.Steps = append(out.Steps, st)
	}
	return out, nil
}

// decodeNode decodes a YAML node strictly: an unknown key is an error.
func decodeNode(n *yaml.Node, out any) error {
	b, err := yaml.Marshal(n)
	if err != nil {
		return err
	}
	return decodeStrict(b, out)
}

func readStep(n *yaml.Node) (Step, error) {
	var raw struct {
		Key     *Strings    `yaml:"key"`
		Keys    *Strings    `yaml:"keys"`
		Type    *string     `yaml:"type"`
		Paste   *string     `yaml:"paste"`
		Select  *SelectStep `yaml:"select"`
		Wait    *Cond       `yaml:"wait"`
		Timeout *Dur        `yaml:"timeout"`
	}
	if err := decodeNode(n, &raw); err != nil {
		return Step{}, err
	}
	switch {
	case raw.Key != nil || raw.Keys != nil:
		keys := raw.Key
		if keys == nil {
			keys = raw.Keys
		}
		if _, err := term.EncodeKeys(*keys, term.Modes{}); err != nil {
			return Step{}, err
		}
		return Step{Kind: StepKey, Keys: *keys}, nil
	case raw.Type != nil:
		return Step{Kind: StepType, Text: *raw.Type}, nil
	case raw.Paste != nil:
		return Step{Kind: StepPaste, Text: *raw.Paste}, nil
	case raw.Select != nil:
		s := raw.Select
		if s.In == "" || (s.Index == nil && s.Label == "" && s.Option == "") {
			return Step{}, fmt.Errorf("select needs in, and index, label or option")
		}
		return Step{Kind: StepSelect, Select: s}, nil
	case raw.Wait != nil:
		t := DefaultStepTimeout
		switch {
		case raw.Timeout != nil:
			t = time.Duration(*raw.Timeout)
		case raw.Wait.Within != nil:
			t = time.Duration(*raw.Wait.Within)
		}
		return Step{Kind: StepWait, Wait: raw.Wait, Timeout: t}, nil
	}
	return Step{}, fmt.Errorf("a step is key, type, paste, select or wait")
}

// substitute fills $name and ${name} in a node's strings; $$ is a dollar
// sign. With vars nil every variable is "0" and its name goes into names.
func substitute(n *yaml.Node, vars map[string]string, names map[string]bool) (*yaml.Node, error) {
	out := *n
	if n.Kind == yaml.ScalarNode {
		if strings.Contains(n.Value, "$") {
			v, err := substituteString(n.Value, vars, names)
			if err != nil {
				return nil, err
			}
			// What is filled in stays a string, whatever it looks like.
			out.Value, out.Tag, out.Style = v, "!!str", yaml.DoubleQuotedStyle
		}
		return &out, nil
	}
	out.Content = nil
	for _, c := range n.Content {
		s, err := substitute(c, vars, names)
		if err != nil {
			return nil, err
		}
		out.Content = append(out.Content, s)
	}
	return &out, nil
}

func substituteString(s string, vars map[string]string, names map[string]bool) (string, error) {
	var b strings.Builder
	rs := []rune(s)
	for i := 0; i < len(rs); {
		if rs[i] != '$' {
			b.WriteRune(rs[i])
			i++
			continue
		}
		if i+1 < len(rs) && rs[i+1] == '$' {
			b.WriteRune('$')
			i += 2
			continue
		}
		var name string
		next := 0
		if i+1 < len(rs) && rs[i+1] == '{' {
			end := -1
			for j := i + 2; j < len(rs); j++ {
				if rs[j] == '}' {
					end = j
					break
				}
			}
			if end < 0 {
				return "", fmt.Errorf("an unclosed ${ in %q", s)
			}
			name, next = string(rs[i+2:end]), end+1
		} else {
			j := i + 1
			for j < len(rs) && (rs[j] == '_' || rs[j] == '-' || (rs[j] >= 'a' && rs[j] <= 'z') || (rs[j] >= 'A' && rs[j] <= 'Z') || (rs[j] >= '0' && rs[j] <= '9')) {
				j++
			}
			name, next = string(rs[i+1:j]), j
		}
		if name == "" {
			b.WriteRune('$')
			i++
			continue
		}
		if vars == nil {
			names[name] = true
			b.WriteString("0")
		} else {
			v, ok := vars[name]
			if !ok {
				return "", fmt.Errorf("the variable $%s is missing", name)
			}
			b.WriteString(v)
		}
		i = next
	}
	return b.String(), nil
}

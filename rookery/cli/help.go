package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/aiviarium/sparrow/go/node"
)

// sections are the headings of the command reference, each before the
// command it starts with; the commands follow in commands()'s order.
var sections = map[string]string{
	"login":            "Signing in",
	"host list":        "Hosts",
	"apply":            "Profiles and applying",
	"provisioner list": "Provisioners and machines",
	"job watch":        "Jobs",
	"plugin list":      "Plugins",
	"exec":             "On a host, through the hub",
	"hostd":            "On the host itself",
	"mesh join":        "The mesh",
	"server install":   "The server",
	"hub-config":       "Services the units run",
	"version":          "Other",
}

// Reference is the command reference (`rookery help --json`, the release's
// cli.json): every command with its arguments and the flags its own flag set
// defines, in commands()'s order, grouped under the sections.
type Reference struct {
	Program string  `json:"program"`
	Intro   string  `json:"intro"`
	Groups  []Group `json:"groups"`
}

// Group is a section of the reference.
type Group struct {
	Title    string       `json:"title"`
	Commands []CommandRef `json:"commands"`
}

// CommandRef is one command: its words, its usage line, its summary as a
// sentence, and its flags sorted by name.
type CommandRef struct {
	Name    string    `json:"name"`
	Usage   string    `json:"usage"`
	Summary string    `json:"summary"`
	Flags   []FlagRef `json:"flags"`
}

// FlagRef is one flag. Value names the value it takes (VALUE, N, DURATION),
// empty for a switch; Default is empty where the default is the zero value.
type FlagRef struct {
	Name    string `json:"name"`
	Value   string `json:"value,omitempty"`
	Default string `json:"default,omitempty"`
	Help    string `json:"help"`
}

const intro = "Every rookery command with its arguments and flags, as the program's own help gives them. `rookery help` lists the commands, and `rookery COMMAND --help` prints a command's flags. A flag takes one dash or two, and comes after the command's words. HOST is a host's name, or its node name `host.<id>`. On the server, `rookery --local COMMAND` runs any command over rookery serve's local socket, as root or the rookery account, instead of through the hub."

func reference() (*Reference, error) {
	cmds := commands()
	if _, ok := sections[cmds[0].name]; !ok {
		return nil, fmt.Errorf("the first command, %s, starts no section", cmds[0].name)
	}
	ref := &Reference{Program: "rookery", Intro: intro}
	for _, c := range cmds {
		if title, ok := sections[c.name]; ok {
			ref.Groups = append(ref.Groups, Group{Title: title})
		}
		cr := CommandRef{
			Name:    c.name,
			Usage:   strings.TrimSpace("rookery " + c.name + " " + c.args),
			Summary: strings.ToUpper(c.summary[:1]) + c.summary[1:] + ".",
			Flags:   []FlagRef{},
		}
		if fs := commandFlags(c); fs != nil {
			fs.VisitAll(func(f *flag.Flag) { cr.Flags = append(cr.Flags, flagRef(f)) })
		}
		g := &ref.Groups[len(ref.Groups)-1]
		g.Commands = append(g.Commands, cr)
	}
	return ref, nil
}

func writeJSON(w io.Writer) error {
	ref, err := reference()
	if err != nil {
		return err
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(ref)
}

// markdown writes docs/cli.md (`rookery help --markdown`, make
// cli-reference) from the reference.
func markdown(w io.Writer) error {
	ref, err := reference()
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "# Command line\n\n<!-- Written by `rookery help --markdown` (make cli-reference); CI checks it. -->\n\n%s\n", ref.Intro)
	r := strings.NewReplacer("|", `\|`, "<", "&lt;", "{", "&#123;")
	for _, g := range ref.Groups {
		fmt.Fprintf(w, "\n## %s\n", g.Title)
		for _, c := range g.Commands {
			fmt.Fprintf(w, "\n### `rookery %s`\n\n%s\n", c.Name, c.Summary)
			fmt.Fprintf(w, "\n```text\n%s\n```\n", c.Usage)
			if len(c.Flags) == 0 {
				continue
			}
			fmt.Fprint(w, "\n| Flag | Meaning |\n| --- | --- |\n")
			for _, f := range c.Flags {
				help := f.Help
				if f.Default != "" {
					help += " (default " + f.Default + ")"
				}
				value := ""
				if f.Value != "" {
					value = " " + f.Value
				}
				fmt.Fprintf(w, "| `--%s%s` | %s |\n", f.Name, value, r.Replace(help))
			}
		}
	}
	return nil
}

// commandFlags runs a command with --help and returns the flag set it
// made, or nil. The command runs with a cancelled context, no hub and no
// input, so it reaches nothing. A command that reads its words before it
// makes its flags is run again with the words its usage names.
func commandFlags(c command) *flag.FlagSet {
	try := func(args []string) *flag.FlagSet {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		e := &Env{Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: io.Discard, Version: "help", Hub: noHub{}}
		var got *flag.FlagSet
		e.flagSet = func(fs *flag.FlagSet) {
			if got == nil {
				got = fs
			}
		}
		_ = c.run(ctx, e, args)
		return got
	}
	if fs := try([]string{"--help"}); fs != nil {
		return fs
	}
	var words []string
	for _, w := range strings.Fields(c.args) {
		if strings.HasPrefix(w, "[") || strings.HasPrefix(w, "-") || w == "..." {
			break
		}
		w, _, _ = strings.Cut(w, "|")
		words = append(words, w)
	}
	if len(words) == 0 {
		return nil
	}
	return try(append(words, "--help"))
}

// flagRef is a flag as flag.PrintDefaults says it.
func flagRef(f *flag.Flag) FlagRef {
	name, usage := flag.UnquoteUsage(f)
	ref := FlagRef{Name: f.Name, Help: usage}
	switch {
	case strings.Contains(f.Usage, "`"):
		// The usage names the value: keep the name marked in it.
		ref.Help, ref.Value = f.Usage, "VALUE"
	case name == "int" || name == "uint":
		ref.Value = "N"
	case name == "duration":
		ref.Value = "DURATION"
	case name != "":
		ref.Value = "VALUE"
	}
	if d := f.DefValue; d != "" && d != "false" && d != "0" && d != "0s" && d != "[]" {
		if fmt.Sprintf("%T", f.Value) == "*flag.stringValue" {
			d = fmt.Sprintf("%q", d)
		}
		ref.Default = d
	}
	return ref
}

// noHub is the hub of a command run for its flags.
type noHub struct{}

func (noHub) Connect(context.Context) (*node.Node, error) {
	return nil, errors.New("no hub while writing the command reference")
}

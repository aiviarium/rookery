package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/aiviarium/sparrow/go/node"
)

// sections are the headings of the command reference, each before the
// command it starts with; the commands follow in commands()'s order.
var sections = map[string]string{
	"login":             "Signing in",
	"host list":         "Hosts",
	"apply":             "Profiles and applying",
	"provisioner types": "Provisioners and machines",
	"job watch":         "Jobs",
	"plugin list":       "Plugins and webhooks",
	"action list":       "On a host, through the hub",
	"hostd":             "On the host itself",
	"mesh join":         "The mesh",
	"media fetch":       "Installer media",
	"server install":    "The server",
	"hub":               "Services the units run",
	"version":           "Other",
}

// markdown writes the command reference, docs/content/docs/(guide)/reference/cli.mdx
// (`rookery help --markdown`, make cli-reference): every command with its
// arguments and the flags its own flag set defines.
func markdown(w io.Writer) error {
	cmds := commands()
	if _, ok := sections[cmds[0].name]; !ok {
		return fmt.Errorf("the first command, %s, starts no section", cmds[0].name)
	}
	fmt.Fprint(w, `---
title: Command line
description: Every rookery command with its arguments and flags, as the program's own help gives them.
icon: SquareTerminal
---

{/* Written by `+"`rookery help --markdown`"+` (make cli-reference); the docs job checks it. */}

`+"`rookery help`"+` lists the commands, and `+"`rookery COMMAND --help`"+` prints a command's flags. A flag takes one dash or two, and comes after the command's words. HOST is a host's name, or its node name `+"`host.<id>`"+`.
`)
	for _, c := range cmds {
		if title, ok := sections[c.name]; ok {
			fmt.Fprintf(w, "\n## %s\n", title)
		}
		fmt.Fprintf(w, "\n### `rookery %s`\n\n%s.\n", c.name, strings.ToUpper(c.summary[:1])+c.summary[1:])
		fmt.Fprintf(w, "\n```text\n%s\n```\n", strings.TrimSpace("rookery "+c.name+" "+c.args))
		fs := commandFlags(c)
		if fs == nil {
			continue
		}
		var rows []string
		fs.VisitAll(func(f *flag.Flag) { rows = append(rows, flagRow(f)) })
		if len(rows) == 0 {
			continue
		}
		sort.Strings(rows)
		fmt.Fprint(w, "\n| Flag | Meaning |\n| --- | --- |\n")
		for _, r := range rows {
			fmt.Fprintln(w, r)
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

// flagRow is a flag's row of the table, as flag.PrintDefaults says it.
func flagRow(f *flag.Flag) string {
	name, usage := flag.UnquoteUsage(f)
	value := ""
	switch {
	case strings.Contains(f.Usage, "`"):
		// The usage names the value: keep the name marked in it.
		usage, value = f.Usage, " VALUE"
	case name == "int" || name == "uint":
		value = " N"
	case name == "duration":
		value = " DURATION"
	case name != "":
		value = " VALUE"
	}
	if d := f.DefValue; d != "" && d != "false" && d != "0" && d != "0s" && d != "[]" {
		if fmt.Sprintf("%T", f.Value) == "*flag.stringValue" {
			d = fmt.Sprintf("%q", d)
		}
		usage += " (default " + d + ")"
	}
	r := strings.NewReplacer("|", `\|`, "<", "&lt;", "{", "&#123;")
	return fmt.Sprintf("| `--%s%s` | %s |", f.Name, value, r.Replace(usage))
}

// noHub is the hub of a command run for its flags.
type noHub struct{}

func (noHub) Connect(context.Context) (*node.Node, error) {
	return nil, errors.New("no hub while writing the command reference")
}

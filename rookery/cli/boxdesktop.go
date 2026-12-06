package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/aiviarium/rookery/rookery/boxdesktop"
)

// box desktop and box mcp: the desktop tools of an agent's machine. They
// run their programs on the display, so they never reach rookeryd.

const boxDesktopUsage = "box desktop TOOL [ARGS...] [--json-args JSON] [--out FILE] | pause | resume"

// takeFlag removes --name VALUE from the words.
func takeFlag(words []string, names ...string) ([]string, string, bool, error) {
	for i, w := range words {
		for _, name := range names {
			if w != name {
				continue
			}
			if i+1 >= len(words) {
				return nil, "", false, usagef("%s needs a value", name)
			}
			return append(append([]string{}, words[:i]...), words[i+2:]...), words[i+1], true, nil
		}
	}
	return words, "", false, nil
}

func runBoxDesktop(ctx context.Context, e *Env, verb string, words []string) error {
	boxdesktop.Version = e.Version
	boxdesktop.EnterEnvironment(append([]string{"box", verb}, words...))
	d := boxdesktop.New()
	if verb == "mcp" {
		return d.ServeMCP(ctx, e.Stdin, e.Stdout)
	}
	words, out, hasOut, err := takeFlag(words, "--out", "--output")
	if err != nil {
		return err
	}
	words, jsonArgs, hasJSON, err := takeFlag(words, "--json-args")
	if err != nil {
		return err
	}
	if len(words) == 0 {
		return usagef("%s", boxDesktopUsage)
	}
	command, words := words[0], words[1:]
	if command == "pause" || command == "resume" {
		if err := d.SetPaused(command == "pause"); err != nil {
			return err
		}
		fmt.Fprintln(e.Stdout, command)
		return nil
	}
	var args boxdesktop.Args
	if hasJSON {
		dec := json.NewDecoder(strings.NewReader(jsonArgs))
		dec.UseNumber()
		if err := dec.Decode(&args); err != nil {
			return usagef("--json-args: %v", err)
		}
	} else if args, err = boxdesktop.ToolArgs(command, words); err != nil {
		return usageError{err}
	}
	// A recording's --out is its file, not where to put an image.
	if hasOut && (command == "record_audio" || command == "record_screen") {
		args["out"] = out
	}
	res, err := d.Perform(ctx, command, args)
	if err != nil {
		return err
	}
	if res.Image == nil {
		fmt.Fprintln(e.Stdout, res.Text)
		return nil
	}
	if out == "-" {
		_, err := e.Stdout.Write(res.Image)
		return err
	}
	if !hasOut {
		f, err := os.CreateTemp("", "box-screenshot-*.png")
		if err != nil {
			return err
		}
		out = f.Name()
		f.Close()
	}
	if out, err = filepath.Abs(out); err != nil {
		return err
	}
	if err := os.WriteFile(out, res.Image, 0o644); err != nil {
		return err
	}
	meta, _ := json.Marshal(map[string]any{"path": out, "width": res.Width, "height": res.Height,
		"scale": json.Number(strconv.FormatFloat(res.Scale, 'f', -1, 64))})
	fmt.Fprintln(e.Stdout, string(meta))
	return nil
}

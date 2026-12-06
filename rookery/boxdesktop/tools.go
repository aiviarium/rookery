// Package boxdesktop is the desktop tools `box desktop` and `box mcp`
// offer agents: screenshots, the mouse and keyboard, windows, the
// clipboard and the accessibility tree, behind one lock, as scrot,
// xdotool, wmctrl, xclip, ImageMagick and an AT-SPI helper.
package boxdesktop

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Version is the version box reports to an MCP client.
var Version = "dev"

type prop struct {
	Name, Type string
	Required   bool
}

type tool struct {
	Name, Description string
	Props             []prop
	// Input marks the tools that act on the desktop: they refuse while a
	// person has paused the desktop for a takeover.
	Input bool
}

func p(name, typ string) prop   { return prop{Name: name, Type: typ} }
func req(name, typ string) prop { return prop{Name: name, Type: typ, Required: true} }

// Tools is every tool, in the order MCP lists them.
var Tools = []tool{
	{Name: "screenshot", Description: "Capture the shared desktop as PNG. window (an X window id) or region (x,y,w,h) captures part of it; grid N draws a labelled grid every N screen pixels; scale W shrinks the image to W pixels wide. The result's scale is the screen pixels per image pixel: multiply image coordinates by it. Grid labels are screen coordinates.",
		Props: []prop{p("window", "string"), p("region", "string"), p("grid", "integer"), p("scale", "integer")}},
	{Name: "click", Description: "Click a screen coordinate.", Input: true,
		Props: []prop{req("x", "integer"), req("y", "integer"), p("button", "integer")}},
	{Name: "double_click", Description: "Double-click a screen coordinate.", Input: true,
		Props: []prop{req("x", "integer"), req("y", "integer"), p("button", "integer")}},
	{Name: "drag", Description: "Press at one screen coordinate, move to another and release.", Input: true,
		Props: []prop{req("x1", "integer"), req("y1", "integer"), req("x2", "integer"), req("y2", "integer"), p("button", "integer")}},
	{Name: "move", Description: "Move the pointer to a screen coordinate, to hover.", Input: true,
		Props: []prop{req("x", "integer"), req("y", "integer")}},
	{Name: "mouse_down", Description: "Press a mouse button and hold it.", Input: true, Props: []prop{p("button", "integer")}},
	{Name: "mouse_up", Description: "Release a mouse button.", Input: true, Props: []prop{p("button", "integer")}},
	{Name: "type", Description: "Type literal UTF-8 text.", Input: true, Props: []prop{req("text", "string")}},
	{Name: "key", Description: "Press an xdotool key chord, e.g. ctrl+l or ctrl+shift+t.", Input: true, Props: []prop{req("key", "string")}},
	{Name: "hold_key", Description: "Hold a key down until release_key, e.g. shift.", Input: true, Props: []prop{req("key", "string")}},
	{Name: "release_key", Description: "Release a key held by hold_key.", Input: true, Props: []prop{req("key", "string")}},
	{Name: "scroll", Description: "Scroll up or down a number of steps.", Input: true,
		Props: []prop{req("direction", "string"), p("steps", "integer")}},
	{Name: "clipboard", Description: "Read the clipboard text."},
	{Name: "windows", Description: "List the windows: id, desktop, pid, position, size and title."},
	{Name: "focus", Description: "Focus a window by its id from windows.", Input: true, Props: []prop{req("id", "string")}},
	{Name: "wait_change", Description: "Wait until the screen, or a region, changes; returns whether it did and after how many milliseconds.",
		Props: []prop{p("timeout_ms", "integer"), p("region", "string")}},
	{Name: "tree", Description: "The accessibility (AT-SPI) tree of the desktop, or of one window, as JSON with role, name, states, bounds, actions and a path for click_element.",
		Props: []prop{p("window", "string")}},
	{Name: "click_element", Description: "Act on an element of tree by its path: its first action, or a click at the centre of its bounds.", Input: true,
		Props: []prop{req("path", "string")}},
}

func find(name string) *tool {
	for i := range Tools {
		if Tools[i].Name == name {
			return &Tools[i]
		}
	}
	return nil
}

// Args are a tool's arguments.
type Args map[string]any

func toInt(v any) (int64, bool) {
	switch n := v.(type) {
	case int:
		return int64(n), true
	case int64:
		return n, true
	case float64:
		if n == float64(int64(n)) {
			return int64(n), true
		}
	case json.Number:
		i, err := n.Int64()
		return i, err == nil
	}
	return 0, false
}

func (a Args) integer(key string, low, high int64, def *int64) (int64, error) {
	v, ok := a[key]
	var n int64
	switch {
	case !ok && def != nil:
		n, ok = *def, true
	case ok:
		n, ok = toInt(v)
	}
	if !ok || n < low || n > high {
		return 0, fmt.Errorf("%s must be an integer from %d to %d", key, low, high)
	}
	return n, nil
}

func (a Args) text(key string, limit int) (string, error) {
	s, ok := a[key].(string)
	if !ok || s == "" || utf8.RuneCountInString(s) > limit || strings.ContainsRune(s, 0) {
		return "", fmt.Errorf("%s must be nonempty text, at most %d characters, without NUL", key, limit)
	}
	return s, nil
}

// optional is text that may be left out, but not empty when given.
func (a Args) optional(key string, limit int) (string, error) {
	if _, ok := a[key]; !ok {
		return "", nil
	}
	return a.text(key, limit)
}

func def(n int64) *int64 { return &n }

// ToolArgs is the arguments object for a tool from the words after its
// name on the command line.
func ToolArgs(command string, words []string) (Args, error) {
	num := func(s string) any {
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n
		}
		return s
	}
	bad := fmt.Errorf("usage: box desktop %s …", command)
	n := len(words)
	switch command {
	case "clipboard", "windows":
		if n == 0 {
			return Args{}, nil
		}
	case "screenshot":
		return screenshotArgs(words)
	case "click", "double_click":
		if n == 2 {
			return Args{"x": num(words[0]), "y": num(words[1])}, nil
		}
		if n == 3 {
			return Args{"x": num(words[0]), "y": num(words[1]), "button": num(words[2])}, nil
		}
	case "move":
		if n == 2 {
			return Args{"x": num(words[0]), "y": num(words[1])}, nil
		}
	case "drag":
		if n == 4 || n == 5 {
			a := Args{"x1": num(words[0]), "y1": num(words[1]), "x2": num(words[2]), "y2": num(words[3])}
			if n == 5 {
				a["button"] = num(words[4])
			}
			return a, nil
		}
	case "mouse_down", "mouse_up":
		if n == 0 {
			return Args{}, nil
		}
		if n == 1 {
			return Args{"button": num(words[0])}, nil
		}
	case "type":
		if n >= 1 {
			return Args{"text": strings.Join(words, " ")}, nil
		}
	case "key", "hold_key", "release_key":
		if n == 1 {
			return Args{"key": words[0]}, nil
		}
	case "scroll":
		if n == 1 {
			return Args{"direction": words[0]}, nil
		}
		if n == 2 {
			return Args{"direction": words[0], "steps": num(words[1])}, nil
		}
	case "focus":
		if n == 1 {
			return Args{"id": words[0]}, nil
		}
	case "wait_change":
		switch {
		case n == 0:
			return Args{}, nil
		case n == 1 && strings.Contains(words[0], ","):
			return Args{"region": words[0]}, nil
		case n == 1:
			return Args{"timeout_ms": num(words[0])}, nil
		case n == 2:
			return Args{"timeout_ms": num(words[0]), "region": words[1]}, nil
		}
	case "tree":
		if n == 0 {
			return Args{}, nil
		}
		if n == 1 {
			return Args{"window": words[0]}, nil
		}
	case "click_element":
		if n == 1 {
			return Args{"path": words[0]}, nil
		}
	}
	return nil, bad
}

func screenshotArgs(words []string) (Args, error) {
	a := Args{}
	for i := 0; i < len(words); i++ {
		name := strings.TrimPrefix(words[i], "--")
		switch name {
		case "window", "region", "grid", "scale":
		default:
			return nil, fmt.Errorf("usage: box desktop screenshot [--window ID] [--region X,Y,W,H] [--grid N] [--scale WIDTH] [--out FILE]")
		}
		if !strings.HasPrefix(words[i], "--") || i+1 >= len(words) {
			return nil, fmt.Errorf("%s needs a value", words[i])
		}
		i++
		if name == "grid" || name == "scale" {
			if n, err := strconv.ParseInt(words[i], 10, 64); err == nil {
				a[name] = n
				continue
			}
		}
		a[name] = words[i]
	}
	return a, nil
}

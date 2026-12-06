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
	// Items is an array's element type.
	Items    string
	Required bool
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
	{Name: "record_audio", Description: "Record the shared desktop's sound (the rookery sink's monitor) as a WAV for seconds (1 to 600, 10 by default), or with action start until action stop. Answers path, seconds and bytes.",
		Props: []prop{p("seconds", "integer"), p("out", "string"), p("action", "string")}},
	{Name: "record_screen", Description: "Record the shared desktop as an MP4 for seconds (1 to 600, 10 by default), or with action start until action stop; whole or region, at fps (1 to 60, 15 by default), with sound when audio. Answers path, seconds, bytes, width and height.",
		Props: []prop{p("seconds", "integer"), p("audio", "boolean"), p("fps", "integer"), p("region", "string"), p("out", "string"), p("action", "string")}},
	{Name: "video_info", Description: "A video's duration in seconds, width, height, frames a second, video and audio codecs, and bytes.",
		Props: []prop{req("path", "string")}},
	{Name: "video_frames", Description: "Write PNG frames of a video: at the seconds in at, or every every_s from the start (default 1), at most max (20), scaled to scale pixels wide (default 1280). Answers their paths, and the images in MCP.",
		Props: []prop{req("path", "string"), p("every_s", "number"), prop{Name: "at", Type: "array", Items: "number"}, p("max", "integer"), p("scale", "integer")}},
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

func defFloat(n float64) *float64 { return &n }

func (a Args) boolean(key string, def bool) (bool, error) {
	v, ok := a[key]
	if !ok {
		return def, nil
	}
	b, ok := v.(bool)
	if !ok {
		return false, fmt.Errorf("%s must be true or false", key)
	}
	return b, nil
}

func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case float64:
		return n, true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}

func (a Args) number(key string, low, high float64, def *float64) (float64, error) {
	v, ok := a[key]
	var n float64
	switch {
	case !ok && def != nil:
		n, ok = *def, true
	case ok:
		n, ok = toFloat(v)
	}
	if !ok || n < low || n > high {
		return 0, fmt.Errorf("%s must be a number from %g to %g", key, low, high)
	}
	return n, nil
}

// floats is a list of seconds: an array of numbers, or a comma-separated
// string on the command line.
func (a Args) floats(key string, low, high float64, limit int) ([]float64, error) {
	v, ok := a[key]
	if !ok {
		return nil, nil
	}
	var items []any
	switch list := v.(type) {
	case []any:
		items = list
	case []float64:
		items = make([]any, len(list))
		for i := range list {
			items[i] = list[i]
		}
	case string:
		for _, f := range strings.Split(list, ",") {
			items = append(items, strings.TrimSpace(f))
		}
	default:
		return nil, fmt.Errorf("%s must be a list of seconds", key)
	}
	if len(items) > limit {
		return nil, fmt.Errorf("%s may name at most %d values", key, limit)
	}
	out := make([]float64, 0, len(items))
	for _, item := range items {
		n, ok := toFloat(item)
		if !ok {
			if s, is := item.(string); is {
				var err error
				n, err = strconv.ParseFloat(s, 64)
				ok = err == nil
			}
		}
		if !ok || n < low || n > high {
			return nil, fmt.Errorf("%s must be seconds from %g to %g", key, low, high)
		}
		out = append(out, n)
	}
	return out, nil
}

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
	case "record_audio":
		if n == 1 && (words[0] == "start" || words[0] == "stop") {
			return Args{"action": words[0]}, nil
		}
		switch n {
		case 0:
			return Args{}, nil
		case 1:
			if v := num(words[0]); v != words[0] {
				return Args{"seconds": v}, nil
			}
			return Args{"out": words[0]}, nil
		case 2:
			return Args{"seconds": num(words[0]), "out": words[1]}, nil
		}
	case "record_screen":
		if n == 1 && (words[0] == "start" || words[0] == "stop") {
			return Args{"action": words[0]}, nil
		}
		a := Args{}
		for i := 0; i < n; i++ {
			switch words[i] {
			case "--audio":
				a["audio"] = true
			case "--seconds", "--fps", "--region", "--out":
				if i+1 >= n {
					return nil, fmt.Errorf("%s needs a value", words[i])
				}
				i++
				if words[i-1] == "--seconds" || words[i-1] == "--fps" {
					a[strings.TrimPrefix(words[i-1], "--")] = num(words[i])
				} else {
					a[strings.TrimPrefix(words[i-1], "--")] = words[i]
				}
			default:
				v := num(words[i])
				if _, ok := a["seconds"]; !ok && v != words[i] {
					a["seconds"] = v
				} else if _, ok := a["out"]; !ok {
					a["out"] = words[i]
				} else {
					return nil, bad
				}
			}
		}
		return a, nil
	case "video_info":
		if n == 1 {
			return Args{"path": words[0]}, nil
		}
	case "video_frames":
		if n < 1 {
			break
		}
		a := Args{"path": words[0]}
		for i := 1; i < n; i++ {
			switch words[i] {
			case "--every", "--at", "--max", "--scale":
				if i+1 >= n {
					return nil, fmt.Errorf("%s needs a value", words[i])
				}
				i++
				key := strings.TrimPrefix(words[i-1], "--")
				if key == "every" {
					key = "every_s"
				}
				if key == "at" {
					a[key] = words[i]
				} else {
					a[key] = num(words[i])
				}
			default:
				return nil, fmt.Errorf("usage: box desktop video_frames PATH [--every S] [--at T,T,...] [--max N] [--scale WIDTH]")
			}
		}
		return a, nil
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

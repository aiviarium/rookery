package boxdesktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// HelperPath is where the workstation feature installs the AT-SPI helper.
const HelperPath = "/usr/local/lib/rookery/atspi-tree.py"

// commandTimeout is how long a program may run, as in the Rust box.
const commandTimeout = 20 * time.Second

// Runner runs a program and returns its standard output.
type Runner func(ctx context.Context, argv []string) ([]byte, error)

// Stream runs a program until it ends, calling line for each of its lines.
type Stream func(ctx context.Context, argv []string, line func(string)) error

// Desktop is the tools with the things they use, which a test replaces.
type Desktop struct {
	Run Runner
	// Stream runs a program that does not end, such as the watcher's xprop.
	Stream Stream
	// Lock holds the desktop lock until release is called, and says which
	// folder holds the lock and the pause marker.
	Lock func() (folder string, release func(), err error)
	// Start starts a recording, which keeps running until Signal stops it,
	// and Alive says whether a recording still runs.
	Start  func(ctx context.Context, argv []string) (pid int, err error)
	Signal func(pid int) error
	Alive  func(pid int) bool
	Sleep  func(time.Duration)
	Now    func() time.Time
	// RuntimeDir holds the recordings' pid files, and OutputDir their files
	// when out is not given.
	RuntimeDir string
	OutputDir  string
	TempDir    string
}

// New is the tools on this machine.
func New() *Desktop {
	runtime := Folder()
	return &Desktop{
		Run: ExecRunner, Stream: execStream, Lock: lockDesktop,
		Start: startProcess, Signal: signalStop, Alive: pidAlive,
		Sleep: time.Sleep, Now: time.Now,
		RuntimeDir: runtime, OutputDir: filepath.Join(runtime, "box"), TempDir: os.TempDir(),
	}
}

// Result is what a tool answers: text, or a PNG with its size and scale.
type Result struct {
	Text  string
	Image []byte
	// Width, Height and Scale describe an Image: Scale is the screen
	// pixels per image pixel.
	Width, Height int
	Scale         float64
	// Images are more images, such as a video's frames, which the text says
	// where they are.
	Images [][]byte
}

// ExecRunner runs the program, stopping it at its context's end.
func ExecRunner(ctx context.Context, argv []string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("command %s timed out", shown(argv))
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			msg := strings.TrimSpace(errOut.String())
			if len(msg) > 400 {
				msg = msg[:400]
			}
			return nil, fmt.Errorf("command %s returned non-zero exit status %d: %s", shown(argv), exit.ExitCode(), msg)
		}
		return nil, fmt.Errorf("%s: %w", argv[0], err)
	}
	return out.Bytes(), nil
}

func shown(argv []string) string {
	q := make([]string, len(argv))
	for i, a := range argv {
		q[i] = "'" + a + "'"
	}
	return "[" + strings.Join(q, ", ") + "]"
}

func (d *Desktop) run(ctx context.Context, argv ...string) ([]byte, error) {
	return d.runFor(ctx, commandTimeout, argv...)
}

func (d *Desktop) runFor(ctx context.Context, limit time.Duration, argv ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	return d.Run(ctx, argv)
}

var (
	windowID  = regexp.MustCompile(`^(0x[0-9a-fA-F]+|[0-9]+)$`)
	elemPath  = regexp.MustCompile(`^[0-9]+(/[0-9]+)*$`)
	paused    = "desktop.paused"
	errPaused = errors.New("desktop input paused for human takeover")
)

// Perform runs a tool. A tool takes the desktop lock for as long as it
// acts, except wait_change, which takes it for each screenshot only.
func (d *Desktop) Perform(ctx context.Context, name string, args Args) (*Result, error) {
	t := find(name)
	if t == nil || args == nil {
		return nil, errors.New("unknown desktop tool or invalid arguments")
	}
	for k := range args {
		known := false
		for _, pr := range t.Props {
			known = known || pr.Name == k
		}
		if !known {
			return nil, errors.New("unexpected tool argument")
		}
	}
	if name == "wait_change" {
		return d.waitChange(ctx, args)
	}
	// Sound and reading a video touch no window, so they need no lock.
	if locks(name) {
		folder, release, err := d.Lock()
		if err != nil {
			return nil, err
		}
		defer release()
		if t.Input {
			if _, err := os.Stat(folder + "/" + paused); err == nil {
				return nil, errPaused
			}
		}
	}
	switch name {
	case "screenshot":
		return d.screenshot(ctx, args)
	case "click":
		return d.pointer(ctx, args, "x", "y", 1, "click")
	case "double_click":
		return d.pointer(ctx, args, "x", "y", 1, "click", "--repeat", "2", "--delay", "80")
	case "move":
		return d.pointer(ctx, args, "x", "y", 0)
	case "drag":
		return d.drag(ctx, args)
	case "mouse_down", "mouse_up":
		b, err := args.integer("button", 1, 3, def(1))
		if err != nil {
			return nil, err
		}
		return d.ok(ctx, "xdotool", strings.ReplaceAll(name, "_", ""), strconv.FormatInt(b, 10))
	case "type":
		text, err := args.text("text", 16384)
		if err != nil {
			return nil, err
		}
		return d.ok(ctx, "xdotool", "type", "--clearmodifiers", "--delay", "1", "--", text)
	case "key", "hold_key", "release_key":
		key, err := args.text("key", 128)
		if err != nil {
			return nil, err
		}
		if strings.HasPrefix(key, "-") || strings.ContainsAny(key, " \t\r\n\v\f") {
			return nil, errors.New("invalid key chord")
		}
		switch name {
		case "hold_key":
			return d.ok(ctx, "xdotool", "keydown", key)
		case "release_key":
			return d.ok(ctx, "xdotool", "keyup", key)
		}
		return d.ok(ctx, "xdotool", "key", "--clearmodifiers", key)
	case "scroll":
		button := ""
		switch args["direction"] {
		case "up":
			button = "4"
		case "down":
			button = "5"
		default:
			return nil, errors.New("direction must be up or down")
		}
		steps, err := args.integer("steps", 1, 50, def(3))
		if err != nil {
			return nil, err
		}
		return d.ok(ctx, "xdotool", "click", "--repeat", strconv.FormatInt(steps, 10), "--delay", "50", button)
	case "clipboard":
		out, err := d.run(ctx, "xclip", "-selection", "clipboard", "-o")
		if err != nil {
			return nil, err
		}
		text := []rune(string(bytes.ToValidUTF8(out, []byte("�"))))
		if len(text) > 65536 {
			text = text[:65536]
		}
		return &Result{Text: string(text)}, nil
	case "windows":
		return d.windows(ctx)
	case "focus":
		id, err := args.text("id", 32)
		if err != nil || !windowID.MatchString(id) {
			return nil, errors.New("id must be a window id such as 0x04000007")
		}
		return d.ok(ctx, "wmctrl", "-ia", id)
	case "tree":
		return d.tree(ctx, args)
	case "click_element":
		return d.clickElement(ctx, args)
	case "record_audio":
		return d.recordAudio(ctx, args)
	case "record_screen":
		return d.recordScreen(ctx, args)
	case "video_info":
		return d.videoInfo(ctx, args)
	case "video_frames":
		return d.videoFrames(ctx, args)
	}
	return nil, errors.New("unknown desktop tool or invalid arguments")
}

// locks says whether a tool takes the desktop lock. A recording and reading
// a video do not act on a window, and a recording's whole length must not
// keep the agent from clicking and typing.
func locks(name string) bool {
	switch name {
	case "record_audio", "record_screen", "video_info", "video_frames":
		return false
	}
	return true
}

func (d *Desktop) ok(ctx context.Context, argv ...string) (*Result, error) {
	if _, err := d.run(ctx, argv...); err != nil {
		return nil, err
	}
	return &Result{Text: "ok"}, nil
}

// displaySize is the screen's width and height.
func (d *Desktop) displaySize(ctx context.Context) (int64, int64, error) {
	out, err := d.run(ctx, "xdotool", "getdisplaygeometry")
	if err != nil {
		return 0, 0, err
	}
	f := strings.Fields(string(out))
	if len(f) != 2 {
		return 0, 0, errors.New("not enough values to unpack (expected 2)")
	}
	w, e1 := strconv.ParseInt(f[0], 10, 64)
	h, e2 := strconv.ParseInt(f[1], 10, 64)
	if e1 != nil || e2 != nil {
		return 0, 0, errors.New("xdotool answered no display size")
	}
	return w, h, nil
}

// pointer moves to the point named by the two keys, and then, when
// button is not 0, runs verb (such as click) with the button.
func (d *Desktop) pointer(ctx context.Context, args Args, kx, ky string, button int64, verb ...string) (*Result, error) {
	w, h, err := d.displaySize(ctx)
	if err != nil {
		return nil, err
	}
	x, err := args.integer(kx, 0, w-1, nil)
	if err != nil {
		return nil, err
	}
	y, err := args.integer(ky, 0, h-1, nil)
	if err != nil {
		return nil, err
	}
	argv := []string{"xdotool", "mousemove", "--sync", strconv.FormatInt(x, 10), strconv.FormatInt(y, 10)}
	if button > 0 {
		b, err := args.integer("button", 1, 3, def(button))
		if err != nil {
			return nil, err
		}
		argv = append(argv, verb...)
		argv = append(argv, strconv.FormatInt(b, 10))
	}
	return d.ok(ctx, argv...)
}

func (d *Desktop) drag(ctx context.Context, args Args) (*Result, error) {
	w, h, err := d.displaySize(ctx)
	if err != nil {
		return nil, err
	}
	var p [4]string
	for i, k := range []string{"x1", "y1", "x2", "y2"} {
		limit := w
		if k[0] == 'y' {
			limit = h
		}
		v, err := args.integer(k, 0, limit-1, nil)
		if err != nil {
			return nil, err
		}
		p[i] = strconv.FormatInt(v, 10)
	}
	b, err := args.integer("button", 1, 3, def(1))
	if err != nil {
		return nil, err
	}
	bs := strconv.FormatInt(b, 10)
	// The short sleeps let the application see the press before the move.
	return d.ok(ctx, "xdotool", "mousemove", "--sync", p[0], p[1], "mousedown", bs, "sleep", "0.1",
		"mousemove", "--sync", p[2], p[3], "sleep", "0.1", "mouseup", bs)
}

// Window is one line of wmctrl -lpG.
type Window struct {
	ID      string `json:"id"`
	Desktop int    `json:"desktop"`
	PID     int    `json:"pid"`
	X       int    `json:"x"`
	Y       int    `json:"y"`
	W       int    `json:"w"`
	H       int    `json:"h"`
	Title   string `json:"title"`
}

// ParseWindows reads the output of `wmctrl -lpG`: id, desktop, pid, x, y,
// width, height, the host, and the title to the end of the line.
func ParseWindows(out string) []Window {
	list := []Window{}
	for _, line := range strings.Split(out, "\n") {
		rest := strings.TrimSpace(line)
		var f [8]string
		ok := rest != ""
		for i := 0; i < 8 && ok; i++ {
			j := strings.IndexAny(rest, " \t")
			if j < 0 {
				f[i], rest = rest, ""
				ok = i == 7
				continue
			}
			f[i], rest = rest[:j], strings.TrimLeft(rest[j:], " \t")
		}
		if !ok {
			continue
		}
		w := Window{ID: f[0], Title: rest}
		var n [6]int
		bad := false
		for i := range n {
			v, err := strconv.Atoi(f[i+1])
			n[i], bad = v, bad || err != nil
		}
		if bad {
			continue
		}
		w.Desktop, w.PID, w.X, w.Y, w.W, w.H = n[0], n[1], n[2], n[3], n[4], n[5]
		list = append(list, w)
	}
	return list
}

func (d *Desktop) windows(ctx context.Context) (*Result, error) {
	out, err := d.run(ctx, "wmctrl", "-lpG")
	if err != nil {
		return nil, err
	}
	return jsonResult(ParseWindows(string(out)))
}

func jsonResult(v any) (*Result, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return &Result{Text: string(b)}, nil
}

func (d *Desktop) tree(ctx context.Context, args Args) (*Result, error) {
	win, err := args.optional("window", 32)
	if err == nil && win != "" && !windowID.MatchString(win) {
		err = errors.New("window must be a window id such as 0x04000007")
	}
	if err != nil {
		return nil, err
	}
	argv := []string{"python3", HelperPath, "tree"}
	if win != "" {
		argv = append(argv, "--window", win)
	}
	out, err := d.runFor(ctx, time.Minute, argv...)
	if err != nil {
		return nil, err
	}
	if !json.Valid(out) {
		return nil, errors.New("the accessibility helper answered no JSON")
	}
	return &Result{Text: strings.TrimSpace(string(out))}, nil
}

// clickElement runs the element's first action, or clicks the centre of
// its bounds when it has none.
func (d *Desktop) clickElement(ctx context.Context, args Args) (*Result, error) {
	path, err := args.text("path", 256)
	if err != nil || !elemPath.MatchString(path) {
		return nil, errors.New("path must be an element path from tree, such as 0/3/1")
	}
	out, err := d.runFor(ctx, time.Minute, "python3", HelperPath, "act", path)
	if err != nil {
		return nil, err
	}
	var raw struct {
		Done   bool `json:"done"`
		Bounds struct {
			X int64 `json:"x"`
			Y int64 `json:"y"`
			W int64 `json:"w"`
			H int64 `json:"h"`
		} `json:"bounds"`
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, errors.New("the accessibility helper answered no JSON")
	}
	if raw.Done {
		return &Result{Text: "ok"}, nil
	}
	if raw.Bounds.W <= 0 || raw.Bounds.H <= 0 {
		return nil, errors.New("the element has no action and no bounds on the screen")
	}
	return d.pointer(ctx, Args{"x": raw.Bounds.X + raw.Bounds.W/2, "y": raw.Bounds.Y + raw.Bounds.H/2}, "x", "y", 1, "click")
}

// waitChange takes a screenshot every 500 ms until it differs from the
// first, or the timeout passes.
func (d *Desktop) waitChange(ctx context.Context, args Args) (*Result, error) {
	timeout, err := args.integer("timeout_ms", 500, 300000, def(10000))
	if err != nil {
		return nil, err
	}
	var r *rect
	if s, err := args.optional("region", 64); err != nil {
		return nil, err
	} else if s != "" {
		if r, err = parseRegion(s); err != nil {
			return nil, err
		}
	}
	shot := func() ([32]byte, error) {
		_, release, err := d.Lock()
		if err != nil {
			return [32]byte{}, err
		}
		defer release()
		png, err := d.capture(ctx, r)
		return sha256.Sum256(png), err
	}
	first, err := shot()
	if err != nil {
		return nil, err
	}
	start := d.Now()
	for {
		elapsed := d.Now().Sub(start)
		if elapsed >= time.Duration(timeout)*time.Millisecond {
			return jsonResult(map[string]any{"changed": false, "after_ms": elapsed.Milliseconds()})
		}
		d.Sleep(500 * time.Millisecond)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		sum, err := shot()
		if err != nil {
			return nil, err
		}
		if sum != first {
			return jsonResult(map[string]any{"changed": true, "after_ms": d.Now().Sub(start).Milliseconds()})
		}
	}
}

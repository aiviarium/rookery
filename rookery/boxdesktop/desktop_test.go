package boxdesktop

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func pngOf(w, h int, shade uint8) []byte {
	img := image.NewGray(image.Rect(0, 0, w, h))
	img.Pix[0] = shade
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		panic(err)
	}
	return b.Bytes()
}

// fake is a Desktop whose programs are a script: it records each command
// line, and answers the ones the tools read.
type fake struct {
	t     *testing.T
	d     *Desktop
	calls [][]string
	// shades is the screen's content for each scrot call, in order; the
	// last one repeats.
	shades  []uint8
	shots   int
	out     map[string]string
	now     time.Time
	starts  [][]string
	nextPID int
	alive   map[int]bool
	locks   int
}

func newFake(t *testing.T) *fake {
	f := &fake{t: t, out: map[string]string{}, now: time.Unix(1000, 0), alive: map[int]bool{}}
	folder := t.TempDir()
	f.d = &Desktop{
		Run: f.run,
		Lock: func() (string, func(), error) {
			f.locks++
			return folder, func() {}, nil
		},
		Start: f.start,
		Signal: func(pid int) error {
			f.alive[pid] = false
			return nil
		},
		Alive:      func(pid int) bool { return f.alive[pid] },
		Sleep:      func(d time.Duration) { f.now = f.now.Add(d) },
		Now:        func() time.Time { return f.now },
		RuntimeDir: folder,
		OutputDir:  filepath.Join(folder, "box"),
		TempDir:    t.TempDir(),
	}
	return f
}

// start pretends to be a recording: it keeps the pid alive until a signal,
// and writes the file the program would.
func (f *fake) start(_ context.Context, argv []string) (int, error) {
	f.starts = append(f.starts, argv)
	f.nextPID++
	f.alive[f.nextPID] = true
	return f.nextPID, os.WriteFile(argv[len(argv)-1], []byte("recording"), 0o600)
}

func (f *fake) run(_ context.Context, argv []string) ([]byte, error) {
	f.calls = append(f.calls, argv)
	last := argv[len(argv)-1]
	switch argv[0] {
	case "xdotool":
		if argv[1] == "getdisplaygeometry" {
			return []byte("1280 800\n"), nil
		}
		if argv[1] == "getwindowgeometry" {
			return []byte("WINDOW=67108871\nX=100\nY=50\nWIDTH=640\nHEIGHT=480\nSCREEN=0\n"), nil
		}
	case "scrot":
		shade := f.shades[min(f.shots, len(f.shades)-1)]
		f.shots++
		w, h := 1280, 800
		for i, a := range argv {
			if a == "-a" {
				var x, y int
				_, _ = x, y
				parts := strings.Split(argv[i+1], ",")
				w, h = atoi(parts[2]), atoi(parts[3])
			}
		}
		return nil, os.WriteFile(last, pngOf(w, h, shade), 0o600)
	case "convert":
		for i, a := range argv {
			if a == "-resize" {
				// 1280x800 shrunk to the width in argv[i+1] ("640x").
				w := atoi(strings.TrimSuffix(argv[i+1], "x"))
				return nil, os.WriteFile(last, pngOf(w, 800*w/1280, 0), 0o600)
			}
		}
		return nil, os.WriteFile(last, pngOf(1280, 800, 1), 0o600)
	case "ffmpeg":
		// A recording or a frame goes to the file it names last.
		return nil, os.WriteFile(last, []byte("media"), 0o600)
	}
	if out, ok := f.out[argv[0]]; ok {
		return []byte(out), nil
	}
	return nil, nil
}

func atoi(s string) int {
	n := 0
	for _, c := range s {
		n = n*10 + int(c-'0')
	}
	return n
}

func (f *fake) perform(name string, args Args) (*Result, error) {
	return f.d.Perform(context.Background(), name, args)
}

func words(list ...string) []string { return list }

func TestToolArgs(t *testing.T) {
	for _, c := range []struct {
		cmd   string
		words []string
		want  Args
		bad   bool
	}{
		{"screenshot", nil, Args{}, false},
		{"clipboard", nil, Args{}, false},
		{"click", words("10", "20"), Args{"x": int64(10), "y": int64(20)}, false},
		{"click", words("10", "20", "3"), Args{"x": int64(10), "y": int64(20), "button": int64(3)}, false},
		{"click", words("a", "20"), Args{"x": "a", "y": int64(20)}, false},
		{"click", words("1"), nil, true},
		{"type", words("hello"), Args{"text": "hello"}, false},
		{"type", words("hello", "big", "world"), Args{"text": "hello big world"}, false},
		{"type", nil, nil, true},
		{"key", words("ctrl+l"), Args{"key": "ctrl+l"}, false},
		{"key", words("a", "b"), nil, true},
		{"scroll", words("up"), Args{"direction": "up"}, false},
		{"scroll", words("down", "5"), Args{"direction": "down", "steps": int64(5)}, false},
		{"scroll", nil, nil, true},
		{"drag", words("1", "2", "3", "4"), Args{"x1": int64(1), "y1": int64(2), "x2": int64(3), "y2": int64(4)}, false},
		{"mouse_down", nil, Args{}, false},
		{"mouse_up", words("2"), Args{"button": int64(2)}, false},
		{"hold_key", words("shift"), Args{"key": "shift"}, false},
		{"windows", nil, Args{}, false},
		{"focus", words("0x1"), Args{"id": "0x1"}, false},
		{"wait_change", nil, Args{}, false},
		{"wait_change", words("2000"), Args{"timeout_ms": int64(2000)}, false},
		{"wait_change", words("1,2,3,4"), Args{"region": "1,2,3,4"}, false},
		{"wait_change", words("2000", "1,2,3,4"), Args{"timeout_ms": int64(2000), "region": "1,2,3,4"}, false},
		{"tree", words("0x1"), Args{"window": "0x1"}, false},
		{"click_element", words("0/3/1"), Args{"path": "0/3/1"}, false},
		{"screenshot", words("--grid", "100", "--scale", "800", "--region", "1,2,3,4"),
			Args{"grid": int64(100), "scale": int64(800), "region": "1,2,3,4"}, false},
		{"screenshot", words("--bogus", "1"), nil, true},
		{"record_audio", nil, Args{}, false},
		{"record_audio", words("5"), Args{"seconds": int64(5)}, false},
		{"record_audio", words("take.wav"), Args{"out": "take.wav"}, false},
		{"record_audio", words("5", "take.wav"), Args{"seconds": int64(5), "out": "take.wav"}, false},
		{"record_audio", words("start"), Args{"action": "start"}, false},
		{"record_audio", words("stop"), Args{"action": "stop"}, false},
		{"record_screen", words("start"), Args{"action": "start"}, false},
		{"record_screen", words("--seconds", "5", "--fps", "10", "--audio", "--region", "1,2,3,4", "--out", "a.mp4"),
			Args{"seconds": int64(5), "fps": int64(10), "audio": true, "region": "1,2,3,4", "out": "a.mp4"}, false},
		{"record_screen", words("5", "a.mp4"), Args{"seconds": int64(5), "out": "a.mp4"}, false},
		{"record_screen", words("--fps"), nil, true},
		{"video_info", words("a.mp4"), Args{"path": "a.mp4"}, false},
		{"video_info", nil, nil, true},
		{"video_frames", words("a.mp4", "--every", "2", "--at", "1,2", "--max", "3", "--scale", "640"),
			Args{"path": "a.mp4", "every_s": int64(2), "at": "1,2", "max": int64(3), "scale": int64(640)}, false},
		{"video_frames", words("a.mp4", "--bogus"), nil, true},
		{"nothing", nil, nil, true},
	} {
		got, err := ToolArgs(c.cmd, c.words)
		if c.bad != (err != nil) || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s %v: got %v, %v", c.cmd, c.words, got, err)
		}
	}
}

func TestParseWindows(t *testing.T) {
	out := "0x04000007  0 1234   0    0    1600 900  box Desktop\n" +
		"0x05a00003 -1 4321   10   20   800  600  box  Title with  spaces - Chrome\n" +
		"0x05a00004  1 99     1    2    3    4    box\n" +
		"garbage\n\n"
	want := []Window{
		{"0x04000007", 0, 1234, 0, 0, 1600, 900, "Desktop"},
		{"0x05a00003", -1, 4321, 10, 20, 800, 600, "Title with  spaces - Chrome"},
		{"0x05a00004", 1, 99, 1, 2, 3, 4, ""},
	}
	if got := ParseWindows(out); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
	if got := ParseWindows(""); got == nil || len(got) != 0 {
		t.Errorf("empty = %#v", got)
	}
}

func argvOf(f *fake, program string) [][]string {
	var list [][]string
	for _, c := range f.calls {
		if c[0] == program {
			list = append(list, c)
		}
	}
	return list
}

func TestInputToolsBuildCommands(t *testing.T) {
	f := newFake(t)
	for _, c := range []struct {
		name string
		args Args
		want []string
	}{
		{"click", Args{"x": int64(10), "y": int64(20)}, []string{"xdotool", "mousemove", "--sync", "10", "20", "click", "1"}},
		{"click", Args{"x": int64(10), "y": int64(20), "button": int64(3)}, []string{"xdotool", "mousemove", "--sync", "10", "20", "click", "3"}},
		{"double_click", Args{"x": int64(5), "y": int64(6)}, []string{"xdotool", "mousemove", "--sync", "5", "6", "click", "--repeat", "2", "--delay", "80", "1"}},
		{"move", Args{"x": int64(7), "y": int64(8)}, []string{"xdotool", "mousemove", "--sync", "7", "8"}},
		{"drag", Args{"x1": int64(1), "y1": int64(2), "x2": int64(3), "y2": int64(4)},
			[]string{"xdotool", "mousemove", "--sync", "1", "2", "mousedown", "1", "sleep", "0.1", "mousemove", "--sync", "3", "4", "sleep", "0.1", "mouseup", "1"}},
		{"mouse_down", Args{}, []string{"xdotool", "mousedown", "1"}},
		{"mouse_up", Args{"button": int64(2)}, []string{"xdotool", "mouseup", "2"}},
		{"key", Args{"key": "ctrl+shift+t"}, []string{"xdotool", "key", "--clearmodifiers", "ctrl+shift+t"}},
		{"hold_key", Args{"key": "shift"}, []string{"xdotool", "keydown", "shift"}},
		{"release_key", Args{"key": "shift"}, []string{"xdotool", "keyup", "shift"}},
		{"type", Args{"text": "hi there"}, []string{"xdotool", "type", "--clearmodifiers", "--delay", "1", "--", "hi there"}},
		{"scroll", Args{"direction": "down"}, []string{"xdotool", "click", "--repeat", "3", "--delay", "50", "5"}},
		{"focus", Args{"id": "0x04000007"}, []string{"wmctrl", "-ia", "0x04000007"}},
	} {
		f.calls = nil
		res, err := f.perform(c.name, c.args)
		if err != nil || res.Text != "ok" {
			t.Fatalf("%s: %v, %v", c.name, res, err)
		}
		got := f.calls[len(f.calls)-1]
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s ran %q, want %q", c.name, got, c.want)
		}
	}
}

func TestInputValidation(t *testing.T) {
	f := newFake(t)
	for _, c := range []struct {
		name string
		args Args
	}{
		{"click", Args{"x": int64(1280), "y": int64(0)}},
		{"click", Args{"x": int64(0), "y": int64(800)}},
		{"click", Args{"x": "1", "y": int64(0)}},
		{"click", Args{"x": int64(1), "y": int64(1), "button": int64(4)}},
		{"click", Args{"x": int64(1), "y": int64(1), "extra": int64(1)}},
		{"drag", Args{"x1": int64(1), "y1": int64(1), "x2": int64(2000), "y2": int64(1)}},
		{"key", Args{"key": "-x"}},
		{"key", Args{"key": "a b"}},
		{"hold_key", Args{"key": ""}},
		{"scroll", Args{"direction": "left"}},
		{"scroll", Args{"direction": "up", "steps": int64(51)}},
		{"focus", Args{"id": "$(reboot)"}},
		{"click_element", Args{"path": "0/x"}},
		{"nothing", Args{}},
	} {
		if _, err := f.perform(c.name, c.args); err == nil {
			t.Errorf("%s %v was accepted", c.name, c.args)
		}
	}
	// A float that is a whole number, as JSON gives, is an integer.
	if _, err := f.perform("move", Args{"x": float64(3), "y": json.Number("4")}); err != nil {
		t.Error(err)
	}
}

func TestPausedRefusesInputOnly(t *testing.T) {
	f := newFake(t)
	if err := f.d.SetPaused(true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.perform("click", Args{"x": int64(1), "y": int64(1)}); err == nil || !strings.Contains(err.Error(), "paused") {
		t.Errorf("click while paused: %v", err)
	}
	f.shades = []uint8{0}
	if _, err := f.perform("screenshot", Args{}); err != nil {
		t.Errorf("screenshot while paused: %v", err)
	}
	if err := f.d.SetPaused(false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.perform("click", Args{"x": int64(1), "y": int64(1)}); err != nil {
		t.Error(err)
	}
}

func TestWindowsAndClipboard(t *testing.T) {
	f := newFake(t)
	f.out["wmctrl"] = "0x01  0 5 1 2 3 4 box Title\n"
	f.out["xclip"] = "clip text"
	res, err := f.perform("windows", Args{})
	if err != nil || res.Text != `[{"id":"0x01","desktop":0,"pid":5,"x":1,"y":2,"w":3,"h":4,"title":"Title"}]` {
		t.Errorf("windows: %v, %v", res, err)
	}
	if got := argvOf(f, "wmctrl")[0]; !reflect.DeepEqual(got, []string{"wmctrl", "-lpG"}) {
		t.Errorf("ran %q", got)
	}
	if res, err = f.perform("clipboard", Args{}); err != nil || res.Text != "clip text" {
		t.Errorf("clipboard: %v, %v", res, err)
	}
}

func TestScreenshotPlain(t *testing.T) {
	f := newFake(t)
	f.shades = []uint8{0}
	res, err := f.perform("screenshot", Args{})
	if err != nil || res.Width != 1280 || res.Height != 800 || res.Scale != 1 || len(res.Image) == 0 {
		t.Fatalf("%+v, %v", res, err)
	}
	if got := argvOf(f, "scrot"); len(got) != 1 || len(got[0]) != 2 {
		t.Errorf("scrot ran %q", got)
	}
	if len(argvOf(f, "convert")) != 0 {
		t.Error("convert ran for a plain screenshot")
	}
}

func TestScreenshotWindowAndRegion(t *testing.T) {
	f := newFake(t)
	f.shades = []uint8{0}
	res, err := f.perform("screenshot", Args{"window": "0x04000007"})
	if err != nil || res.Width != 640 || res.Height != 480 {
		t.Fatalf("%+v, %v", res, err)
	}
	if got := f.calls[0]; !reflect.DeepEqual(got, []string{"xdotool", "getwindowgeometry", "--shell", "0x04000007"}) {
		t.Errorf("ran %q", got)
	}
	if got := argvOf(f, "scrot")[0]; got[1] != "-a" || got[2] != "100,50,640,480" {
		t.Errorf("scrot ran %q", got)
	}
	f.calls = nil
	if res, err = f.perform("screenshot", Args{"region": "10,20,300,200"}); err != nil || res.Width != 300 {
		t.Fatalf("%+v, %v", res, err)
	}
	if got := argvOf(f, "scrot")[0]; got[1] != "-a" || got[2] != "10,20,300,200" {
		t.Errorf("scrot ran %q", got)
	}
	for _, bad := range []Args{
		{"region": "1,2,3"}, {"region": "1,2,0,5"}, {"region": "-1,2,3,4"}, {"window": "x"},
		{"window": "0x1", "region": "1,2,3,4"}, {"grid": int64(5)}, {"scale": int64(3)},
	} {
		if _, err := f.perform("screenshot", bad); err == nil {
			t.Errorf("%v was accepted", bad)
		}
	}
}

func TestConvertArgsGridAndScale(t *testing.T) {
	// A grid only: lines at the multiples of 400 on a 1280x800 screen, and
	// their labels are the screen coordinates.
	a, factor := convertArgs(1280, 800, [2]int{0, 0}, 400, 0)
	joined := strings.Join(a, " ")
	if factor != 1 {
		t.Errorf("factor %v", factor)
	}
	for _, want := range []string{
		"-draw line 0,0 0,800 line 400,0 400,800 line 800,0 800,800 line 1200,0 1200,800 line 0,0 1280,0 line 0,400 1280,400",
		"-annotate +2+2 0", "-annotate +402+2 400", "-annotate +802+2 800", "-annotate +2+402 400",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in %s", want, joined)
		}
	}
	if strings.Contains(joined, "-resize") {
		t.Error("resized without a scale")
	}

	// Scaled to half the width: the lines move, the labels stay.
	a, factor = convertArgs(1280, 800, [2]int{0, 0}, 400, 640)
	joined = strings.Join(a, " ")
	if factor != 2 || a[0] != "-resize" || a[1] != "640x" {
		t.Errorf("factor %v, args %q", factor, a)
	}
	for _, want := range []string{"line 200,0 200,400", "line 0,200 640,200", "-annotate +202+2 400", "-annotate +2+202 400"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in %s", want, joined)
		}
	}

	// A capture that starts at 100,50 has its lines at the screen's multiples.
	a, _ = convertArgs(300, 200, [2]int{100, 50}, 100, 0)
	joined = strings.Join(a, " ")
	for _, want := range []string{"line 0,0 0,200", "line 100,0 100,200", "line 200,0 200,200", "line 0,50 300,50", "-annotate +2+2 100", "-annotate +202+2 300"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in %s", want, joined)
		}
	}

	// A scale at or above the width leaves the image alone.
	if a, factor = convertArgs(640, 400, [2]int{0, 0}, 0, 1000); len(a) != 0 || factor != 1 {
		t.Errorf("%q %v", a, factor)
	}
}

func TestScreenshotScaleAndGridRunConvert(t *testing.T) {
	f := newFake(t)
	f.shades = []uint8{0}
	res, err := f.perform("screenshot", Args{"scale": int64(640), "grid": int64(100)})
	if err != nil || res.Width != 640 || res.Height != 400 || res.Scale != 2 {
		t.Fatalf("%+v, %v", res, err)
	}
	c := argvOf(f, "convert")
	if len(c) != 1 || c[0][2] != "-resize" || c[0][3] != "640x" || !strings.HasSuffix(c[0][1], "in.png") || !strings.HasSuffix(c[0][len(c[0])-1], "out.png") {
		t.Errorf("convert ran %q", c)
	}
}

func TestWaitChange(t *testing.T) {
	f := newFake(t)
	f.shades = []uint8{1, 1, 1, 2}
	res, err := f.perform("wait_change", Args{"timeout_ms": int64(5000), "region": "0,0,10,10"})
	if err != nil || res.Text != `{"after_ms":1500,"changed":true}` {
		t.Errorf("%v, %v", res, err)
	}
	if got := argvOf(f, "scrot")[0]; got[1] != "-a" || got[2] != "0,0,10,10" {
		t.Errorf("scrot ran %q", got)
	}
	f = newFake(t)
	f.shades = []uint8{1}
	res, err = f.perform("wait_change", Args{"timeout_ms": int64(1000)})
	if err != nil || res.Text != `{"after_ms":1000,"changed":false}` {
		t.Errorf("%v, %v", res, err)
	}
	if _, err = f.perform("wait_change", Args{"timeout_ms": int64(10)}); err == nil {
		t.Error("a 10 ms timeout was accepted")
	}
}

func TestTreeAndClickElement(t *testing.T) {
	f := newFake(t)
	f.out["python3"] = `{"role":"application","children":[]}`
	res, err := f.perform("tree", Args{"window": "0x04000007"})
	if err != nil || res.Text != f.out["python3"] {
		t.Fatalf("%v, %v", res, err)
	}
	want := []string{"python3", HelperPath, "tree", "--window", "0x04000007"}
	if got := argvOf(f, "python3")[0]; !reflect.DeepEqual(got, want) {
		t.Errorf("ran %q", got)
	}
	f.out["python3"] = "not json"
	if _, err = f.perform("tree", Args{}); err == nil {
		t.Error("a helper that answers no JSON was accepted")
	}

	// An element with an action is acted on without a click.
	f = newFake(t)
	f.out["python3"] = `{"done":true}`
	if _, err = f.perform("click_element", Args{"path": "0/3/1"}); err != nil {
		t.Fatal(err)
	}
	if got := f.calls[len(f.calls)-1]; !reflect.DeepEqual(got, []string{"python3", HelperPath, "act", "0/3/1"}) || len(argvOf(f, "xdotool")) != 0 {
		t.Errorf("ran %q", f.calls)
	}
	// One without is clicked at the centre of its bounds.
	f = newFake(t)
	f.out["python3"] = `{"done":false,"bounds":{"x":100,"y":200,"w":50,"h":20}}`
	if _, err = f.perform("click_element", Args{"path": "0/3/1"}); err != nil {
		t.Fatal(err)
	}
	if got := f.calls[len(f.calls)-1]; !reflect.DeepEqual(got, []string{"xdotool", "mousemove", "--sync", "125", "210", "click", "1"}) {
		t.Errorf("ran %q", got)
	}
	f.out["python3"] = `{"done":false,"bounds":{"x":0,"y":0,"w":0,"h":0}}`
	if _, err = f.perform("click_element", Args{"path": "0"}); err == nil {
		t.Error("an element without bounds was clicked")
	}
}

func rpc(t *testing.T, f *fake, lines ...string) []map[string]any {
	t.Helper()
	var out bytes.Buffer
	if err := f.d.ServeMCP(context.Background(), strings.NewReader(strings.Join(lines, "\n")+"\n"), &out); err != nil {
		t.Fatal(err)
	}
	var replies []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if l == "" {
			continue
		}
		var v map[string]any
		if err := json.Unmarshal([]byte(l), &v); err != nil {
			t.Fatalf("%q: %v", l, err)
		}
		replies = append(replies, v)
	}
	return replies
}

func TestMCPRoundTrip(t *testing.T) {
	f := newFake(t)
	f.shades = []uint8{0}
	f.out["xclip"] = "clip text"
	Version = "1.2.3"
	replies := rpc(t, f,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"click","arguments":{"x":10,"y":20}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"screenshot","arguments":{"region":"0,0,32,16"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"clipboard"}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"click","arguments":{"x":5000,"y":1}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"nope"}`,
		`{"jsonrpc":"2.0","id":8,"method":"ping"}`,
		`not json`,
		`[1]`,
	)
	if len(replies) != 10 {
		t.Fatalf("%d replies: %v", len(replies), replies)
	}
	res := func(i int) map[string]any { return replies[i]["result"].(map[string]any) }
	if res(0)["protocolVersion"] != "2025-06-18" || res(0)["serverInfo"].(map[string]any)["version"] != "1.2.3" {
		t.Errorf("initialize: %v", replies[0])
	}
	// The notification has no reply, so the next one is the tool list.
	tools := res(1)["tools"].([]any)
	if len(tools) != len(Tools) {
		t.Fatalf("%d tools", len(tools))
	}
	click := tools[1].(map[string]any)
	schema := click["inputSchema"].(map[string]any)
	if click["name"] != "click" || !reflect.DeepEqual(schema["required"], []any{"x", "y"}) || schema["additionalProperties"] != false {
		t.Errorf("click: %v", click)
	}
	if c := res(2)["content"].([]any)[0].(map[string]any); c["text"] != "ok" || c["type"] != "text" {
		t.Errorf("click call: %v", res(2))
	}
	if got := argvOf(f, "xdotool")[1]; !reflect.DeepEqual(got, []string{"xdotool", "mousemove", "--sync", "10", "20", "click", "1"}) {
		t.Errorf("xdotool ran %q", got)
	}
	shot := res(3)["content"].([]any)
	img := shot[0].(map[string]any)
	data, err := base64.StdEncoding.DecodeString(img["data"].(string))
	if err != nil || img["type"] != "image" || img["mimeType"] != "image/png" {
		t.Fatalf("screenshot: %v", img["type"])
	}
	if cfg, err := png.DecodeConfig(bytes.NewReader(data)); err != nil || cfg.Width != 32 {
		t.Errorf("image: %v, %v", cfg, err)
	}
	if text := shot[1].(map[string]any)["text"]; text != `{"height":16,"scale":1,"width":32}` {
		t.Errorf("meta: %v", text)
	}
	if res(4)["content"].([]any)[0].(map[string]any)["text"] != "clip text" {
		t.Errorf("clipboard: %v", res(4))
	}
	if res(5)["isError"] != true {
		t.Errorf("out of range click: %v", res(5))
	}
	if replies[6]["error"].(map[string]any)["code"] != float64(-32601) {
		t.Errorf("unknown method: %v", replies[6])
	}
	if len(res(7)) != 0 {
		t.Errorf("ping: %v", replies[7])
	}
	if replies[8]["error"].(map[string]any)["code"] != float64(-32700) || replies[9]["error"].(map[string]any)["code"] != float64(-32600) {
		t.Errorf("bad input: %v %v", replies[8], replies[9])
	}
}

func TestMCPUnknownProtocolVersion(t *testing.T) {
	f := newFake(t)
	replies := rpc(t, f, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"1999"}}`)
	if replies[0]["result"].(map[string]any)["protocolVersion"] != "2024-11-05" {
		t.Errorf("%v", replies[0])
	}
}

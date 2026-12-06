package boxdesktop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func displayInfo() string {
	return "name of display:    :1\nversion number:    11.0\nscreen #0:\n  dimensions:    1600x900 pixels (423x238 millimeters)\n"
}

func (f *fake) media(t *testing.T, name string, args Args) (*Result, error) {
	t.Helper()
	return f.perform(name, args)
}

func TestRecordAudioCommand(t *testing.T) {
	f := newFake(t)
	out := filepath.Join(t.TempDir(), "take.wav")
	res, err := f.media(t, "record_audio", Args{"seconds": int64(5), "out": out})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"ffmpeg", "-y", "-f", "pulse", "-i", "rookery.monitor", "-t", "5", out}
	if got := f.calls[len(f.calls)-1]; !reflect.DeepEqual(got, want) {
		t.Errorf("ran %q, want %q", got, want)
	}
	if f.locks != 0 {
		t.Errorf("audio took the desktop lock")
	}
	if res.Text != `{"bytes":5,"path":"`+out+`","seconds":5}` {
		t.Errorf("answer %s", res.Text)
	}

	// The default is 10 seconds, under the output folder, and an out that
	// is relative is answered as an absolute path.
	f = newFake(t)
	res, err = f.media(t, "record_audio", Args{})
	if err != nil {
		t.Fatal(err)
	}
	var answer struct {
		Path    string  `json:"path"`
		Seconds float64 `json:"seconds"`
		Bytes   int64   `json:"bytes"`
	}
	if err := json.Unmarshal([]byte(res.Text), &answer); err != nil {
		t.Fatal(err)
	}
	if answer.Seconds != 10 || answer.Bytes != 5 || filepath.Dir(answer.Path) != f.d.OutputDir ||
		!strings.HasPrefix(filepath.Base(answer.Path), "audio-") || !strings.HasSuffix(answer.Path, ".wav") {
		t.Errorf("default answer %s", res.Text)
	}
}

func TestRecordScreenCommand(t *testing.T) {
	f := newFake(t)
	f.out["xdpyinfo"] = displayInfo()
	t.Setenv("DISPLAY", ":1")
	out := filepath.Join(t.TempDir(), "take.mp4")
	res, err := f.media(t, "record_screen", Args{"seconds": int64(5), "audio": true, "fps": int64(10), "out": out})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"ffmpeg", "-y", "-f", "x11grab", "-framerate", "10", "-video_size", "1600x900",
		"-i", ":1+0,0", "-f", "pulse", "-i", "rookery.monitor", "-t", "5",
		"-c:v", "libx264", "-preset", "veryfast", "-pix_fmt", "yuv420p", "-c:a", "aac", out}
	if got := f.calls[len(f.calls)-1]; !reflect.DeepEqual(got, want) {
		t.Errorf("ran %q, want %q", got, want)
	}
	if f.locks != 0 {
		t.Errorf("screen took the lock %d times", f.locks)
	}
	if res.Text != `{"bytes":5,"height":900,"path":"`+out+`","seconds":5,"width":1600}` {
		t.Errorf("answer %s", res.Text)
	}

	// A region gives the size and the place, and no sound is the default.
	f = newFake(t)
	t.Setenv("DISPLAY", ":3")
	if _, err = f.media(t, "record_screen", Args{"seconds": int64(2), "region": "10,20,300,200"}); err != nil {
		t.Fatal(err)
	}
	got := f.calls[len(f.calls)-1]
	if !reflect.DeepEqual(got[6:10], []string{"-video_size", "300x200", "-i", ":3+10,20"}) {
		t.Errorf("ran %q", got)
	}
	for _, a := range got {
		if a == "-c:a" {
			t.Errorf("sound came without audio: %q", got)
		}
	}
}

func TestRecordBounds(t *testing.T) {
	f := newFake(t)
	f.out["xdpyinfo"] = displayInfo()
	t.Setenv("DISPLAY", ":1")
	for _, c := range []struct {
		name string
		args Args
	}{
		{"record_audio", Args{"seconds": int64(0)}},
		{"record_audio", Args{"seconds": int64(601)}},
		{"record_audio", Args{"seconds": "5"}},
		{"record_audio", Args{"action": "pause"}},
		{"record_screen", Args{"seconds": int64(601)}},
		{"record_screen", Args{"fps": int64(0)}},
		{"record_screen", Args{"fps": int64(61)}},
		{"record_screen", Args{"audio": "yes"}},
		{"record_screen", Args{"region": "1,2"}},
		{"record_screen", Args{"action": "pause"}},
	} {
		if _, err := f.media(t, c.name, c.args); err == nil {
			t.Errorf("%s %v was accepted", c.name, c.args)
		}
	}
	if len(f.calls) != 0 || len(f.starts) != 0 {
		t.Errorf("a refused call ran a program: %q, %q", f.calls, f.starts)
	}
}

func TestRecordingStartStop(t *testing.T) {
	f := newFake(t)
	f.out["xdpyinfo"] = displayInfo()
	t.Setenv("DISPLAY", ":1")
	out := filepath.Join(t.TempDir(), "take.mp4")
	res, err := f.media(t, "record_screen", Args{"action": "start", "out": out})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.starts) != 1 || f.starts[0][len(f.starts[0])-1] != out {
		t.Fatalf("started %q", f.starts)
	}
	for _, a := range f.starts[0] {
		if a == "-t" {
			t.Error("a started recording was given a length")
		}
	}
	if !strings.Contains(res.Text, `"pid":1`) || !strings.Contains(res.Text, `"width":1600`) {
		t.Errorf("start answer %s", res.Text)
	}
	pidFile := filepath.Join(f.d.RuntimeDir, "rookery-recording.pid")
	if _, err := os.Stat(pidFile); err != nil {
		t.Fatal(err)
	}

	// One at a time.
	if _, err := f.media(t, "record_screen", Args{"action": "start", "out": out}); err == nil ||
		!strings.Contains(err.Error(), "already running") {
		t.Errorf("a second start: %v", err)
	}

	f.now = f.now.Add(3 * time.Second)
	res, err = f.media(t, "record_screen", Args{"action": "stop"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != `{"bytes":9,"height":900,"path":"`+out+`","seconds":3,"width":1600}` {
		t.Errorf("stop answer %s", res.Text)
	}
	if _, err := os.Stat(pidFile); !os.IsNotExist(err) {
		t.Errorf("the pid file stayed: %v", err)
	}
	if _, err := f.media(t, "record_screen", Args{"action": "stop"}); err == nil ||
		!strings.Contains(err.Error(), "no screen recording") {
		t.Errorf("a stop without a recording: %v", err)
	}

	// Audio has its own recording and pid file.
	f = newFake(t)
	out = filepath.Join(t.TempDir(), "take.wav")
	if _, err := f.media(t, "record_audio", Args{"action": "start", "out": out}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(f.d.RuntimeDir, "rookery-recording.pid")); !os.IsNotExist(err) {
		t.Errorf("an audio recording wrote the screen's pid file: %v", err)
	}
	f.now = f.now.Add(2 * time.Second)
	res, err = f.media(t, "record_audio", Args{"action": "stop"})
	if err != nil || !strings.Contains(res.Text, `"seconds":2`) {
		t.Errorf("%v, %v", res, err)
	}
}

func TestRecordingStalePIDFile(t *testing.T) {
	f := newFake(t)
	t.Setenv("DISPLAY", ":1")
	f.out["xdpyinfo"] = displayInfo()
	f.alive[41] = false
	pidFile := filepath.Join(f.d.RuntimeDir, "rookery-recording.pid")
	if err := os.WriteFile(pidFile, []byte(`{"pid":41,"path":"/nonexistent.mp4","started":1000}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// A recording that ended is not running, so a start replaces its file.
	if _, err := f.media(t, "record_screen", Args{"action": "start", "out": filepath.Join(t.TempDir(), "new.mp4")}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.media(t, "record_screen", Args{"action": "stop"}); err != nil {
		t.Fatal(err)
	}
}

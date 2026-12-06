package boxdesktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// The sound server's null sink and its monitor. The session's programs play
// into the sink, and a recording reads the monitor.
const (
	sinkName    = "rookery"
	sinkMonitor = sinkName + ".monitor"
)

// recording is what a start writes to its pid file: the program's process,
// its file, when it began, and the size of a screen recording.
type recording struct {
	PID     int    `json:"pid"`
	Path    string `json:"path"`
	Started int64  `json:"started"`
	Width   int    `json:"width,omitempty"`
	Height  int    `json:"height,omitempty"`
}

// pidFile names the one recording of a kind in the runtime directory.
func (d *Desktop) pidFile(kind string) string {
	return filepath.Join(d.RuntimeDir, "rookery-"+kind+".pid")
}

// pending reads the recording a pid file names, and answers nil when there
// is none or its program has ended, removing a stale file.
func (d *Desktop) pending(kind string) (*recording, error) {
	path := d.pidFile(kind)
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r recording
	if json.Unmarshal(b, &r) != nil || r.PID <= 0 || !d.Alive(r.PID) {
		_ = os.Remove(path)
		return nil, nil
	}
	return &r, nil
}

// startRecording starts a recording that runs until stop, and answers its
// file and process.
func (d *Desktop) startRecording(kind, noun string, argv []string, path string, w, h int) (*Result, error) {
	running, err := d.pending(kind)
	if err != nil {
		return nil, err
	}
	if running != nil {
		return nil, fmt.Errorf("a %s recording is already running; stop it first", noun)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	pid, err := d.Start(context.Background(), argv)
	if err != nil {
		return nil, err
	}
	r := recording{PID: pid, Path: path, Started: d.Now().Unix(), Width: w, Height: h}
	b, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(d.pidFile(kind), b, 0o600); err != nil {
		_ = d.Signal(pid)
		return nil, err
	}
	out := map[string]any{"path": path, "pid": pid}
	if w > 0 {
		out["width"], out["height"] = w, h
	}
	return jsonResult(out)
}

// stopRecording ends the recording a kind's pid file names, waits for it to
// write its file, and answers the file, its length and its size.
func (d *Desktop) stopRecording(kind, noun string) (*Result, error) {
	r, err := d.pending(kind)
	if err != nil {
		return nil, err
	}
	if r == nil {
		return nil, fmt.Errorf("no %s recording is running", noun)
	}
	if err := d.Signal(r.PID); err != nil {
		return nil, fmt.Errorf("stop the %s recording: %w", noun, err)
	}
	deadline := d.Now().Add(15 * time.Second)
	for d.Alive(r.PID) {
		if d.Now().After(deadline) {
			return nil, fmt.Errorf("the %s recording did not stop", noun)
		}
		d.Sleep(100 * time.Millisecond)
	}
	_ = os.Remove(d.pidFile(kind))
	fi, err := os.Stat(r.Path)
	if err != nil {
		return nil, fmt.Errorf("the %s recording wrote no file: %w", noun, err)
	}
	seconds := math.Round(d.Now().Sub(time.Unix(r.Started, 0)).Seconds()*10) / 10
	if seconds < 0 {
		seconds = 0
	}
	out := map[string]any{"path": r.Path, "seconds": seconds, "bytes": fi.Size()}
	if r.Width > 0 {
		out["width"], out["height"] = r.Width, r.Height
	}
	return jsonResult(out)
}

// mediaPath is a tool's output file: out when it is given, else a
// timestamped name in the output folder.
func (d *Desktop) mediaPath(args Args, prefix, ext string) (string, error) {
	out, err := args.optional("out", 4096)
	if err != nil {
		return "", err
	}
	if out == "" {
		if err := os.MkdirAll(d.OutputDir, 0o700); err != nil {
			return "", err
		}
		out = filepath.Join(d.OutputDir, prefix+"-"+d.Now().Format("20060102-150405.000")+ext)
	}
	return filepath.Abs(out)
}

// action is a recording tool's start or stop, and empty for a recording
// that runs for its seconds.
func (a Args) action() (string, error) {
	s, err := a.optional("action", 16)
	if err != nil {
		return "", err
	}
	if s != "" && s != "start" && s != "stop" {
		return "", errors.New("action must be start or stop")
	}
	return s, nil
}

// recordAudio records the sound the session plays, through the null sink's
// monitor.
func (d *Desktop) recordAudio(ctx context.Context, args Args) (*Result, error) {
	action, err := args.action()
	if err != nil {
		return nil, err
	}
	if action == "stop" {
		return d.stopRecording("audio", "audio")
	}
	path, err := d.mediaPath(args, "audio", ".wav")
	if err != nil {
		return nil, err
	}
	argv := []string{"ffmpeg", "-y", "-f", "pulse", "-i", sinkMonitor}
	if action == "start" {
		return d.startRecording("audio", "audio", append(argv, path), path, 0, 0)
	}
	seconds, err := args.integer("seconds", 1, 600, def(10))
	if err != nil {
		return nil, err
	}
	argv = append(argv, "-t", strconv.FormatInt(seconds, 10), path)
	limit := time.Duration(seconds)*time.Second + time.Minute
	if _, err := d.runFor(ctx, limit, argv...); err != nil {
		return nil, err
	}
	return mediaResult(path, float64(seconds), 0, 0)
}

// recordScreen records the display, with the session's sound when asked.
func (d *Desktop) recordScreen(ctx context.Context, args Args) (*Result, error) {
	action, err := args.action()
	if err != nil {
		return nil, err
	}
	if action == "stop" {
		return d.stopRecording("recording", "screen")
	}
	fps, err := args.integer("fps", 1, 60, def(15))
	if err != nil {
		return nil, err
	}
	audio, err := args.boolean("audio", false)
	if err != nil {
		return nil, err
	}
	region, err := args.optional("region", 64)
	if err != nil {
		return nil, err
	}
	var r *rect
	if region != "" {
		if r, err = parseRegion(region); err != nil {
			return nil, err
		}
	}
	seconds := int64(0)
	if action == "" {
		if seconds, err = args.integer("seconds", 1, 600, def(10)); err != nil {
			return nil, err
		}
	}
	display := os.Getenv("DISPLAY")
	if display == "" {
		return nil, errors.New("DISPLAY is not set")
	}
	w, h := 0, 0
	x, y := 0, 0
	if r != nil {
		w, h, x, y = r.w, r.h, r.x, r.y
	} else if w, h, err = d.screenSize(ctx); err != nil {
		return nil, err
	}
	path, err := d.mediaPath(args, "screen", ".mp4")
	if err != nil {
		return nil, err
	}
	argv := []string{"ffmpeg", "-y", "-f", "x11grab", "-framerate", strconv.FormatInt(fps, 10),
		"-video_size", fmt.Sprintf("%dx%d", w, h), "-i", fmt.Sprintf("%s+%d,%d", display, x, y)}
	if audio {
		argv = append(argv, "-f", "pulse", "-i", sinkMonitor)
	}
	if action == "" {
		argv = append(argv, "-t", strconv.FormatInt(seconds, 10))
	}
	argv = append(argv, "-c:v", "libx264", "-preset", "veryfast", "-pix_fmt", "yuv420p")
	if audio {
		argv = append(argv, "-c:a", "aac")
	}
	argv = append(argv, path)
	if action == "start" {
		return d.startRecording("recording", "screen", argv, path, w, h)
	}
	limit := time.Duration(seconds)*time.Second + time.Minute
	if _, err := d.runFor(ctx, limit, argv...); err != nil {
		return nil, err
	}
	return mediaResult(path, float64(seconds), w, h)
}

// mediaResult is a recording that ran for its seconds: its file, that
// length, its size and, for a screen recording, its size on the screen.
func mediaResult(path string, seconds float64, w, h int) (*Result, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("the recording wrote no file: %w", err)
	}
	out := map[string]any{"path": path, "seconds": seconds, "bytes": fi.Size()}
	if w > 0 {
		out["width"], out["height"] = w, h
	}
	return jsonResult(out)
}

// screenSize is the display's size, from xdpyinfo.
func (d *Desktop) screenSize(ctx context.Context) (int, int, error) {
	out, err := d.run(ctx, "xdpyinfo")
	if err != nil {
		return 0, 0, err
	}
	m := displayDimensions.FindStringSubmatch(string(out))
	if m == nil {
		return 0, 0, errors.New("xdpyinfo answered no display size")
	}
	w, e1 := strconv.Atoi(m[1])
	h, e2 := strconv.Atoi(m[2])
	if e1 != nil || e2 != nil || w < 1 || h < 1 {
		return 0, 0, errors.New("xdpyinfo answered no display size")
	}
	return w, h, nil
}

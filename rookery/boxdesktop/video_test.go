package boxdesktop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestParseProbe(t *testing.T) {
	info, err := parseProbe([]byte(fixture(t, "ffprobe.json")))
	if err != nil {
		t.Fatal(err)
	}
	want := &VideoInfo{DurationS: 12.345, Width: 1600, Height: 900, FPS: 30,
		VideoCodec: "h264", AudioCodec: "aac", Bytes: 1234567}
	if !reflect.DeepEqual(info, want) {
		t.Errorf("got %+v", info)
	}

	// An audio file has no video stream, and its codec is still named.
	audio, err := parseProbe([]byte(`{"streams":[{"codec_type":"audio","codec_name":"pcm_s16le"}],"format":{"duration":"3.5","size":"100"}}`))
	if err != nil || audio.AudioCodec != "pcm_s16le" || audio.DurationS != 3.5 || audio.Width != 0 || audio.Bytes != 100 {
		t.Errorf("%+v, %v", audio, err)
	}
	if _, err := parseProbe([]byte("not json")); err == nil {
		t.Error("no JSON was accepted")
	}
	if _, err := parseProbe([]byte(`{"streams":[]}`)); err == nil {
		t.Error("a file without streams was accepted")
	}
}

func TestVideoInfo(t *testing.T) {
	f := newFake(t)
	path := filepath.Join(t.TempDir(), "clip.mp4")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.out["ffprobe"] = fixture(t, "ffprobe.json")
	res, err := f.perform("video_info", Args{"path": path})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"ffprobe", "-v", "error", "-print_format", "json", "-show_format", "-show_streams", path}
	if got := f.calls[len(f.calls)-1]; !reflect.DeepEqual(got, want) {
		t.Errorf("ran %q", got)
	}
	if f.locks != 0 {
		t.Errorf("video_info took the desktop lock")
	}
	var info VideoInfo
	if err := json.Unmarshal([]byte(res.Text), &info); err != nil {
		t.Fatal(err)
	}
	if info.DurationS != 12.345 || info.Width != 1600 || info.Height != 900 || info.FPS != 30 ||
		info.VideoCodec != "h264" || info.AudioCodec != "aac" || info.Bytes != 1 {
		t.Errorf("answer %s", res.Text)
	}
	if _, err := f.perform("video_info", Args{"path": ""}); err == nil {
		t.Error("an empty path was accepted")
	}
}

func TestVideoFramesAt(t *testing.T) {
	f := newFake(t)
	path := filepath.Join(t.TempDir(), "clip.mp4")
	f.out["ffprobe"] = fixture(t, "ffprobe.json")
	res, err := f.perform("video_frames", Args{"path": path, "at": []any{0.0, 2.5}, "scale": int64(640)})
	if err != nil {
		t.Fatal(err)
	}
	stamp := f.now.Format("20060102-150405.000")
	want := []string{"ffmpeg", "-y", "-ss", "2.5", "-i", path, "-frames:v", "1", "-vf", "scale=640:-2",
		filepath.Join(f.d.OutputDir, "frame-"+stamp+"-1.png")}
	if got := f.calls[len(f.calls)-1]; !reflect.DeepEqual(got, want) {
		t.Errorf("ran %q, want %q", got, want)
	}
	if len(f.calls) != 2 {
		t.Errorf("%d programs ran", len(f.calls))
	}
	if len(res.Images) != 2 || !strings.Contains(res.Text, `"count":2`) {
		t.Errorf("answer %s, %d images", res.Text, len(res.Images))
	}
	for _, p := range []string{"frame-" + stamp + "-0.png", "frame-" + stamp + "-1.png"} {
		if _, err := os.Stat(filepath.Join(f.d.OutputDir, p)); err != nil {
			t.Error(err)
		}
	}

	// A list longer than max is cut to max.
	res, err = f.perform("video_frames", Args{"path": path, "at": []any{0, 1, 2, 3, 4}, "max": int64(3)})
	if err != nil || len(res.Images) != 3 || !strings.Contains(res.Text, `"count":3`) {
		t.Errorf("%v, %v", res, err)
	}
}

func TestVideoFramesEvery(t *testing.T) {
	f := newFake(t)
	path := filepath.Join(t.TempDir(), "clip.mp4")
	f.out["ffprobe"] = fixture(t, "ffprobe.json")
	res, err := f.perform("video_frames", Args{"path": path, "every_s": 5.0})
	if err != nil {
		t.Fatal(err)
	}
	// 12.345 s every 5 s is 0, 5 and 10.
	if len(res.Images) != 3 || !strings.Contains(res.Text, `"count":3`) {
		t.Errorf("%s, %d images", res.Text, len(res.Images))
	}
	if got := f.calls[1]; got[3] != "0" || f.calls[2][3] != "5" || f.calls[3][3] != "10" {
		t.Errorf("seeked %q, %q, %q", f.calls[1][3], f.calls[2][3], f.calls[3][3])
	}
	if f.locks != 0 {
		t.Errorf("video_frames took the desktop lock")
	}
}

func TestVideoFramesBounds(t *testing.T) {
	f := newFake(t)
	path := "clip.mp4"
	for _, args := range []Args{
		{"path": path, "every_s": 0.0},
		{"path": path, "every_s": 3601.0},
		{"path": path, "max": int64(0)},
		{"path": path, "max": int64(21)},
		{"path": path, "scale": int64(8)},
		{"path": path, "scale": int64(3841)},
		{"path": path, "at": "x"},
		{"path": path, "at": []any{-1}},
	} {
		if _, err := f.perform("video_frames", args); err == nil {
			t.Errorf("%v was accepted", args)
		}
	}
}

func TestMCPMediaContent(t *testing.T) {
	f := newFake(t)
	f.out["xdpyinfo"] = displayInfo()
	t.Setenv("DISPLAY", ":1")
	replies := rpc(t, f,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"record_audio","arguments":{"seconds":1}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"video_frames","arguments":{"path":"clip.mp4","at":[0,1]}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"record_screen","arguments":{"seconds":1}}}`,
	)
	audio := replies[0]["result"].(map[string]any)["content"].([]any)
	if len(audio) != 1 || audio[0].(map[string]any)["type"] != "text" {
		t.Errorf("audio content %v", audio)
	}
	frames := replies[1]["result"].(map[string]any)["content"].([]any)
	if len(frames) != 3 || frames[1].(map[string]any)["type"] != "image" || frames[2].(map[string]any)["mimeType"] != "image/png" {
		t.Errorf("frames content %v", frames)
	}
	screen := replies[2]["result"].(map[string]any)["content"].([]any)
	if len(screen) != 1 || screen[0].(map[string]any)["type"] != "text" {
		t.Errorf("screen content %v", screen)
	}
}

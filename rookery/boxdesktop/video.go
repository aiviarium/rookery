package boxdesktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"
)

// VideoInfo is what video_info answers about a file.
type VideoInfo struct {
	DurationS  float64 `json:"duration_s"`
	Width      int     `json:"width,omitempty"`
	Height     int     `json:"height,omitempty"`
	FPS        float64 `json:"fps,omitempty"`
	VideoCodec string  `json:"video_codec,omitempty"`
	AudioCodec string  `json:"audio_codec,omitempty"`
	Bytes      int64   `json:"bytes"`
}

type probeFile struct {
	Format struct {
		Duration string `json:"duration"`
		Size     string `json:"size"`
	} `json:"format"`
	Streams []struct {
		CodecType    string `json:"codec_type"`
		CodecName    string `json:"codec_name"`
		Width        int    `json:"width"`
		Height       int    `json:"height"`
		AvgFrameRate string `json:"avg_frame_rate"`
		RFrameRate   string `json:"r_frame_rate"`
		Duration     string `json:"duration"`
	} `json:"streams"`
}

var (
	displayDimensions = regexp.MustCompile(`(?m)^\s*dimensions:\s+([0-9]+)x([0-9]+) pixels`)
	rate              = regexp.MustCompile(`^([0-9]+)/([0-9]+)$`)
)

// videoInfo answers a file's stream and format details, reduced to what an
// agent reads.
func (d *Desktop) videoInfo(ctx context.Context, args Args) (*Result, error) {
	path, err := args.text("path", 4096)
	if err != nil {
		return nil, err
	}
	info, err := d.probe(ctx, path)
	if err != nil {
		return nil, err
	}
	return jsonResult(info)
}

// probe runs ffprobe on a file and reduces its answer.
func (d *Desktop) probe(ctx context.Context, path string) (*VideoInfo, error) {
	out, err := d.runFor(ctx, time.Minute, "ffprobe", "-v", "error", "-print_format", "json", "-show_format", "-show_streams", path)
	if err != nil {
		return nil, err
	}
	info, err := parseProbe(out)
	if err != nil {
		return nil, err
	}
	if fi, err := os.Stat(path); err == nil {
		info.Bytes = fi.Size()
	}
	return info, nil
}

// parseProbe reduces ffprobe's JSON to a VideoInfo.
func parseProbe(raw []byte) (*VideoInfo, error) {
	var p probeFile
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, errors.New("ffprobe answered no JSON")
	}
	info := &VideoInfo{}
	if v, err := strconv.ParseFloat(p.Format.Duration, 64); err == nil && v >= 0 {
		info.DurationS = round(v, 3)
	}
	if v, err := strconv.ParseInt(p.Format.Size, 10, 64); err == nil && v >= 0 {
		info.Bytes = v
	}
	sawVideo := false
	for _, s := range p.Streams {
		switch s.CodecType {
		case "video":
			if sawVideo {
				continue
			}
			sawVideo = true
			info.Width, info.Height = s.Width, s.Height
			info.VideoCodec = s.CodecName
			info.FPS = frameRate(s.AvgFrameRate)
			if info.FPS == 0 {
				info.FPS = frameRate(s.RFrameRate)
			}
			if info.DurationS == 0 {
				if v, err := strconv.ParseFloat(s.Duration, 64); err == nil && v >= 0 {
					info.DurationS = round(v, 3)
				}
			}
		case "audio":
			if info.AudioCodec == "" {
				info.AudioCodec = s.CodecName
			}
		}
	}
	if !sawVideo && info.AudioCodec == "" {
		return nil, errors.New("ffprobe found no audio or video stream")
	}
	return info, nil
}

// frameRate reads ffprobe's "30000/1001" as 29.97.
func frameRate(s string) float64 {
	m := rate.FindStringSubmatch(s)
	if m == nil {
		return 0
	}
	num, e1 := strconv.ParseFloat(m[1], 64)
	den, e2 := strconv.ParseFloat(m[2], 64)
	if e1 != nil || e2 != nil || den == 0 {
		return 0
	}
	return round(num/den, 3)
}

// videoFrames writes one PNG per second of the video: at the seconds it
// names, or every every_s from the start, at most max.
func (d *Desktop) videoFrames(ctx context.Context, args Args) (*Result, error) {
	path, err := args.text("path", 4096)
	if err != nil {
		return nil, err
	}
	every, err := args.number("every_s", 0.05, 3600, defFloat(1))
	if err != nil {
		return nil, err
	}
	max, err := args.integer("max", 1, 20, def(20))
	if err != nil {
		return nil, err
	}
	scale, err := args.integer("scale", 16, 3840, def(1280))
	if err != nil {
		return nil, err
	}
	at, err := args.floats("at", 0, 86400, 600)
	if err != nil {
		return nil, err
	}
	times := at
	if len(times) == 0 {
		info, err := d.probe(ctx, path)
		if err != nil {
			return nil, err
		}
		if info.DurationS <= 0 {
			return nil, errors.New("the video has no duration to read")
		}
		for t := 0.0; t < info.DurationS && len(times) < int(max); t += every {
			times = append(times, round(t, 3))
		}
	}
	if len(times) > int(max) {
		times = times[:max]
	}
	if len(times) == 0 {
		return nil, errors.New("the video has no frames to read")
	}
	if err := os.MkdirAll(d.OutputDir, 0o700); err != nil {
		return nil, err
	}
	stamp := d.Now().Format("20060102-150405.000")
	paths := make([]string, 0, len(times))
	images := make([][]byte, 0, len(times))
	for i, t := range times {
		out := filepath.Join(d.OutputDir, fmt.Sprintf("frame-%s-%d.png", stamp, i))
		argv := []string{"ffmpeg", "-y", "-ss", secondsText(t), "-i", path, "-frames:v", "1",
			"-vf", fmt.Sprintf("scale=%d:-2", scale), out}
		if _, err := d.runFor(ctx, time.Minute, argv...); err != nil {
			return nil, fmt.Errorf("read the frame at %gs: %w", t, err)
		}
		b, err := os.ReadFile(out)
		if err != nil {
			return nil, fmt.Errorf("read the frame at %gs: %w", t, err)
		}
		paths = append(paths, out)
		images = append(images, b)
	}
	res, err := jsonResult(map[string]any{"paths": paths, "count": len(paths)})
	if err != nil {
		return nil, err
	}
	res.Images = images
	return res, nil
}

func secondsText(t float64) string { return strconv.FormatFloat(t, 'f', -1, 64) }

func round(v float64, places int) float64 {
	p := math.Pow(10, float64(places))
	return math.Round(v*p) / p
}

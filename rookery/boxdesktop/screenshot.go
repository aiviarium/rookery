package boxdesktop

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// rect is a part of the screen, in screen pixels.
type rect struct{ x, y, w, h int }

func (r rect) String() string { return fmt.Sprintf("%d,%d,%d,%d", r.x, r.y, r.w, r.h) }

// parseRegion reads "x,y,w,h".
func parseRegion(s string) (*rect, error) {
	f := strings.Split(s, ",")
	var n [4]int
	ok := len(f) == 4
	for i := 0; ok && i < 4; i++ {
		v, err := strconv.Atoi(strings.TrimSpace(f[i]))
		n[i], ok = v, err == nil
	}
	if !ok || n[0] < 0 || n[1] < 0 || n[2] < 1 || n[3] < 1 {
		return nil, errors.New("region must be x,y,w,h in pixels, with a size of at least 1")
	}
	return &rect{n[0], n[1], n[2], n[3]}, nil
}

// capture is a PNG of the screen, or of a part of it.
func (d *Desktop) capture(ctx context.Context, r *rect) ([]byte, error) {
	dir, err := os.MkdirTemp(d.TempDir, "rookery-shot-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "screen.png")
	argv := []string{"scrot"}
	if r != nil {
		argv = append(argv, "-a", r.String())
	}
	if _, err := d.run(ctx, append(argv, path)...); err != nil {
		return nil, err
	}
	return os.ReadFile(path)
}

// windowRect is a window's place, from xdotool getwindowgeometry --shell.
func (d *Desktop) windowRect(ctx context.Context, id string) (*rect, error) {
	out, err := d.run(ctx, "xdotool", "getwindowgeometry", "--shell", id)
	if err != nil {
		return nil, err
	}
	v := map[string]int{}
	for _, line := range strings.Split(string(out), "\n") {
		if k, val, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			if n, err := strconv.Atoi(val); err == nil {
				v[k] = n
			}
		}
	}
	r := &rect{v["X"], v["Y"], v["WIDTH"], v["HEIGHT"]}
	if r.w < 1 || r.h < 1 {
		return nil, fmt.Errorf("window %s has no size on the screen", id)
	}
	// A window may stick out of the screen; scrot cannot capture there.
	if r.x < 0 {
		r.w, r.x = r.w+r.x, 0
	}
	if r.y < 0 {
		r.h, r.y = r.h+r.y, 0
	}
	if r.w < 1 || r.h < 1 {
		return nil, fmt.Errorf("window %s is off the screen", id)
	}
	return r, nil
}

func (d *Desktop) screenshot(ctx context.Context, args Args) (*Result, error) {
	window, err := args.optional("window", 32)
	if err != nil {
		return nil, err
	}
	region, err := args.optional("region", 64)
	if err != nil {
		return nil, err
	}
	var grid, scale int64
	if _, ok := args["grid"]; ok {
		if grid, err = args.integer("grid", 10, 2000, nil); err != nil {
			return nil, err
		}
	}
	if _, ok := args["scale"]; ok {
		if scale, err = args.integer("scale", 16, 16384, nil); err != nil {
			return nil, err
		}
	}
	var r *rect
	switch {
	case window != "" && region != "":
		return nil, errors.New("give a window or a region, not both")
	case window != "":
		if !windowID.MatchString(window) {
			return nil, errors.New("window must be a window id such as 0x04000007")
		}
		if r, err = d.windowRect(ctx, window); err != nil {
			return nil, err
		}
	case region != "":
		if r, err = parseRegion(region); err != nil {
			return nil, err
		}
	}
	data, err := d.capture(ctx, r)
	if err != nil {
		return nil, err
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("the screenshot is no PNG: %w", err)
	}
	res := &Result{Image: data, Width: cfg.Width, Height: cfg.Height, Scale: 1}
	if grid == 0 && scale == 0 {
		return res, nil
	}
	origin := [2]int{}
	if r != nil {
		origin = [2]int{r.x, r.y}
	}
	args2, factor := convertArgs(cfg.Width, cfg.Height, origin, int(grid), int(scale))
	dir, err := os.MkdirTemp(d.TempDir, "rookery-shot-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	in, out := filepath.Join(dir, "in.png"), filepath.Join(dir, "out.png")
	if err := os.WriteFile(in, data, 0o600); err != nil {
		return nil, err
	}
	argv := append(append([]string{"convert", in}, args2...), out)
	if _, err := d.runFor(ctx, time.Minute, argv...); err != nil {
		return nil, err
	}
	if res.Image, err = os.ReadFile(out); err != nil {
		return nil, err
	}
	cfg, err = png.DecodeConfig(bytes.NewReader(res.Image))
	if err != nil {
		return nil, fmt.Errorf("convert wrote no PNG: %w", err)
	}
	res.Width, res.Height, res.Scale = cfg.Width, cfg.Height, factor
	return res, nil
}

// convertArgs is the ImageMagick operations between the input and output
// files for a scale (the target width, 0 for none) and a grid (the
// spacing in screen pixels, 0 for none), and the screen pixels per image
// pixel. The grid is drawn after the resize, so its labels keep their
// size; its lines are the multiples of the spacing in screen coordinates,
// and each label is the screen coordinate of its line, so a point on the
// grid needs no scale. origin is where the capture starts on the screen.
func convertArgs(w, h int, origin [2]int, grid, scale int) ([]string, float64) {
	factor := 1.0
	var a []string
	if scale > 0 && scale < w {
		factor = float64(w) / float64(scale)
		a = append(a, "-resize", fmt.Sprintf("%dx", scale))
		h = int(math.Max(1, math.Round(float64(h)/factor)))
		w = scale
	}
	if grid > 0 {
		var lines []string
		var labels []string
		pos := func(screen, o int) int { return int(math.Round(float64(screen-o) / factor)) }
		first := func(o int) int { return (o + grid - 1) / grid * grid }
		for s := first(origin[0]); pos(s, origin[0]) < w; s += grid {
			x := pos(s, origin[0])
			lines = append(lines, fmt.Sprintf("line %d,0 %d,%d", x, x, h))
			labels = append(labels, "-annotate", fmt.Sprintf("+%d+2", x+2), strconv.Itoa(s))
		}
		for s := first(origin[1]); pos(s, origin[1]) < h; s += grid {
			y := pos(s, origin[1])
			lines = append(lines, fmt.Sprintf("line 0,%d %d,%d", y, w, y))
			labels = append(labels, "-annotate", fmt.Sprintf("+2+%d", y+2), strconv.Itoa(s))
		}
		if len(lines) > 0 {
			a = append(a, "-fill", "none", "-stroke", "rgba(255,0,0,0.5)", "-strokewidth", "1", "-draw", strings.Join(lines, " "),
				"-stroke", "none", "-fill", "black", "-undercolor", "rgba(255,255,255,0.75)", "-gravity", "NorthWest", "-pointsize", "11")
			a = append(a, labels...)
		}
	}
	return a, factor
}

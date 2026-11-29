package media

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strings"
)

// DiskPolicy chooses the one disk the installer erases. Whatever the mode,
// a removable disk, a USB disk (the stick the installer booted from among
// them), a read-only disk and a disk with anything mounted are never
// chosen, and the installer stops unless exactly one disk is left.
type DiskPolicy struct {
	// Mode is auto (the only eligible disk), largest, smallest, serial
	// (Serial exactly, as udevadm's ID_SERIAL), model (Model, a glob) or
	// path (Path, a /dev/ path or glob).
	Mode   string `json:"mode"`
	Serial string `json:"serial,omitempty"`
	Model  string `json:"model,omitempty"`
	Path   string `json:"path,omitempty"`
	// Kind narrows the disks to ssd or hdd; "" or any takes both.
	Kind string `json:"kind,omitempty"`
}

// ParseDisk reads --disk: auto, largest, smallest, serial:ID, model:GLOB
// or path:/dev/X.
func ParseDisk(s string) (DiskPolicy, error) {
	mode, arg, _ := strings.Cut(s, ":")
	p := DiskPolicy{Mode: mode}
	switch mode {
	case "", "auto":
		p.Mode = "auto"
	case "largest", "smallest":
	case "serial":
		p.Serial = arg
	case "model":
		p.Model = arg
	case "path":
		p.Path = arg
	default:
		return p, fmt.Errorf("--disk %q: use auto, largest, smallest, serial:ID, model:GLOB or path:/dev/X", s)
	}
	return p, p.Check()
}

// Check refuses a policy that names nothing.
func (p *DiskPolicy) Check() error {
	if p.Mode == "" {
		p.Mode = "auto"
	}
	switch p.Kind {
	case "", "any", "ssd", "hdd":
	default:
		return fmt.Errorf("the disk kind %q: use ssd, hdd or any", p.Kind)
	}
	switch p.Mode {
	case "auto", "largest", "smallest":
	case "serial":
		if p.Serial == "" || strings.ContainsAny(p.Serial, "*?[ /") {
			return errors.New("serial: needs a disk's exact ID_SERIAL (udevadm info --query=property /dev/X), not a pattern")
		}
	case "model":
		if strings.TrimSpace(p.Model) == "" {
			return errors.New("model: needs a model, or a glob such as 'Samsung*'")
		}
		if _, err := path.Match(p.Model, ""); err != nil {
			return fmt.Errorf("model: %v", err)
		}
	case "path":
		if !strings.HasPrefix(p.Path, "/dev/") {
			return errors.New("path: needs a /dev/ path or glob, such as /dev/nvme0n1")
		}
		if _, err := path.Match(p.Path, ""); err != nil {
			return fmt.Errorf("path: %v", err)
		}
	default:
		return fmt.Errorf("unknown disk mode %q", p.Mode)
	}
	return nil
}

func (p DiskPolicy) String() string {
	s := p.Mode
	switch p.Mode {
	case "serial":
		s += ":" + p.Serial
	case "model":
		s += ":" + p.Model
	case "path":
		s += ":" + p.Path
	}
	if p.Kind != "" && p.Kind != "any" {
		s += " (" + p.Kind + " only)"
	}
	return s
}

// Disk is a disk as the installer sees it.
type Disk struct {
	Path       string `json:"path"`
	Type       string `json:"type"`
	Removable  bool   `json:"rm"`
	ReadOnly   bool   `json:"ro"`
	Transport  string `json:"tran"`
	Size       int64  `json:"size"`
	Rotational bool   `json:"rota"`
	Model      string `json:"model"`
	Serial     string `json:"serial"`
	Mounted    bool   `json:"mounted"`
	// Real is the path with links resolved, for path globs.
	Real string `json:"-"`
}

// why says why a disk is never chosen, or "".
func (d Disk) why() string {
	switch {
	case d.Type != "disk":
		return "not a disk"
	case d.Removable:
		return "removable"
	case d.Transport == "usb":
		return "on USB"
	case d.ReadOnly:
		return "read-only"
	case d.Mounted:
		return "in use (mounted)"
	case d.Size <= 0:
		return "no medium"
	}
	return ""
}

// Choose picks the disk p allows among disks, or says why there is not
// exactly one.
func (p DiskPolicy) Choose(disks []Disk) (Disk, error) {
	var cand []Disk
	var skipped []string
	for _, d := range disks {
		if w := d.why(); w != "" {
			if d.Type == "disk" {
				skipped = append(skipped, d.Path+" "+w)
			}
			continue
		}
		ok := true
		switch p.Mode {
		case "serial":
			ok = d.Serial == p.Serial
		case "model":
			ok, _ = path.Match(p.Model, d.Model)
		case "path":
			ok, _ = path.Match(p.Path, d.Path)
			if !ok && d.Real != "" {
				pat := p.Path
				if !strings.ContainsAny(pat, "*?[") {
					if r, err := filepath.EvalSymlinks(pat); err == nil {
						pat = r
					}
				}
				ok, _ = path.Match(pat, d.Real)
			}
		}
		switch p.Kind {
		case "ssd":
			ok = ok && !d.Rotational
		case "hdd":
			ok = ok && d.Rotational
		}
		if ok {
			cand = append(cand, d)
		}
	}
	if (p.Mode == "largest" || p.Mode == "smallest") && len(cand) > 1 {
		best := cand[0].Size
		for _, d := range cand {
			if (p.Mode == "largest" && d.Size > best) || (p.Mode == "smallest" && d.Size < best) {
				best = d.Size
			}
		}
		var same []Disk
		for _, d := range cand {
			if d.Size == best {
				same = append(same, d)
			}
		}
		cand = same
	}
	if len(cand) == 1 {
		return cand[0], nil
	}
	var names []string
	for _, d := range cand {
		names = append(names, fmt.Sprintf("%s (%s, %s, serial %s)", d.Path, d.Model, size(d.Size), d.Serial))
	}
	msg := fmt.Sprintf("the disk policy %s matches %d disks, and the installer erases only when it matches exactly one", p, len(cand))
	if len(names) > 0 {
		msg += ": " + strings.Join(names, "; ")
	}
	if len(skipped) > 0 {
		msg += "; never chosen: " + strings.Join(skipped, "; ")
	}
	return Disk{}, errors.New(msg + ". Nothing was erased. Build the media again with --disk serial:ID or --disk model:GLOB")
}

// lsblk is `lsblk --json --bytes --paths -o NAME,PATH,TYPE,RM,RO,TRAN,SIZE,ROTA,MODEL,SERIAL,MOUNTPOINTS`.
type lsblk struct {
	Devices []lsblkDev `json:"blockdevices"`
}

type lsblkDev struct {
	Path        string     `json:"path"`
	Type        string     `json:"type"`
	RM          flexBool   `json:"rm"`
	RO          flexBool   `json:"ro"`
	Tran        *string    `json:"tran"`
	Size        flexInt    `json:"size"`
	Rota        flexBool   `json:"rota"`
	Model       *string    `json:"model"`
	Serial      *string    `json:"serial"`
	Mountpoints []*string  `json:"mountpoints"`
	Mountpoint  *string    `json:"mountpoint"`
	Children    []lsblkDev `json:"children"`
}

// LsblkArgs are the arguments ParseLsblk reads the output of.
var LsblkArgs = []string{"--json", "--bytes", "--paths", "-o", "PATH,TYPE,RM,RO,TRAN,SIZE,ROTA,MODEL,SERIAL,MOUNTPOINTS"}

func (d lsblkDev) mounted() bool {
	if d.Mountpoint != nil && *d.Mountpoint != "" {
		return true
	}
	for _, m := range d.Mountpoints {
		if m != nil && *m != "" {
			return true
		}
	}
	for _, c := range d.Children {
		if c.mounted() {
			return true
		}
	}
	return false
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
}

// ParseLsblk reads lsblk's JSON. serials, if set, gives a disk's ID_SERIAL
// by path, which wins over lsblk's SERIAL.
func ParseLsblk(b []byte, serials map[string]string) ([]Disk, error) {
	var l lsblk
	if err := json.Unmarshal(b, &l); err != nil {
		return nil, fmt.Errorf("lsblk's output: %w", err)
	}
	var out []Disk
	for _, d := range l.Devices {
		disk := Disk{Path: d.Path, Type: d.Type, Removable: bool(d.RM), ReadOnly: bool(d.RO), Transport: str(d.Tran),
			Size: int64(d.Size), Rotational: bool(d.Rota), Model: str(d.Model), Serial: str(d.Serial), Mounted: d.mounted()}
		if s, ok := serials[d.Path]; ok && s != "" {
			disk.Serial = s
		}
		out = append(out, disk)
	}
	return out, nil
}

// flexBool reads lsblk's booleans, which older versions print as "0"/"1".
type flexBool bool

func (f *flexBool) UnmarshalJSON(b []byte) error {
	switch strings.Trim(string(b), `"`) {
	case "true", "1":
		*f = true
	case "false", "0", "null", "":
		*f = false
	default:
		return fmt.Errorf("not a boolean: %s", b)
	}
	return nil
}

// flexInt reads lsblk's sizes, a number or a string of one.
type flexInt int64

func (f *flexInt) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "null" || s == "" {
		return nil
	}
	var n int64
	if _, err := fmt.Sscan(s, &n); err != nil {
		return fmt.Errorf("not a size: %s", b)
	}
	*f = flexInt(n)
	return nil
}

func size(b int64) string {
	const g = 1 << 30
	if b >= g {
		return fmt.Sprintf("%.0f GiB", float64(b)/g)
	}
	return fmt.Sprintf("%d MiB", b>>20)
}

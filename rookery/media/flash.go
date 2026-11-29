package media

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// FlashOptions configure Flash.
type FlashOptions struct {
	// Image is the image Build wrote.
	Image string
	// Device is what to write it to: a whole USB or removable disk such as
	// /dev/sdb, a loop device, or a regular file. Nothing else is
	// accepted; an internal disk never is.
	Device string
	// Yes skips the confirmation (tests and scripts).
	Yes bool
	// In and Out are where the confirmation is asked.
	In  io.Reader
	Out io.Writer
	// Sys and Proc are /sys and /proc (tests use fakes).
	Sys, Proc string
}

// Target is a checked device.
type Target struct {
	Path string
	// Kind is file, loop, usb or removable.
	Kind  string
	Size  int64
	Model string
}

// CheckTarget says whether Flash may write to dev, and what it is.
func CheckTarget(dev, sys, proc string) (*Target, error) {
	if sys == "" {
		sys = "/sys"
	}
	if proc == "" {
		proc = "/proc"
	}
	if dev == "" {
		return nil, errors.New("name the device to write with --device, such as /dev/sdb (lsblk -d -o NAME,TRAN,RM,SIZE,MODEL lists them)")
	}
	st, err := os.Stat(dev)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%s does not exist", dev)
	}
	if err != nil {
		return nil, err
	}
	if st.Mode().IsRegular() {
		return &Target{Path: dev, Kind: "file", Size: st.Size()}, nil
	}
	if st.Mode()&os.ModeDevice == 0 || st.Mode()&os.ModeCharDevice != 0 {
		return nil, fmt.Errorf("%s is neither a block device nor a file", dev)
	}
	rdev := st.Sys().(*syscall.Stat_t).Rdev
	major, minor := unix.Major(uint64(rdev)), unix.Minor(uint64(rdev))
	link, err := filepath.EvalSymlinks(filepath.Join(sys, "dev/block", fmt.Sprintf("%d:%d", major, minor)))
	if err != nil {
		return nil, fmt.Errorf("%s is not in %s/dev/block: %w", dev, sys, err)
	}
	return checkBlock(dev, link, proc)
}

// checkBlock checks a block device by its directory in /sys.
func checkBlock(dev, link, proc string) (*Target, error) {
	name := filepath.Base(link)
	if _, err := os.Stat(filepath.Join(link, "partition")); err == nil {
		return nil, fmt.Errorf("%s is a partition; give the whole disk", dev)
	}
	read := func(p string) string {
		b, _ := os.ReadFile(filepath.Join(link, p))
		return strings.TrimSpace(string(b))
	}
	sectors, _ := strconv.ParseInt(read("size"), 10, 64)
	t := &Target{Path: dev, Size: sectors * 512, Model: strings.TrimSpace(read("device/vendor") + " " + read("device/model"))}
	switch {
	case strings.HasPrefix(name, "loop"):
		t.Kind = "loop"
	case strings.Contains(link, "/usb"):
		t.Kind = "usb"
	case read("removable") == "1":
		t.Kind = "removable"
	default:
		return nil, fmt.Errorf("%s (%s) is neither a USB nor a removable disk; Rookery writes media only to those, never to an internal disk", dev, name)
	}
	if t.Size <= 0 {
		return nil, fmt.Errorf("%s has no medium; it may have been ejected: unplug it and plug it in again", dev)
	}
	// Nothing on it may be in use.
	parts := map[string]bool{name: true}
	if ents, err := os.ReadDir(link); err == nil {
		for _, e := range ents {
			if strings.HasPrefix(e.Name(), name) {
				parts[e.Name()] = true
			}
		}
	}
	if in, err := mounted(proc, parts); err != nil {
		return nil, err
	} else if len(in) > 0 {
		return nil, fmt.Errorf("%s is in use: %s. Unmount it first (udisksctl unmount -b /dev/PART)", dev, strings.Join(in, ", "))
	}
	return t, nil
}

// mounted lists the mounts and swaps on the named block devices.
func mounted(proc string, names map[string]bool) ([]string, error) {
	var in []string
	f, err := os.Open(filepath.Join(proc, "self/mountinfo"))
	if err != nil {
		return nil, fmt.Errorf("read the mounts: %w", err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		for i, x := range fields {
			if x == "-" && i+2 < len(fields) {
				src := filepath.Base(fields[i+2])
				if names[src] {
					in = append(in, fmt.Sprintf("/dev/%s on %s", src, fields[4]))
				}
				break
			}
		}
	}
	if b, err := os.ReadFile(filepath.Join(proc, "swaps")); err == nil {
		for _, line := range strings.Split(string(b), "\n")[1:] {
			if f := strings.Fields(line); len(f) > 0 && names[filepath.Base(f[0])] {
				in = append(in, f[0]+" as swap")
			}
		}
	}
	return in, nil
}

// Flash writes the image to the device and reads it back to check it. It
// asks first, unless Yes.
func Flash(o FlashOptions) error {
	if o.Out == nil {
		o.Out = io.Discard
	}
	img, err := os.Stat(o.Image)
	if err != nil || !img.Mode().IsRegular() {
		return fmt.Errorf("the image %s is not a file", o.Image)
	}
	t, err := CheckTarget(o.Device, o.Sys, o.Proc)
	if err != nil {
		return err
	}
	if a, _ := filepath.Abs(o.Image); t.Kind == "file" {
		if b, _ := filepath.Abs(t.Path); a == b {
			return errors.New("the device is the image itself")
		}
	}
	if t.Kind != "file" && t.Size < img.Size() {
		return fmt.Errorf("%s holds %s, and the image is %s", t.Path, size(t.Size), size(img.Size()))
	}
	if !o.Yes {
		what := t.Kind
		if t.Model != "" {
			what += ", " + t.Model
		}
		if t.Kind != "file" {
			what += ", " + size(t.Size)
		}
		fmt.Fprintf(o.Out, "This erases everything on %s (%s) and writes %s to it.\nType the device's path to go on: ", t.Path, what, filepath.Base(o.Image))
		if o.In == nil {
			return errors.New("not confirmed")
		}
		line, _ := bufio.NewReader(o.In).ReadString('\n')
		if strings.TrimSpace(line) != t.Path {
			return errors.New("not confirmed; nothing was written")
		}
	}
	flags := os.O_WRONLY
	if t.Kind == "file" {
		flags |= os.O_TRUNC
	} else {
		// On Linux, O_EXCL on a block device fails while anything has it
		// mounted.
		flags |= os.O_EXCL
	}
	in, err := os.Open(o.Image)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(t.Path, flags, 0)
	if err != nil {
		return fmt.Errorf("open %s: %w", t.Path, err)
	}
	fmt.Fprintf(o.Out, "Writing %s to %s\n", filepath.Base(o.Image), t.Path)
	want := sha256.New()
	buf := make([]byte, 4<<20)
	n, err := io.CopyBuffer(io.MultiWriter(out, want), in, buf)
	if err == nil {
		err = out.Sync()
	}
	if err == nil && t.Kind != "file" {
		// Read back the device, not the page cache.
		_ = unix.Fadvise(int(out.Fd()), 0, 0, unix.FADV_DONTNEED)
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("write %s: %w", t.Path, err)
	}
	fmt.Fprintf(o.Out, "Checking %s\n", t.Path)
	back, err := os.Open(t.Path)
	if err != nil {
		return err
	}
	defer back.Close()
	if t.Kind != "file" {
		_ = unix.Fadvise(int(back.Fd()), 0, 0, unix.FADV_DONTNEED)
	}
	got := sha256.New()
	if _, err := io.CopyBuffer(got, io.LimitReader(back, n), buf); err != nil {
		return fmt.Errorf("read %s back: %w", t.Path, err)
	}
	if !bytes.Equal(got.Sum(nil), want.Sum(nil)) {
		return fmt.Errorf("%s does not hold what was written; use another stick", t.Path)
	}
	fmt.Fprintf(o.Out, "Wrote and checked %s on %s. Boot the machine from it; it erases one disk and installs without asking.\n", filepath.Base(o.Image), t.Path)
	return nil
}

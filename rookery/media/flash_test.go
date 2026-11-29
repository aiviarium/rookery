package media

import (
	"bytes"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Flash only ever writes to files here; the block device checks run on a
// fake /sys and /proc, and on a real internal disk only to see it refused.

func image(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "media.iso")
	b := make([]byte, 5<<20+123)
	_, _ = rand.Read(b)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestFlashToFile(t *testing.T) {
	img := image(t)
	dev := filepath.Join(t.TempDir(), "stick.img")
	if err := os.WriteFile(dev, []byte("old contents, longer than nothing"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	// Asked, and answered wrongly: nothing is written.
	err := Flash(FlashOptions{Image: img, Device: dev, In: strings.NewReader("yes\n"), Out: &out})
	if err == nil || !strings.Contains(out.String(), "erases everything on "+dev) {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if b, _ := os.ReadFile(dev); string(b) != "old contents, longer than nothing" {
		t.Fatal("written without confirmation")
	}
	// Answered with the device's path.
	if err := Flash(FlashOptions{Image: img, Device: dev, In: strings.NewReader(dev + "\n"), Out: &out}); err != nil {
		t.Fatal(err)
	}
	a, _ := os.ReadFile(img)
	b, _ := os.ReadFile(dev)
	if !bytes.Equal(a, b) {
		t.Fatal("the file does not hold the image")
	}
	// --yes, as tests pass it.
	if err := Flash(FlashOptions{Image: img, Device: dev, Yes: true}); err != nil {
		t.Fatal(err)
	}
	if err := Flash(FlashOptions{Image: img, Device: img, Yes: true}); err == nil {
		t.Fatal("flashed the image onto itself")
	}
	if err := Flash(FlashOptions{Image: img, Device: "", Yes: true}); err == nil || !strings.Contains(err.Error(), "--device") {
		t.Fatalf("no device: %v", err)
	}
}

// fakeSys makes /sys/dev/block/M:m -> a device directory, and a /proc.
func fakeSys(t *testing.T, devpath string, files map[string]string, mounts string) (link, proc string) {
	t.Helper()
	root := t.TempDir()
	link = filepath.Join(root, "sys/devices", devpath)
	for p, v := range files {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(link, p)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(link, p), []byte(v), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	proc = filepath.Join(root, "proc")
	if err := os.MkdirAll(filepath.Join(proc, "self"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proc, "self/mountinfo"), []byte(mounts), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proc, "swaps"), []byte("Filename Type Size Used Priority\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return link, proc
}

const rootMount = "22 1 259:2 / / rw,relatime shared:1 - ext4 /dev/nvme0n1p2 rw\n"

func TestCheckBlock(t *testing.T) {
	usb := map[string]string{"size": "62521344", "removable": "1", "device/vendor": "SanDisk", "device/model": "Ultra", "sdb1/partition": "1"}
	link, proc := fakeSys(t, "pci0000:00/0000:00:14.0/usb2/2-1/2-1:1.0/host6/target6:0:0/6:0:0:0/block/sdb", usb, rootMount)
	tg, err := checkBlock("/dev/sdb", link, proc)
	if err != nil || tg.Kind != "usb" || tg.Size != 62521344*512 || tg.Model != "SanDisk Ultra" {
		t.Fatalf("usb stick: %+v %v", tg, err)
	}
	// Mounted, even somewhere harmless: refused.
	link, proc = fakeSys(t, "pci0000:00/usb2/2-1/block/sdb", usb, rootMount+"30 22 8:17 / /run/media/me/STICK rw - vfat /dev/sdb1 rw\n")
	if _, err := checkBlock("/dev/sdb", link, proc); err == nil || !strings.Contains(err.Error(), "/dev/sdb1 on /run/media/me/STICK") {
		t.Fatalf("mounted stick: %v", err)
	}
	// An internal disk, though removable is unset: refused.
	link, proc = fakeSys(t, "pci0000:00/0000:00:1d.0/nvme/nvme0/nvme0n1", map[string]string{"size": "1000215216", "removable": "0"}, rootMount)
	if _, err := checkBlock("/dev/nvme0n1", link, proc); err == nil || !strings.Contains(err.Error(), "never to an internal disk") {
		t.Fatalf("internal disk: %v", err)
	}
	// A partition: refused.
	link, proc = fakeSys(t, "pci0000:00/usb2/2-1/block/sdb/sdb1", map[string]string{"size": "100", "partition": "1"}, rootMount)
	if _, err := checkBlock("/dev/sdb1", link, proc); err == nil || !strings.Contains(err.Error(), "partition") {
		t.Fatalf("partition: %v", err)
	}
	// An ejected stick: refused.
	link, proc = fakeSys(t, "pci0000:00/usb2/2-1/block/sdc", map[string]string{"size": "0", "removable": "1"}, rootMount)
	if _, err := checkBlock("/dev/sdc", link, proc); err == nil || !strings.Contains(err.Error(), "no medium") {
		t.Fatalf("ejected: %v", err)
	}
	// A loop device, as tests on a real machine would use.
	link, proc = fakeSys(t, "virtual/block/loop7", map[string]string{"size": "20480", "removable": "0"}, rootMount)
	if tg, err := checkBlock("/dev/loop7", link, proc); err != nil || tg.Kind != "loop" {
		t.Fatalf("loop: %+v %v", tg, err)
	}
}

// TestRealDiskRefused checks a disk of this machine that is neither USB
// nor removable; it is only looked at, never opened.
func TestRealDiskRefused(t *testing.T) {
	ents, _ := os.ReadDir("/sys/block")
	for _, e := range ents {
		n := e.Name()
		if strings.HasPrefix(n, "loop") || strings.HasPrefix(n, "ram") || strings.HasPrefix(n, "zram") || strings.HasPrefix(n, "dm-") {
			continue
		}
		real, err := filepath.EvalSymlinks(filepath.Join("/sys/block", n))
		if err != nil || strings.Contains(real, "/usb") {
			continue
		}
		if b, _ := os.ReadFile(filepath.Join(real, "removable")); strings.TrimSpace(string(b)) != "0" {
			continue
		}
		dev := "/dev/" + n
		if _, err := os.Stat(dev); err != nil {
			continue
		}
		// Only the check runs: Flash itself is never pointed at a real disk.
		if _, err := CheckTarget(dev, "", ""); err == nil || !strings.Contains(err.Error(), "internal disk") {
			t.Fatalf("%s, an internal disk: %v", dev, err)
		}
		return
	}
	t.Skip("no internal disk here to check")
}

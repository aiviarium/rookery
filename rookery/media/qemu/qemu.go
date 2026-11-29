// Package qemu runs the virtual machines of the media's boot tests: a
// UEFI machine with a blank disk, booted from the installer as a USB stick
// or a CD, and later from its disk alone. A machine's disks are files in
// its folder; it never gets a host block device.
//
// Waits are bounded twice: by a deadline, and by progress. An install
// that writes nothing to its disk and prints nothing on its console for
// Stall has hung, and Wait says so with the console's last lines, rather
// than waiting out the deadline.
package qemu

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Firmware is a UEFI firmware's code and its pristine variables.
type Firmware struct{ Code, Vars string }

// firmwares are where distributions put OVMF.
var firmwares = []Firmware{
	{"/usr/share/OVMF/OVMF_CODE_4M.fd", "/usr/share/OVMF/OVMF_VARS_4M.fd"},                 // Debian, Ubuntu
	{"/usr/share/OVMF/OVMF_CODE.fd", "/usr/share/OVMF/OVMF_VARS.fd"},                       // older Ubuntu
	{"/usr/share/qemu/ovmf-x86_64-4m-code.bin", "/usr/share/qemu/ovmf-x86_64-4m-vars.bin"}, // openSUSE
	{"/usr/share/edk2/ovmf/OVMF_CODE.fd", "/usr/share/edk2/ovmf/OVMF_VARS.fd"},             // Fedora
	{"/usr/share/edk2/x64/OVMF_CODE.4m.fd", "/usr/share/edk2/x64/OVMF_VARS.4m.fd"},         // Arch
}

// FindFirmware finds OVMF: $ROOKERY_BOOT_OVMF_CODE and _VARS, or a
// distribution's.
func FindFirmware() (Firmware, error) {
	if c, v := os.Getenv("ROOKERY_BOOT_OVMF_CODE"), os.Getenv("ROOKERY_BOOT_OVMF_VARS"); c != "" || v != "" {
		f := Firmware{c, v}
		if !isFile(c) || !isFile(v) {
			return f, fmt.Errorf("ROOKERY_BOOT_OVMF_CODE and ROOKERY_BOOT_OVMF_VARS must both name files")
		}
		return f, nil
	}
	for _, f := range firmwares {
		if isFile(f.Code) && isFile(f.Vars) {
			return f, nil
		}
	}
	return Firmware{}, errors.New("no UEFI firmware (OVMF): apt install ovmf, zypper install qemu-ovmf-x86_64, or set ROOKERY_BOOT_OVMF_CODE and ROOKERY_BOOT_OVMF_VARS")
}

// Check says what the boot tests are missing here, all at once.
func Check() error {
	var errs []error
	for _, p := range []string{"qemu-system-x86_64", "qemu-img", "xorriso"} {
		if _, err := exec.LookPath(p); err != nil {
			errs = append(errs, fmt.Errorf("%s is not on the PATH (apt install qemu-system-x86 qemu-utils xorriso)", p))
		}
	}
	if _, err := FindFirmware(); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// KVM reports whether this user can use KVM.
func KVM() bool {
	f, err := os.OpenFile("/dev/kvm", os.O_RDWR, 0)
	if err != nil {
		return false
	}
	f.Close()
	return true
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

// Machine is one virtual machine.
type Machine struct {
	Name string
	// Dir holds its firmware variables, console log and sockets.
	Dir string
	// Disk is its qcow2 disk, with the serial the installer sees.
	Disk, DiskSerial string
	// USB is a raw image attached as a removable USB stick, booted first.
	USB string
	// CDROM is an ISO attached as a CD, booted first.
	CDROM    string
	Memory   int // MiB
	CPUs     int
	KVM      bool
	Firmware Firmware

	cmd     *exec.Cmd
	done    chan struct{}
	err     error
	console net.Conn
	sock    string
	mu      sync.Mutex
}

// Log is the console's output so far.
func (m *Machine) Log() string {
	b, _ := os.ReadFile(m.logPath())
	return string(b)
}

func (m *Machine) logPath() string { return filepath.Join(m.Dir, "console.log") }

// sockPath is the console's socket: in Dir, or under /tmp when Dir is
// too long for a Unix socket's path.
func (m *Machine) sockPath() string {
	if m.sock == "" {
		m.sock = filepath.Join(m.Dir, "console.sock")
		if len(m.sock) > 100 {
			if d, err := os.MkdirTemp("/tmp", "rk8-qemu-"); err == nil {
				m.sock = filepath.Join(d, "console.sock")
			}
		}
	}
	return m.sock
}

// Args are QEMU's arguments.
func (m *Machine) Args(vars string) []string {
	a := []string{"-name", m.Name, "-machine", "q35", "-smp", strconv.Itoa(m.CPUs), "-m", strconv.Itoa(m.Memory),
		"-nodefaults", "-no-user-config", "-display", "none", "-vga", "none", "-monitor", "none",
		"-drive", "if=pflash,format=raw,readonly=on,file=" + m.Firmware.Code,
		"-drive", "if=pflash,format=raw,file=" + vars,
		"-drive", "if=none,id=disk0,format=qcow2,cache=unsafe,file=" + m.Disk,
		"-device", "virtio-blk-pci,drive=disk0,serial=" + m.DiskSerial + ",bootindex=2",
		"-netdev", "user,id=net0", "-device", "virtio-net-pci,netdev=net0",
		"-object", "rng-random,id=rng0,filename=/dev/urandom", "-device", "virtio-rng-pci,rng=rng0",
		"-chardev", "socket,id=con0,path=" + m.sockPath() + ",server=on,wait=off,logfile=" + m.logPath() + ",logappend=on",
		"-serial", "chardev:con0",
	}
	if m.KVM {
		a = append(a, "-accel", "kvm", "-cpu", "host")
	} else {
		a = append(a, "-accel", "tcg", "-cpu", "max")
	}
	if m.USB != "" {
		a = append(a, "-device", "qemu-xhci,id=xhci",
			"-drive", "if=none,id=stick,format=raw,file="+m.USB,
			"-device", "usb-storage,bus=xhci.0,drive=stick,removable=on,bootindex=1")
	}
	if m.CDROM != "" {
		a = append(a, "-drive", "if=none,id=cd,media=cdrom,readonly=on,file="+m.CDROM,
			"-device", "ide-cd,drive=cd,bootindex=1")
	}
	return a
}

// Start starts the machine. Its firmware variables are made once, so a
// later start keeps its boot entries.
func (m *Machine) Start() error {
	for _, p := range []string{m.Dir, m.Disk, m.USB, m.CDROM, m.Firmware.Code} {
		if strings.Contains(p, ",") {
			return fmt.Errorf("QEMU takes no commas in paths: %s", p)
		}
	}
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		return err
	}
	vars := filepath.Join(m.Dir, "vars.fd")
	if !isFile(vars) {
		b, err := os.ReadFile(m.Firmware.Vars)
		if err != nil {
			return err
		}
		if err := os.WriteFile(vars, b, 0o600); err != nil {
			return err
		}
	}
	_ = os.Remove(m.sockPath())
	cmd := exec.Command("qemu-system-x86_64", m.Args(vars)...)
	var stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stderr, &stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start QEMU: %w", err)
	}
	m.cmd, m.done = cmd, make(chan struct{})
	go func() {
		err := cmd.Wait()
		if err != nil && stderr.Len() > 0 {
			err = fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
		}
		m.err = err
		close(m.done)
	}()
	// Take the console, and drain it, so QEMU never waits on it.
	deadline := time.Now().Add(10 * time.Second)
	for {
		c, err := net.Dial("unix", m.sockPath())
		if err == nil {
			m.console = c
			go func() { _, _ = io.Copy(io.Discard, c) }()
			return nil
		}
		select {
		case <-m.done:
			return fmt.Errorf("QEMU ended at once: %v", m.err)
		default:
		}
		if time.Now().After(deadline) {
			m.Kill()
			return fmt.Errorf("QEMU's console socket did not appear within 10 s: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// Type writes text to the console, as a person at it would.
func (m *Machine) Type(s string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.console == nil {
		return errors.New("the machine is not running")
	}
	_ = m.console.SetWriteDeadline(time.Now().Add(10 * time.Second))
	for _, r := range s {
		if _, err := m.console.Write([]byte(string(r))); err != nil {
			return err
		}
		time.Sleep(2 * time.Millisecond)
	}
	return nil
}

// Running reports whether QEMU still runs.
func (m *Machine) Running() bool {
	if m.done == nil {
		return false
	}
	select {
	case <-m.done:
		return false
	default:
		return true
	}
}

// Fatal are console lines after which a machine never finishes.
var Fatal = []string{"An error occurred. Press enter to start a shell", "Kernel panic", "end Kernel panic",
	"autoinstall failed", "Something went wrong", "Failed to start", "emergency mode"}

// fatalIn finds a fatal line in log, ignoring units that may fail
// harmlessly.
func fatalIn(log string) string {
	for _, line := range strings.Split(log, "\n") {
		for _, f := range Fatal {
			if strings.Contains(line, f) {
				if f == "Failed to start" && !strings.Contains(line, "rookery") && !strings.Contains(line, "subiquity") {
					continue
				}
				return strings.TrimSpace(line)
			}
		}
	}
	return ""
}

// Tail is the console's last lines, for errors.
func (m *Machine) Tail(n int) string {
	lines := strings.Split(strings.TrimRight(clean(m.Log()), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// clean drops terminal escapes and carriage returns.
func clean(s string) string {
	var b strings.Builder
	esc := false
	for _, r := range s {
		switch {
		case esc:
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
				esc = false
			}
		case r == 0x1b:
			esc = true
		case r == '\r':
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// progress is how much the machine has written: its console and its disk.
func (m *Machine) progress() int64 {
	var n int64
	for _, p := range []string{m.logPath(), m.Disk} {
		if st, err := os.Stat(p); err == nil {
			n += st.Size()
			if s, ok := st.Sys().(*syscall.Stat_t); ok {
				n += s.Blocks * 512
			}
		}
	}
	return n
}

// Wait waits for QEMU to end, by deadline, failing early on a fatal
// console line or when nothing moved for stall.
func (m *Machine) Wait(ctx context.Context, deadline, stall time.Duration) error {
	end := time.Now().Add(deadline)
	last, moved := m.progress(), time.Now()
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-m.done:
			if m.err != nil {
				return fmt.Errorf("QEMU ended with %v; the console's end:\n%s", m.err, m.Tail(40))
			}
			return nil
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
		if f := fatalIn(clean(m.Log())); f != "" {
			return fmt.Errorf("%s failed: %q; the console's end:\n%s", m.Name, f, m.Tail(60))
		}
		if p := m.progress(); p != last {
			last, moved = p, time.Now()
		} else if time.Since(moved) > stall {
			return fmt.Errorf("%s has written nothing to its disk or console for %v; the console's end:\n%s", m.Name, stall, m.Tail(40))
		}
		if time.Now().After(end) {
			return fmt.Errorf("%s did not finish within %v; the console's end:\n%s", m.Name, deadline, m.Tail(40))
		}
	}
}

// WaitFor waits until the console shows text, by deadline, failing early
// as Wait does, and when QEMU ends.
func (m *Machine) WaitFor(ctx context.Context, text string, deadline, stall time.Duration) error {
	end := time.Now().Add(deadline)
	last, moved := m.progress(), time.Now()
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		log := clean(m.Log())
		if strings.Contains(log, text) {
			return nil
		}
		if f := fatalIn(log); f != "" {
			return fmt.Errorf("%s failed: %q; the console's end:\n%s", m.Name, f, m.Tail(60))
		}
		select {
		case <-m.done:
			return fmt.Errorf("%s ended (%v) before its console showed %q; the console's end:\n%s", m.Name, m.err, text, m.Tail(40))
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
		if p := m.progress(); p != last {
			last, moved = p, time.Now()
		} else if time.Since(moved) > stall {
			return fmt.Errorf("%s has written nothing for %v while waiting for %q; the console's end:\n%s", m.Name, stall, text, m.Tail(40))
		}
		if time.Now().After(end) {
			return fmt.Errorf("%s's console did not show %q within %v; its end:\n%s", m.Name, text, deadline, m.Tail(40))
		}
	}
}

// Kill stops QEMU at once.
func (m *Machine) Kill() {
	if m.console != nil {
		m.console.Close()
		m.console = nil
	}
	if m.cmd == nil || m.cmd.Process == nil {
		return
	}
	_ = m.cmd.Process.Kill()
	select {
	case <-m.done:
	case <-time.After(10 * time.Second):
	}
	if m.sock != "" && !strings.HasPrefix(m.sock, m.Dir) {
		_ = os.RemoveAll(filepath.Dir(m.sock))
	}
	m.sock = ""
}

// NewDisk makes a blank qcow2 disk.
func NewDisk(path, size string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "qemu-img", "create", "-q", "-f", "qcow2", path, size).CombinedOutput()
	if err != nil {
		return fmt.Errorf("qemu-img create: %v: %s", err, out)
	}
	return nil
}

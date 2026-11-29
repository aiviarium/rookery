package qemu

import (
	"strings"
	"testing"
)

func TestArgs(t *testing.T) {
	m := &Machine{Name: "m", Dir: "/w", Disk: "/w/disk.qcow2", DiskSerial: "s1", USB: "/w/media.iso", Memory: 2048, CPUs: 2, KVM: true,
		Firmware: Firmware{Code: "/fw/code", Vars: "/fw/vars"}}
	a := strings.Join(m.Args("/w/vars.fd"), " ")
	for _, want := range []string{"-accel kvm", "file=/w/disk.qcow2", "serial=s1,bootindex=2", "usb-storage,bus=xhci.0,drive=stick,removable=on,bootindex=1",
		"file=/w/media.iso", "readonly=on,file=/fw/code", "file=/w/vars.fd", "-netdev user,id=net0"} {
		if !strings.Contains(a, want) {
			t.Errorf("no %q in %s", want, a)
		}
	}
	if strings.Contains(strings.ReplaceAll(a, "/dev/urandom", ""), "/dev/") {
		t.Errorf("a host device in %s", a)
	}
	m.USB, m.CDROM, m.KVM = "", "/w/media.iso", false
	a = strings.Join(m.Args("/w/vars.fd"), " ")
	if !strings.Contains(a, "ide-cd,drive=cd,bootindex=1") || strings.Contains(a, "usb-storage") || !strings.Contains(a, "-accel tcg") {
		t.Errorf("CD: %s", a)
	}
}

func TestFatal(t *testing.T) {
	log := "ok\n\x1b[0;31m[FAILED] Failed to start foo.service\r\nmore\n"
	if f := fatalIn(clean(log)); f != "" {
		t.Errorf("an unrelated unit is fatal: %q", f)
	}
	log += "[FAILED] Failed to start rookery-enrol.service - Enrol\n"
	if f := fatalIn(clean(log)); !strings.Contains(f, "rookery-enrol") {
		t.Errorf("fatal: %q", f)
	}
	if f := fatalIn("An error occurred. Press enter to start a shell\n"); f == "" {
		t.Error("the installer's error is not fatal")
	}
}

package media

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"
)

// NotChosen stands in for the target disk until the installer's early
// command has picked it: an installer that skipped that command finds no
// such disk and stops before it partitions anything.
const NotChosen = "/dev/rookery-disk-not-chosen"

// Autoinstall is Subiquity's autoinstall for these options.
func Autoinstall(o Options) map[string]any {
	password := o.PasswordHash
	if password == "" {
		// No password: neither `!` (which sshd without PAM takes for a
		// locked account) nor a guessable one.
		password = "*"
	}
	keys := append([]string{}, o.SSHKeys...)
	prepare := "set -e; install -D -m 0755 " + MediaDir + "/rookery " + RunBinary + "; " +
		RunBinary + " media installer prepare --media " + MediaDir + " --autoinstall /autoinstall.yaml"
	late := []any{RunBinary + " media installer stage --media " + MediaDir + " --target /target"}
	if o.Console != "" {
		late = append(late, "curtin in-target --target=/target -- update-grub")
	}
	mirror := []any{map[string]any{"arches": []any{"default"}, "uri": OfflineMirror}}
	ai := map[string]any{
		"version":              1,
		"interactive-sections": []any{},
		"locale":               "en_US.UTF-8",
		"keyboard":             map[string]any{"layout": o.Keyboard},
		"refresh-installer":    map[string]any{"update": false},
		"source":               map[string]any{"id": "ubuntu-server-minimal", "search_drivers": false},
		"drivers":              map[string]any{"install": false},
		"oem":                  map[string]any{"install": false},
		"codecs":               map[string]any{"install": false},
		// Offline: see OfflineMirror.
		"apt": map[string]any{"geoip": false, "preserve_sources_list": false, "fallback": "offline-install",
			"primary": mirror, "security": mirror},
		"identity": map[string]any{"hostname": o.Hostname, "username": o.User, "password": password},
		"ssh":      map[string]any{"install-server": len(keys) > 0, "allow-pw": false, "authorized-keys": keys},
		"storage":  map[string]any{"layout": map[string]any{"name": "direct", "match": map[string]any{"path": NotChosen}}},
		// The first command picks the disk and rewrites /autoinstall.yaml,
		// which Subiquity reads again after the early commands.
		"early-commands": []any{[]any{"sh", "-c", prepare}},
		"late-commands":  late,
		// Power off, not reboot: a machine that boots the stick again
		// would install again. The person takes the stick out first.
		"shutdown": "poweroff",
	}
	if o.WiFi.SSID != "" {
		ai["network"] = o.WiFi.network()
	}
	return ai
}

// WiFi is a wireless network to join.
type WiFi struct {
	SSID, Password string
	// Interface is the wireless interface; "" lets the installer find it.
	Interface string
}

// WiFiAuto stands in for the wireless interface until the installer's
// early command finds it: netplan cannot match Wi-Fi devices by pattern.
const WiFiAuto = "rookery-wifi-auto"

// network is the autoinstall's network section: wired DHCP as without
// one, and the Wi-Fi network.
func (w WiFi) network() map[string]any {
	ap := map[string]any{}
	if w.Password != "" {
		ap["password"] = w.Password
	}
	iface := w.Interface
	if iface == "" {
		iface = WiFiAuto
	}
	return map[string]any{
		"version":   2,
		"ethernets": map[string]any{"wired": map[string]any{"match": map[string]any{"name": "en*"}, "dhcp4": true, "optional": true}},
		"wifis":     map[string]any{iface: map[string]any{"dhcp4": true, "optional": true, "access-points": map[string]any{w.SSID: ap}}},
	}
}

// ResolveWiFi puts the machine's first wireless interface in place of
// WiFiAuto; without one it drops the Wi-Fi network, and wired DHCP stays.
// It returns the interface, or "".
func ResolveWiFi(ai map[string]any, wireless []string) string {
	net, _ := ai["network"].(map[string]any)
	wifis, _ := net["wifis"].(map[string]any)
	settings, ok := wifis[WiFiAuto]
	if !ok {
		return ""
	}
	delete(wifis, WiFiAuto)
	if len(wireless) == 0 {
		delete(net, "wifis")
		return ""
	}
	wifis[wireless[0]] = settings
	return wireless[0]
}

// UserData is the NoCloud user-data carrying an autoinstall.
func UserData(ai map[string]any) ([]byte, error) {
	b, err := json.MarshalIndent(map[string]any{"autoinstall": ai}, "", "  ")
	if err != nil {
		return nil, err
	}
	// JSON is YAML; cloud-init wants the header.
	return append([]byte("#cloud-config\n"), append(b, '\n')...), nil
}

var (
	kernelLine = regexp.MustCompile(`^\s*linux(efi)?\s+\S*/casper/vmlinuz`)
	menuSetRE  = regexp.MustCompile(`^\s*set (timeout|default)=`)
)

// PatchGrub makes the live ISO's boot menu start the first installer entry
// with the NoCloud seed on the media, after 5 seconds.
func PatchGrub(cfg, console string) (string, error) {
	add := `autoinstall "ds=nocloud;s=` + SeedDir + `"`
	if console != "" {
		// The last console= is /dev/console, where the installer shows
		// itself; keep the screen too.
		add += " console=tty0 console=" + console + ",115200n8"
	}
	var out []string
	entries := 0
	for _, line := range strings.Split(strings.TrimRight(cfg, "\n"), "\n") {
		switch {
		case kernelLine.MatchString(line):
			if !strings.Contains(line, "autoinstall") {
				if i := strings.Index(line, " ---"); i >= 0 {
					line = line[:i] + " " + add + line[i:]
				} else {
					line = strings.TrimRight(line, " ") + " " + add
				}
			}
			entries++
		case menuSetRE.MatchString(line):
			continue
		}
		out = append(out, line)
	}
	if entries == 0 {
		return "", errors.New("the ISO's boot menu has no Ubuntu installer entry (/casper/vmlinuz); is it an Ubuntu Server live ISO?")
	}
	return "set default=0\nset timeout=5\n" + strings.Join(out, "\n") + "\n", nil
}

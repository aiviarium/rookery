//go:build linux

package hostd

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
)

var osHostname = os.Hostname

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// Limits of units and logs.
const (
	CommandTimeout = 30 * time.Second
	LogsDefault    = 100
	LogsMax        = 1000
)

// ---- Host

func (d *Daemon) status(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	id, err := hexUUID(d.id.ID)
	if err != nil {
		return nil, err
	}
	typ, fs := d.hostType()
	features := []any{}
	for _, f := range fs {
		features = append(features, f)
	}
	roots := []any{}
	for _, r := range d.roots() {
		roots = append(roots, d.t.MustStruct("FileRoot", map[string]any{"path": r.path, "writable": r.writable, "label": r.label}))
	}
	f := map[string]any{"id": id, "hostname": hostname(), "version": d.o.Version, "os": d.osInfo(), "bootedAt": bootedAt(),
		"type": d.t.Enum("HostType." + typ), "features": features, "roots": roots, "sessions": uint64(d.sessions.running() + d.terms.running(ctx))}
	f["filesFacet"], f["home"] = FilesFacet(d.Node()), d.filesHome()
	if a := d.lastApplied(); a != nil {
		f["applied"] = a
	}
	if b, err := d.build(); err == nil {
		f["build"] = b
	}
	if st, ok := d.storageStatus(); ok {
		f["storage"] = st
	}
	if li := d.linkNow(); li != nil && li.hub != "" {
		lf := map[string]any{"hub": li.hub, "transport": li.transport, "since": li.since.UTC()}
		if li.group != "" {
			lf["group"] = li.group
		}
		f["link"] = d.t.MustStruct("HostLink", lf)
	}
	return d.t.MustStruct("HostStatus", f), nil
}

func hexUUID(h string) (value.UUID, error) {
	var u value.UUID
	b, err := hexDecode(h)
	if err != nil || len(b) != 16 {
		return u, fmt.Errorf("host.json: the id %q is not 32 hex digits", h)
	}
	copy(u[:], b)
	return u, nil
}

func hexDecode(s string) ([]byte, error) {
	out := make([]byte, len(s)/2)
	if len(s)%2 != 0 {
		return nil, fmt.Errorf("odd length")
	}
	for i := range out {
		n, err := strconv.ParseUint(s[2*i:2*i+2], 16, 8)
		if err != nil {
			return nil, err
		}
		out[i] = byte(n)
	}
	return out, nil
}

func (d *Daemon) osInfo() value.Struct {
	rel := map[string]string{}
	if b, err := os.ReadFile("/etc/os-release"); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			if k, v, ok := strings.Cut(l, "="); ok {
				rel[k] = strings.Trim(v, `"'`)
			}
		}
	}
	var u syscall.Utsname
	kernel := ""
	if syscall.Uname(&u) == nil {
		kernel = utsString(u.Release[:])
	}
	return d.t.MustStruct("OsInfo", map[string]any{"name": rel["ID"], "version": rel["VERSION_ID"], "arch": runtime.GOARCH, "kernel": kernel})
}

func utsString(b []int8) string {
	var out []byte
	for _, c := range b {
		if c == 0 {
			break
		}
		out = append(out, byte(c))
	}
	return string(out)
}

func uptime() time.Duration {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return 0
	}
	s, _ := strconv.ParseFloat(f[0], 64)
	return time.Duration(s * float64(time.Second))
}

func bootedAt() time.Time { return time.Now().Add(-uptime()).Truncate(time.Second).UTC() }

// cpuSample is the last reading of /proc/stat, for the CPU use since.
type cpuSample struct{ busy, total uint64 }

func readCPU() cpuSample {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return cpuSample{}
	}
	line, _, _ := strings.Cut(string(b), "\n")
	f := strings.Fields(line)
	var s cpuSample
	for i, x := range f[1:] {
		n, _ := strconv.ParseUint(x, 10, 64)
		s.total += n
		if i != 3 && i != 4 { // idle and iowait
			s.busy += n
		}
	}
	return s
}

func (d *Daemon) cpuUse() float64 {
	now := readCPU()
	d.mu.Lock()
	last := d.cpu
	d.cpu = now
	d.mu.Unlock()
	if last.total == 0 || now.total <= last.total {
		// No reading yet: sample a short while.
		sample := 200 * time.Millisecond
		if d.o.CPUSample > 0 {
			sample = d.o.CPUSample
		}
		time.Sleep(sample)
		last, now = now, readCPU()
		d.mu.Lock()
		d.cpu = now
		d.mu.Unlock()
	}
	if now.total <= last.total {
		return 0
	}
	return float64(now.busy-last.busy) / float64(now.total-last.total)
}

func meminfo() map[string]uint64 {
	out := map[string]uint64{}
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return out
	}
	for _, l := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		f := strings.Fields(v)
		if len(f) == 0 {
			continue
		}
		n, _ := strconv.ParseUint(f[0], 10, 64)
		if len(f) > 1 && f[1] == "kB" {
			n *= 1024
		}
		out[k] = n
	}
	return out
}

var realFS = map[string]bool{"ext2": true, "ext3": true, "ext4": true, "xfs": true, "btrfs": true, "zfs": true, "vfat": true,
	"f2fs": true, "bcachefs": true, "ntfs": true, "ntfs3": true, "exfat": true, "nfs": true, "nfs4": true, "cifs": true, "fuse.sshfs": true, "virtiofs": true}

func (d *Daemon) filesystems() []any {
	out := []any{}
	b, err := os.ReadFile("/proc/self/mounts")
	if err != nil {
		return out
	}
	seen := map[string]bool{}
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Fields(l)
		if len(f) < 3 || !realFS[f[2]] || seen[f[1]] {
			continue
		}
		mount := strings.ReplaceAll(f[1], `\040`, " ")
		var st syscall.Statfs_t
		if syscall.Statfs(mount, &st) != nil {
			continue
		}
		seen[f[1]] = true
		bs := uint64(st.Bsize)
		total, free, avail := st.Blocks*bs, st.Bfree*bs, st.Bavail*bs
		out = append(out, d.t.MustStruct("Filesystem", map[string]any{"mount": mount, "fstype": f[2], "total": total,
			"used": total - free, "available": avail}))
	}
	return out
}

func (d *Daemon) network() []any {
	out := []any{}
	b, err := os.ReadFile("/proc/net/dev")
	if err != nil {
		return out
	}
	addrs := interfaceAddrs()
	for _, l := range strings.Split(string(b), "\n")[2:] {
		name, rest, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		f := strings.Fields(rest)
		if name == "lo" || len(f) < 9 {
			continue
		}
		rx, _ := strconv.ParseUint(f[0], 10, 64)
		tx, _ := strconv.ParseUint(f[8], 10, 64)
		as := []any{}
		for _, a := range addrs[name] {
			as = append(as, a)
		}
		out = append(out, d.t.MustStruct("NetInterface", map[string]any{"name": name, "addresses": as, "rxBytes": rx, "txBytes": tx}))
	}
	return out
}

func (d *Daemon) gpus(ctx context.Context) []any {
	out := []any{}
	if _, err := exec.LookPath("nvidia-smi"); err != nil {
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, "nvidia-smi", "--query-gpu=name,memory.total,memory.used,utilization.gpu",
		"--format=csv,noheader,nounits").Output()
	if err != nil {
		return out
	}
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		p := strings.Split(l, ",")
		if len(p) < 4 {
			continue
		}
		total, _ := strconv.ParseFloat(strings.TrimSpace(p[1]), 64)
		used, _ := strconv.ParseFloat(strings.TrimSpace(p[2]), 64)
		util, _ := strconv.ParseFloat(strings.TrimSpace(p[3]), 64)
		out = append(out, d.t.MustStruct("Gpu", map[string]any{"name": strings.TrimSpace(p[0]), "memoryTotal": uint64(total) << 20,
			"memoryUsed": uint64(used) << 20, "utilization": util / 100}))
	}
	return out
}

func (d *Daemon) stats(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	load := []any{}
	if b, err := os.ReadFile("/proc/loadavg"); err == nil {
		for _, x := range strings.Fields(string(b))[:3] {
			v, _ := strconv.ParseFloat(x, 64)
			load = append(load, v)
		}
	}
	m := meminfo()
	mem := d.t.MustStruct("Memory", map[string]any{"total": m["MemTotal"], "used": m["MemTotal"] - m["MemAvailable"], "available": m["MemAvailable"]})
	swap := d.t.MustStruct("Memory", map[string]any{"total": m["SwapTotal"], "used": m["SwapTotal"] - m["SwapFree"], "available": m["SwapFree"]})
	var active, failed, inactive uint64
	if d.systemd() {
		if us, err := d.units(ctx); err == nil {
			for _, u := range us {
				switch u.Active {
				case "active":
					active++
				case "failed":
					failed++
				default:
					inactive++
				}
			}
		}
	}
	return d.t.MustStruct("Stats", map[string]any{"at": time.Now().UTC(), "load": load, "cpus": uint64(runtime.NumCPU()), "cpu": d.cpuUse(),
		"memory": mem, "swap": swap, "filesystems": d.filesystems(), "network": d.network(), "gpus": d.gpus(ctx),
		"units":    d.t.MustStruct("UnitCounts", map[string]any{"active": active, "failed": failed, "inactive": inactive}),
		"uptimeMs": uint64(uptime() / time.Millisecond)}), nil
}

func (d *Daemon) power(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "PowerRequest")
	if err != nil {
		return nil, err
	}
	verb := d.t.EnumName(f["verb"])
	switch verb {
	case "reboot", "poweroff", "suspend":
	default:
		return nil, fmt.Errorf("%w: no power verb %q", errInvalid, verb)
	}
	force, _ := f["force"].(bool)
	if n := d.sessions.running() + d.terms.running(ctx); n > 0 && !force {
		return nil, d.precondition("host.sessions_running", fmt.Sprintf("%d sessions run on the host", n), "close them, or force it")
	}
	if !d.systemd() {
		return nil, d.precondition("host.no_systemd", "this host has no systemd to "+verb+" it", "")
	}
	if _, err := d.systemctl(ctx, "systemd-run", "--quiet", "--on-active=2", "systemctl", verb); err != nil {
		return nil, err
	}
	return nil, nil
}

// UpdateScript is what Host.update runs as root.
const UpdateScript = `export DEBIAN_FRONTEND=noninteractive
apt-get update -q && apt-get -y -q -o Dpkg::Options::=--force-confold upgrade`

// update upgrades the system's packages in a session the caller owns,
// which goes on when the caller leaves.
func (d *Daemon) update(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	script := d.o.Update
	if script == "" {
		script = UpdateScript
	}
	root, err := d.resolve("root")
	if err != nil {
		return nil, err
	}
	sh := "/bin/sh"
	if fileExists("/bin/bash") {
		sh = "/bin/bash"
	}
	s, err := d.sessions.start(spec{kind: "process", title: "Update the system", command: []string{"update"}, owner: c.Principal,
		action: "Host.update", rows: defaultRows, cols: defaultCols, closeIn: true,
		steps: []step{{name: "update", account: root, role: "root", argv: []string{sh, "-c", script}}}})
	if err != nil {
		return nil, err
	}
	return d.sessionValue(s), nil
}

// ---- Processes

func (d *Daemon) listProcesses(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	ents, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	ticks := 100.0 // USER_HZ on Linux
	boot := bootedAt()
	up := uptime().Seconds()
	page := uint64(os.Getpagesize())
	users := map[uint32]string{}
	out := []any{}
	for _, e := range ents {
		pid, err := strconv.ParseUint(e.Name(), 10, 32)
		if err != nil {
			continue
		}
		dir := filepath.Join("/proc", e.Name())
		st, err := os.ReadFile(filepath.Join(dir, "stat"))
		if err != nil {
			continue
		}
		// pid (comm) state ppid ... utime(14) stime(15) ... starttime(22) vsize rss(24)
		open, close := bytes.IndexByte(st, '('), bytes.LastIndexByte(st, ')')
		if open < 0 || close < open {
			continue
		}
		name := string(st[open+1 : close])
		f := strings.Fields(string(st[close+1:]))
		if len(f) < 22 {
			continue
		}
		ppid, _ := strconv.ParseUint(f[1], 10, 32)
		ut, _ := strconv.ParseFloat(f[11], 64)
		stt, _ := strconv.ParseFloat(f[12], 64)
		start, _ := strconv.ParseFloat(f[19], 64)
		rss, _ := strconv.ParseUint(f[21], 10, 64)
		age := up - start/ticks
		cpu := 0.0
		if age > 0 {
			cpu = (ut + stt) / ticks / age
		}
		var uid uint32
		if fi, err := os.Stat(dir); err == nil {
			if s, ok := fi.Sys().(*syscall.Stat_t); ok {
				uid = s.Uid
			}
		}
		u, ok := users[uid]
		if !ok {
			u = accountByUID(uid)
			users[uid] = u
		}
		cmd := []any{}
		if b, err := os.ReadFile(filepath.Join(dir, "cmdline")); err == nil {
			for _, a := range strings.Split(strings.TrimRight(string(b), "\x00"), "\x00") {
				if a != "" {
					cmd = append(cmd, a)
				}
			}
		}
		out = append(out, d.t.MustStruct("Process", map[string]any{"pid": pid, "ppid": ppid, "user": u, "name": name, "command": cmd,
			"state": f[0], "cpu": cpu, "memory": rss * page, "startedAt": boot.Add(time.Duration(start / ticks * float64(time.Second)))}))
	}
	return out, nil
}

func (d *Daemon) signalProcess(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "ProcessSignal")
	if err != nil {
		return nil, err
	}
	sig, err := d.signalOf(f["signal"])
	if err != nil {
		return nil, err
	}
	pid := sval.Uint(f, "pid")
	if pid <= 1 || pid > 1<<22 {
		return nil, fmt.Errorf("%w: no process %d to signal", errNotFound, pid)
	}
	if err := syscall.Kill(int(pid), sig); err != nil {
		if err == syscall.ESRCH {
			return nil, fmt.Errorf("%w: no process %d", errNotFound, pid)
		}
		return nil, err
	}
	return nil, nil
}

// ---- Units

type unitRow struct {
	Unit        string `json:"unit"`
	Load        string `json:"load"`
	Active      string `json:"active"`
	Sub         string `json:"sub"`
	Description string `json:"description"`
}

// systemctl runs a systemd program to its end and answers its output.
func (d *Daemon) systemctl(ctx context.Context, name string, args ...string) ([]byte, error) {
	if !d.systemd() {
		return nil, d.precondition("host.no_systemd", "this host has no systemd", "")
	}
	ctx, cancel := context.WithTimeout(ctx, CommandTimeout)
	defer cancel()
	var stderr bytes.Buffer
	c := exec.CommandContext(ctx, name, args...)
	c.Stderr = &stderr
	out, err := c.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return out, fmt.Errorf("%w: %s %s: %s", errPrecondition, name, strings.Join(args, " "), msg)
	}
	return out, nil
}

func (d *Daemon) units(ctx context.Context) ([]unitRow, error) {
	b, err := d.systemctl(ctx, "systemctl", "list-units", "--all", "--no-pager", "--output=json")
	if err != nil {
		return nil, err
	}
	var rows []unitRow
	if err := json.Unmarshal(b, &rows); err != nil {
		return nil, fmt.Errorf("systemctl list-units: %w", err)
	}
	return rows, nil
}

func (d *Daemon) unitValue(r unitRow, enabled string) value.Struct {
	f := map[string]any{"name": r.Unit, "description": r.Description, "load": r.Load, "active": r.Active, "sub": r.Sub}
	if enabled != "" {
		f["enabled"] = enabled
	}
	return d.t.MustStruct("SystemUnit", f)
}

func (d *Daemon) listUnits(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	rows, err := d.units(ctx)
	if err != nil {
		if !d.systemd() {
			return nil, err // host.no_systemd
		}
		// rookery.hosts.units_failure_reason: what systemd said, as the reason's message.
		return nil, d.t.Detailed(status.FailedPrecondition, sval.Detail{Reason: "host.units_unavailable", Retryable: true,
			Message: "systemd could not list the units: " + conform.CleanMessage(message(err, errPrecondition)),
			Fix:     "look at systemctl list-units on the host"})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Unit < rows[j].Unit })
	out := []any{}
	for _, r := range rows {
		out = append(out, d.unitValue(r, ""))
	}
	return out, nil
}

func unitName(s string) bool {
	if s == "" || len(s) > 256 || strings.HasPrefix(s, "-") {
		return false
	}
	for _, r := range s {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_.:@\\", r)
		if !ok {
			return false
		}
	}
	return true
}

func (d *Daemon) unitArg(call *session.ServerCall, v any) (string, error) {
	u, _ := v.(string)
	if !unitName(u) {
		return "", fmt.Errorf("%w: %q is not a unit's name", errInvalid, u)
	}
	if !strings.Contains(u, ".") {
		u += ".service"
	}
	return u, nil
}

func (d *Daemon) getUnit(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	u, err := d.unitArg(call, in)
	if err != nil {
		return nil, err
	}
	b, err := d.systemctl(ctx, "systemctl", "show", "--no-pager", "--", u)
	if err != nil {
		return nil, err
	}
	props := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		if k, v, ok := strings.Cut(sc.Text(), "="); ok {
			props[k] = v
		}
	}
	if props["LoadState"] == "not-found" {
		return nil, fmt.Errorf("%w: no unit %s", errNotFound, u)
	}
	pm := map[string]any{}
	for k, v := range props {
		pm[k] = v
	}
	r := unitRow{Unit: u, Load: props["LoadState"], Active: props["ActiveState"], Sub: props["SubState"], Description: props["Description"]}
	return d.t.MustStruct("UnitDetail", map[string]any{"unit": d.unitValue(r, props["UnitFileState"]), "properties": pm}), nil
}

func (d *Daemon) actUnit(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	f, err := d.input(call, "UnitAction")
	if err != nil {
		return nil, err
	}
	u, err := d.unitArg(call, f["unit"])
	if err != nil {
		return nil, err
	}
	verb := d.t.EnumName(f["verb"])
	switch verb {
	case "start", "stop", "restart", "reload", "enable", "disable":
	default:
		return nil, fmt.Errorf("%w: no unit verb %q", errInvalid, verb)
	}
	if _, err := d.systemctl(ctx, "systemctl", verb, "--", u); err != nil {
		if strings.Contains(err.Error(), "not found") || strings.Contains(err.Error(), "does not exist") {
			return nil, fmt.Errorf("%w: no unit %s", errNotFound, u)
		}
		return nil, err
	}
	return nil, nil
}

// ---- Logs

type journalLine struct {
	Cursor   string `json:"__CURSOR"`
	Realtime string `json:"__REALTIME_TIMESTAMP"`
	Unit     string `json:"_SYSTEMD_UNIT"`
	Priority string `json:"PRIORITY"`
	Message  any    `json:"MESSAGE"`
	PID      string `json:"_PID"`
}

func (d *Daemon) entry(l journalLine) value.Struct {
	us, _ := strconv.ParseInt(l.Realtime, 10, 64)
	pr, err := strconv.ParseUint(l.Priority, 10, 8)
	if err != nil {
		pr = 6
	}
	msg := ""
	switch m := l.Message.(type) {
	case string:
		msg = m
	case []any: // bytes that are not UTF-8
		b := make([]byte, 0, len(m))
		for _, x := range m {
			if n, ok := x.(float64); ok {
				b = append(b, byte(n))
			}
		}
		msg = strings.ToValidUTF8(string(b), "�")
	}
	f := map[string]any{"cursor": []byte(l.Cursor), "at": time.UnixMicro(us).UTC(), "priority": pr, "message": msg}
	if l.Unit != "" {
		f["unit"] = l.Unit
	}
	if pid, err := strconv.ParseUint(l.PID, 10, 32); err == nil {
		f["pid"] = pid
	}
	return d.t.MustStruct("JournalEntry", f)
}

// containerFile is where systemd says it runs in a container.
var containerFile = "/run/systemd/container"

// inContainer reports whether this host is a container, such as a Docker
// install's local host.
func inContainer() bool {
	_, err := os.Stat(containerFile)
	return err == nil
}

// ownTransports are the journal matches that keep a container host's log
// to its own: the kernel's ring buffer and the audit log are the machine's
// it runs on, which the journal of a privileged container reads too.
// journalctl ORs matches of one field.
func ownTransports(container bool) []string {
	if !container {
		return nil
	}
	return []string{"_TRANSPORT=journal", "_TRANSPORT=stdout", "_TRANSPORT=syslog"}
}

// journal builds the journalctl command line of a query.
func (d *Daemon) journal(call *session.ServerCall, follow bool) ([]string, int, error) {
	f, err := d.input(call, "LogQuery")
	if err != nil {
		return nil, 0, err
	}
	if !d.systemd() {
		return nil, 0, d.precondition("host.no_systemd", "this host has no systemd journal", "")
	}
	args := []string{"-o", "json", "--no-pager", "-q"}
	if u, ok := f["unit"]; ok && u != nil {
		unit, err := d.unitArg(call, u)
		if err != nil {
			return nil, 0, err
		}
		args = append(args, "-u", unit)
	} else {
		args = append(args, ownTransports(inContainer())...)
	}
	if p, ok := f["priority"]; ok && p != nil {
		if p.(uint64) > 7 {
			return nil, 0, fmt.Errorf("%w: a priority is from 0 to 7", errInvalid)
		}
		args = append(args, "-p", strconv.FormatUint(p.(uint64), 10))
	}
	limit := LogsDefault
	if l, ok := f["limit"].(uint64); ok && l > 0 {
		limit = int(min(l, LogsMax))
	}
	from := false
	if a, ok := f["after"].([]byte); ok && len(a) > 0 {
		args = append(args, "--after-cursor="+string(a))
		from = true
	} else if s, ok := f["since"].(time.Time); ok {
		args = append(args, "--since=@"+strconv.FormatInt(s.Unix(), 10))
		from = true
	}
	if !from {
		if follow && f["limit"] == nil {
			limit = 10
		}
		args = append(args, "-n", strconv.Itoa(limit))
	}
	if follow {
		args = append(args, "-f")
	}
	return args, limit, nil
}

func (d *Daemon) readLogs(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	args, limit, err := d.journal(call, false)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, CommandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "journalctl", args...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, d.precondition("host.no_journal", "journalctl: "+err.Error(), "")
	}
	entries := []any{}
	var next string
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for len(entries) < limit && sc.Scan() {
		var l journalLine
		if json.Unmarshal(sc.Bytes(), &l) != nil {
			continue
		}
		entries = append(entries, d.entry(l))
		next = l.Cursor
	}
	_ = cmd.Process.Kill()
	werr := cmd.Wait()
	if len(entries) == 0 && werr != nil && stderr.Len() > 0 && !strings.Contains(werr.Error(), "killed") {
		return nil, fmt.Errorf("%w: journalctl: %s", errInvalid, strings.TrimSpace(stderr.String()))
	}
	page := map[string]any{"entries": entries}
	if next != "" {
		page["next"] = []byte(next)
	}
	return d.t.MustStruct("JournalPage", page), nil
}

func (d *Daemon) followLogs(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	args, _, err := d.journal(call, true)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, "journalctl", args...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, d.precondition("host.no_journal", "journalctl: "+err.Error(), "")
	}
	defer func() { cancel(); _ = cmd.Wait() }()
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var l journalLine
		if json.Unmarshal(sc.Bytes(), &l) != nil {
			continue
		}
		if err := call.Send(ctx, d.entry(l)); err != nil {
			return nil, err
		}
	}
	return nil, ctx.Err()
}

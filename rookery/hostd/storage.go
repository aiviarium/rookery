//go:build linux

package hostd

import (
	"bufio"
	"context"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/aiviarium/sparrow/go/session"
)

// The low-disk watch. Every StorageEvery (and at start) rookeryd reads the
// root filesystem's free space and, where the quota command exists, the
// agent account's quota, and tells each crossing once to whoever watches
// (Host.watchEvents): a condition is told when it begins and again only
// after it has cleared, so a disk that stays full is not repeated.
const (
	// StorageEvery is how often the watch reads, by default.
	StorageEvery = 5 * time.Minute
	// A host is low on space under lowFreePercent or lowFreeBytes, and clear again above clearFreePercent.
	lowFreePercent   = 10
	lowFreeBytes     = 5 << 30
	clearFreePercent = 15
	// A quota is low from quotaLowPercent used, and clear again under quotaClearPercent.
	quotaLowPercent   = 90
	quotaClearPercent = 85
)

// hostEvent is what the watch tells.
type hostEvent struct {
	kind  string // low_storage or quota_low
	path  string
	free  uint64
	total uint64
	at    time.Time
}

// quotaReading is the agent account's quota on the filesystem closest to its limit.
type quotaReading struct {
	path  string
	used  uint64
	limit uint64
}

// storageState is the watch's memory: which conditions are active, the last quota read
// (Host.status shows it without running quota again) and who listens.
type storageState struct {
	mu     sync.Mutex
	active map[string]hostEvent
	quota  *quotaReading
	subs   map[chan hostEvent]struct{}
}

// diskFree is the free bytes (for programs that are not root) and size of the filesystem at path.
func diskFree(path string) (free, total uint64, err error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0, err
	}
	bs := uint64(st.Bsize)
	return st.Bavail * bs, st.Blocks * bs, nil
}

// storageLow reports whether free of total is low, and whether it has cleared.
func storageLow(free, total uint64) (low, clear bool) {
	if total == 0 {
		return false, true
	}
	low = free*100 < total*lowFreePercent || free < lowFreeBytes
	clear = free*100 > total*clearFreePercent && free >= lowFreeBytes
	return low, clear
}

// quotaLow reports whether a quota is low, and whether it has cleared.
func quotaLow(used, limit uint64) (low, clear bool) {
	if limit == 0 {
		return false, true
	}
	return used*100 >= limit*quotaLowPercent, used*100 < limit*quotaClearPercent
}

// parseQuota reads the output of `quota -w -u USER`: the filesystem with the
// most of its limit used, where the limit is the block soft limit or, with
// none, the hard limit. Blocks are 1 KiB.
func parseQuota(out string) (quotaReading, bool) {
	var best quotaReading
	found := false
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 4 || !strings.HasPrefix(f[0], "/") {
			continue
		}
		used, err1 := strconv.ParseUint(strings.TrimRight(f[1], "*"), 10, 64)
		soft, err2 := strconv.ParseUint(f[2], 10, 64)
		hard, err3 := strconv.ParseUint(f[3], 10, 64)
		if err1 != nil || err2 != nil || err3 != nil {
			continue
		}
		limit := soft
		if limit == 0 {
			limit = hard
		}
		if limit == 0 {
			continue
		}
		r := quotaReading{path: f[0], used: used << 10, limit: limit << 10}
		if !found || r.used*best.limit > best.used*r.limit {
			best, found = r, true
		}
	}
	return best, found
}

// readQuota runs the quota command for user when the host has one.
func readQuota(ctx context.Context, user string) (quotaReading, bool) {
	bin, err := exec.LookPath("quota")
	if err != nil {
		return quotaReading{}, false
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-w", "-u", user)
	cmd.Env = []string{"LC_ALL=C", "PATH=/usr/sbin:/usr/bin:/sbin:/bin"}
	out, err := cmd.Output()
	if err != nil && len(out) == 0 {
		return quotaReading{}, false
	}
	return parseQuota(string(out))
}

func (d *Daemon) statfs(path string) (uint64, uint64, error) {
	if d.o.Statfs != nil {
		return d.o.Statfs(path)
	}
	return diskFree(path)
}

func (d *Daemon) readQuota(ctx context.Context) (quotaReading, bool) {
	if d.o.Quota != nil {
		used, limit, path, ok := d.o.Quota(ctx)
		return quotaReading{path: path, used: used, limit: limit}, ok
	}
	if d.layout.Single {
		return quotaReading{}, false
	}
	return readQuota(ctx, d.record().agent())
}

// watchStorage reads the host's room now and every StorageEvery until ctx ends.
func (d *Daemon) watchStorage(ctx context.Context) {
	every := d.o.StorageEvery
	if every == 0 {
		every = StorageEvery
	}
	for {
		d.checkStorage(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

// checkStorage reads once and tells the crossings.
func (d *Daemon) checkStorage(ctx context.Context) {
	now := d.o.Now().UTC()
	if free, total, err := d.statfs("/"); err == nil {
		low, clear := storageLow(free, total)
		d.crossing("low_storage", low, clear, hostEvent{kind: "low_storage", path: "/", free: free, total: total, at: now})
	}
	q, ok := d.readQuota(ctx)
	d.stor.mu.Lock()
	if ok {
		d.stor.quota = &q
	} else {
		d.stor.quota = nil
	}
	d.stor.mu.Unlock()
	if ok {
		low, clear := quotaLow(q.used, q.limit)
		d.crossing("quota_low", low, clear, hostEvent{kind: "quota_low", path: q.path, free: q.limit - min(q.used, q.limit), total: q.limit, at: now})
	} else {
		d.crossing("quota_low", false, true, hostEvent{})
	}
}

// crossing tells ev when its condition begins and forgets it once it clears.
func (d *Daemon) crossing(kind string, low, clear bool, ev hostEvent) {
	d.stor.mu.Lock()
	defer d.stor.mu.Unlock()
	_, active := d.stor.active[kind]
	switch {
	case low && !active:
		if d.stor.active == nil {
			d.stor.active = map[string]hostEvent{}
		}
		d.stor.active[kind] = ev
		d.log.Warn("the host is low on room", "kind", kind, "path", ev.path, "freeBytes", ev.free, "totalBytes", ev.total)
		for ch := range d.stor.subs {
			select {
			case ch <- ev:
			default: // a watcher that does not read is skipped; it hears the next crossing
			}
		}
	case clear && active:
		delete(d.stor.active, kind)
	}
}

// watchEvents sends what is active now, then each crossing, until the caller ends the call.
func (d *Daemon) watchEvents(ctx context.Context, call *session.ServerCall, _ *caller) (any, error) {
	ch := make(chan hostEvent, 16)
	d.stor.mu.Lock()
	if d.stor.subs == nil {
		d.stor.subs = map[chan hostEvent]struct{}{}
	}
	d.stor.subs[ch] = struct{}{}
	var now []hostEvent
	for _, ev := range d.stor.active {
		now = append(now, ev)
	}
	d.stor.mu.Unlock()
	defer func() {
		d.stor.mu.Lock()
		delete(d.stor.subs, ch)
		d.stor.mu.Unlock()
	}()
	send := func(ev hostEvent) error {
		return call.Send(ctx, d.t.MustStruct("HostEvent", map[string]any{"kind": d.t.Enum("HostEventKind." + map[string]string{"low_storage": "lowStorage", "quota_low": "quotaLow"}[ev.kind]),
			"path": ev.path, "freeBytes": ev.free, "totalBytes": ev.total, "at": ev.at}))
	}
	for _, ev := range now {
		if err := send(ev); err != nil {
			return nil, err
		}
	}
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case ev := <-ch:
			if err := send(ev); err != nil {
				return nil, err
			}
		}
	}
}

// storageStatus is HostStatus.storage: the root filesystem's room and, from the
// watch's last reading, the agent's quota. Absent when the filesystem cannot be read.
func (d *Daemon) storageStatus() (any, bool) {
	free, total, err := d.statfs("/")
	if err != nil || total == 0 {
		return nil, false
	}
	f := map[string]any{"freeBytes": free, "totalBytes": total}
	d.stor.mu.Lock()
	q := d.stor.quota
	d.stor.mu.Unlock()
	if q != nil {
		f["quota"] = d.t.MustStruct("QuotaStatus", map[string]any{"usedBytes": q.used, "limitBytes": q.limit})
	}
	return d.t.MustStruct("StorageStatus", f), true
}

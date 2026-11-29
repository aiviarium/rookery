package spike

import (
	"context"
	"io"
	"os"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/node"
)

// TestSoak runs the TestSparrow set-up for SPIKE_SOAK (a duration, such as
// 1h): one client per binding calls echo as fast as it can with 4 calls in
// flight, and downloads 16 MiB every 10 s. Every minute it logs the calls,
// the errors, latency percentiles, the heap and the goroutines.
func TestSoak(t *testing.T) {
	d, err := time.ParseDuration(os.Getenv("SPIKE_SOAK"))
	if err != nil {
		t.Skip("set SPIKE_SOAK=1h to soak")
	}
	ms := newMesh(t, 2)
	a, b := ms.Members[0], ms.Members[1]
	pc, err := a.ListenUDP(4433)
	if err != nil {
		t.Fatal(err)
	}
	h, err := StartHub(pc, mustListen(t, a, 4434), a.Addr.String(), 4433, 4434)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	ctx, cancel := context.WithTimeout(context.Background(), d+time.Minute)
	defer cancel()
	if err := h.RegisterNode(ctx, UserSpaceDialer(b)); err != nil {
		t.Fatal(err)
	}
	n, err := BenchNode()
	if err != nil {
		t.Fatal(err)
	}
	defer n.Close()
	url, o := UserSpaceDialer(b).Options(h, "webtransport")
	go func() { _ = n.RunDial(ctx, url, o) }() // reconnects if the link drops

	type stats struct {
		mu        sync.Mutex
		lat       []time.Duration
		calls     atomic.Int64
		errs      atomic.Int64
		downloads atomic.Int64
		dlErrs    atomic.Int64
	}
	all := map[string]*stats{}
	end := time.Now().Add(d)
	var wg sync.WaitGroup
	for _, binding := range []string{"webtransport", "websocket"} {
		st := &stats{}
		all[binding] = st
		cli := node.New(node.Options{Auth: Bearer(AliceToken)})
		defer cli.Close()
		url, o := UserSpaceDialer(ms.Lighthouse).Options(h, binding)
		go func() { _ = cli.RunDial(ctx, url, o) }()
		ready := time.Now().Add(30 * time.Second)
		for {
			if _, err := cli.Call(ctx, "bench", "echo", []byte("x")); err == nil {
				break
			} else if time.Now().After(ready) {
				t.Fatalf("%s: bench never answered: %v", binding, err)
			}
			time.Sleep(50 * time.Millisecond)
		}
		for range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				msg := make([]byte, 64)
				for time.Now().Before(end) {
					s := time.Now()
					cctx, c := context.WithTimeout(ctx, 10*time.Second)
					_, err := cli.Call(cctx, "bench", "echo", msg)
					c()
					st.calls.Add(1)
					if err != nil {
						if st.errs.Add(1) <= 5 {
							t.Logf("%s: call error at %v: %v", binding, time.Since(end.Add(-d)).Round(time.Millisecond), err)
						}
						time.Sleep(100 * time.Millisecond)
						continue
					}
					st.mu.Lock()
					st.lat = append(st.lat, time.Since(s))
					st.mu.Unlock()
				}
			}()
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			for time.Now().Before(end) {
				time.Sleep(10 * time.Second)
				cctx, c := context.WithTimeout(ctx, time.Minute)
				cc, err := cli.Open(cctx, "bench", "download", uint64(16<<20), nil)
				if err == nil {
					var got int64
					got, err = io.Copy(io.Discard, cc.Reader(0))
					if err == nil {
						err = cc.Wait(cctx)
					}
					if err == nil && got != 16<<20 {
						err = io.ErrUnexpectedEOF
					}
				}
				c()
				st.downloads.Add(1)
				if err != nil {
					st.dlErrs.Add(1)
					t.Logf("download error: %v", err)
				}
			}
		}()
	}
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	start := time.Now()
	report := func() {
		var mem runtime.MemStats
		runtime.ReadMemStats(&mem)
		for _, binding := range []string{"webtransport", "websocket"} {
			st := all[binding]
			st.mu.Lock()
			lat := st.lat
			st.lat = nil
			st.mu.Unlock()
			sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
			var p50, p99, max time.Duration
			if len(lat) > 0 {
				p50, p99, max = lat[len(lat)/2], lat[len(lat)*99/100], lat[len(lat)-1]
			}
			t.Logf("t=%3.0fm %-12s calls %9d errors %d (this minute %d ok, p50 %v p99 %v max %v) downloads %d errors %d",
				time.Since(start).Minutes(), binding, st.calls.Load(), st.errs.Load(), len(lat),
				p50.Round(time.Microsecond), p99.Round(time.Microsecond), max.Round(time.Microsecond), st.downloads.Load(), st.dlErrs.Load())
		}
		t.Logf("t=%3.0fm heap in use %.1f MiB, goroutines %d", time.Since(start).Minutes(), float64(mem.HeapInuse)/(1<<20), runtime.NumGoroutine())
	}
	for time.Now().Before(end) {
		select {
		case <-tick.C:
			report()
		case <-time.After(time.Until(end)):
		}
	}
	wg.Wait()
	report()
	for binding, st := range all {
		if st.errs.Load() > 0 || st.dlErrs.Load() > 0 {
			t.Errorf("%s: %d call errors, %d download errors", binding, st.errs.Load(), st.dlErrs.Load())
		}
	}
}

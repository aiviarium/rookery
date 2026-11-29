// Command yjs-table is the Go half of spike 7: it stands for rookery serve.
// It keeps the documents' updates in a table (in memory), starts the Bun
// extension host on a pipe and serves it rookery.doctable, republishes the
// extension host's rookery.documents to clients and relays their sync
// streams to it, and runs the checks: two clients converge, latency,
// concurrent typing, a restart of the extension host that reloads from the
// table, and a third client that joins afterwards.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/transport/pipe"
	"github.com/aiviarium/sparrow/go/value"
	"github.com/aiviarium/sparrow/go/wire"
)

var (
	bunPath = flag.String("bun", "bun", "the bun binary")
	dir     = flag.String("dir", "..", "the directory of ext.ts and client.ts")
	rounds  = flag.Int("rounds", 200, "latency rounds")
	typing  = flag.Int("typing", 500, "characters each client types concurrently")
	bulk    = flag.Int("bulk", 5000, "characters one client types before the restart")
	linger  = flag.Duration("linger", 0, "session.Config.Linger toward the extension host (0: the default, 1 s)")
)

func main() {
	flag.Parse()
	abs, err := filepath.Abs(*dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	*dir = abs
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "FAILED:", err)
		os.Exit(1)
	}
	fmt.Println("PASS")
}

// ---- The table ------------------------------------------------------------

type table struct {
	mu   sync.Mutex
	rows map[string][][]byte
	n    int
	size int
}

func (t *table) append(doc string, u []byte) uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.rows[doc] = append(t.rows[doc], append([]byte(nil), u...))
	t.n++
	t.size += len(u)
	return uint64(len(t.rows[doc]))
}

func (t *table) load(doc string) []any {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]any, len(t.rows[doc]))
	for i, r := range t.rows[doc] {
		out[i] = r
	}
	return out
}

// compact replaces the first upto rows of doc by one update that covers
// them; rows appended after them are kept.
func (t *table) compact(doc string, u []byte, upto int) uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	rs := t.rows[doc]
	if upto > len(rs) {
		upto = len(rs)
	}
	for _, r := range rs[:upto] {
		t.size -= len(r)
	}
	t.n -= upto - 1
	t.size += len(u)
	t.rows[doc] = append([][]byte{append([]byte(nil), u...)}, rs[upto:]...)
	return uint64(len(t.rows[doc]))
}

func tableFacet(t *table) (*schema.Facet, *session.Mux) {
	b := node.NewFacet("rookery.doctable", "0.1.0").ID(16)
	appendIn := b.Struct("Append", node.Field("doc", node.String), node.Field("update", node.Bytes))
	compactIn := b.Struct("Compact", node.Field("doc", node.String), node.Field("update", node.Bytes), node.Field("upto", node.Uint))
	svc := b.Service("Table")
	load := svc.Method("load", node.String, node.Stream(node.Bytes), nil)
	app := svc.Method("append", appendIn, node.Uint, nil)
	compact := svc.Method("compact", compactIn, node.Uint, nil)
	f := b.MustBuild().Def
	m := session.NewMux()
	m.HandleFunc(16, compact, func(ctx context.Context, c *session.ServerCall) (any, error) {
		in, err := c.Input()
		if err != nil {
			return nil, err
		}
		s := in.(value.Struct)
		return t.compact(s[0].(string), s[1].([]byte), int(s[2].(uint64))), nil
	})
	m.HandleFunc(16, load, func(ctx context.Context, c *session.ServerCall) (any, error) {
		in, err := c.Input()
		if err != nil {
			return nil, err
		}
		for _, r := range t.load(in.(string)) {
			if err := c.Send(ctx, r); err != nil {
				return nil, err
			}
		}
		return nil, nil
	})
	m.HandleFunc(16, app, func(ctx context.Context, c *session.ServerCall) (any, error) {
		in, err := c.Input()
		if err != nil {
			return nil, err
		}
		s := in.(value.Struct)
		return t.append(s[0].(string), s[1].([]byte)), nil
	})
	return &f, m
}

func schemaOf(name string, fs ...schema.Facet) *schema.Schema {
	return &schema.Schema{Format: schema.Format, Name: name, Version: "0.1.0", Facets: fs, Annotations: schema.Annotations{}}
}

// ---- The extension host ---------------------------------------------------

type ext struct {
	mu   sync.Mutex
	sess *session.Session
	conn *pipe.Conn
	cmd  *exec.Cmd
	doc  *schema.Facet // rookery.documents as the extension host defines it
}

func (e *ext) current() (*session.Session, *schema.Facet) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.sess, e.doc
}

func (e *ext) start(ctx context.Context, t *table) error {
	f, mux := tableFacet(t)
	cmd := exec.Command(*bunPath, filepath.Join(*dir, "ext.ts"))
	cmd.Dir = *dir
	cmd.Stderr = os.Stderr
	conn, err := pipe.Spawn(cmd, nil)
	if err != nil {
		return err
	}
	s, err := session.NewServer(ctx, conn, session.Config{
		Schema:  schemaOf("rookery.serve", *f),
		Handler: mux,
		Linger:  *linger,
		Authenticate: func(ctx context.Context, h *wire.Hello) (string, error) {
			return "ext:documents", nil
		},
	})
	if err != nil {
		return fmt.Errorf("extension host handshake: %w", err)
	}
	df := s.PeerFacet("rookery.documents")
	if df == nil {
		return errors.New("the extension host published no rookery.documents")
	}
	e.mu.Lock()
	e.sess, e.conn, e.cmd, e.doc = s, conn, cmd, df
	e.mu.Unlock()
	return nil
}

// kill ends the extension host with SIGKILL: appends still in flight are lost.
func (e *ext) kill() {
	e.mu.Lock()
	cmd, c := e.cmd, e.conn
	e.sess = nil
	e.mu.Unlock()
	_ = cmd.Process.Kill()
	<-c.Exited()
}

func (e *ext) stop() {
	e.mu.Lock()
	s, c := e.sess, e.conn
	e.sess = nil
	e.mu.Unlock()
	if s == nil {
		return
	}
	s.GoAway(status.GoingAway, "restart", nil)
	select {
	case <-c.Exited():
	case <-time.After(5 * time.Second):
		_ = c.Close(status.GoingAway, "restart")
		<-c.Exited()
	}
}

// relay forwards a client's call to rookery.documents to the extension
// host, as rookery serve republishes a plugin's facet (plan section 8).
type relay struct{ e *ext }

func (r relay) ServeCall(ctx context.Context, in *session.ServerCall) {
	s, df := r.e.current()
	if s == nil {
		_ = in.Fail(&session.Error{Code: status.Unavailable, Message: "the extension host is not running"})
		return
	}
	md := wire.Metadata{}
	for k, v := range in.Metadata() {
		md[k] = v
	}
	md.SetCredit(in.CallerCredit())
	out, err := s.OpenRaw(context.WithoutCancel(ctx), session.ForwardRequest(in, df.ID, md), &session.CallOptions{ManualCredit: true})
	if err != nil {
		_ = in.Fail(&session.Error{Code: status.Unavailable, Message: err.Error()})
		return
	}
	_ = session.Relay(ctx, in, out)
}

// ---- Clients --------------------------------------------------------------

type client struct {
	name string
	s    *session.Session
	conn *pipe.Conn
	f    *schema.Facet
}

func startClient(ctx context.Context, name string, e *ext) (*client, error) {
	_, df := e.current()
	cmd := exec.Command(*bunPath, filepath.Join(*dir, "client.ts"), name)
	cmd.Dir = *dir
	cmd.Stderr = os.Stderr
	conn, err := pipe.Spawn(cmd, nil)
	if err != nil {
		return nil, err
	}
	mux := session.NewMux()
	mux.HandleFacet(df.ID, relay{e})
	s, err := session.NewServer(ctx, conn, session.Config{
		Schema:  schemaOf("rookery.serve", *df.Clone()),
		Handler: mux,
		Authenticate: func(ctx context.Context, h *wire.Hello) (string, error) {
			return "user:" + name, nil
		},
	})
	if err != nil {
		return nil, fmt.Errorf("%s handshake: %w", name, err)
	}
	f := s.PeerFacet("spike.client")
	if f == nil {
		return nil, fmt.Errorf("%s published no spike.client", name)
	}
	return &client{name: name, s: s, conn: conn, f: f}, nil
}

func (c *client) call(ctx context.Context, method string, in any) (any, error) {
	m, err := node.MethodByName(c.f, method)
	if err != nil {
		return nil, err
	}
	v, err := c.s.Unary(ctx, c.f.ID, m.ID, in, nil)
	if err != nil {
		return nil, fmt.Errorf("%s.%s: %w", c.name, method, err)
	}
	return v, nil
}

func (c *client) text(ctx context.Context) string {
	v, err := c.call(ctx, "text", nil)
	if err != nil {
		return "<" + err.Error() + ">"
	}
	return v.(string)
}

func (c *client) stop() {
	c.s.GoAway(status.GoingAway, "done", nil)
	select {
	case <-c.conn.Exited():
	case <-time.After(5 * time.Second):
		_ = c.conn.Close(status.GoingAway, "done")
	}
}

func extStats(ctx context.Context, e *ext) (value.Struct, error) {
	s, df := e.current()
	m, err := node.MethodByName(df, "stats")
	if err != nil {
		return nil, err
	}
	v, err := s.Unary(ctx, df.ID, m.ID, "notes", nil)
	if err != nil {
		return nil, err
	}
	return v.(value.Struct), nil
}

// converge waits until every client has the same text, of length want when
// want >= 0.
func converge(ctx context.Context, want int, cs ...*client) (string, time.Duration, error) {
	t0 := time.Now()
	for {
		texts := make([]string, len(cs))
		same := true
		for i, c := range cs {
			texts[i] = c.text(ctx)
			if i > 0 && texts[i] != texts[0] {
				same = false
			}
		}
		if same && (want < 0 || len(texts[0]) == want) {
			return texts[0], time.Since(t0), nil
		}
		if ctx.Err() != nil || time.Since(t0) > 30*time.Second {
			lens := []string{}
			for i, s := range texts {
				lens = append(lens, fmt.Sprintf("%s=%d", cs[i].name, len(s)))
			}
			return "", 0, fmt.Errorf("no convergence after 30 s: lengths %s, want %d", strings.Join(lens, " "), want)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func pct(d []float64, p float64) float64 {
	s := append([]float64(nil), d...)
	sort.Float64s(s)
	return s[int(p*float64(len(s)-1))]
}

func run() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	t := &table{rows: map[string][][]byte{}}
	e := &ext{}
	t0 := time.Now()
	if err := e.start(ctx, t); err != nil {
		return err
	}
	defer e.stop()
	fmt.Printf("extension host up in %v\n", time.Since(t0).Round(time.Millisecond))

	a, err := startClient(ctx, "A", e)
	if err != nil {
		return err
	}
	defer a.stop()
	b, err := startClient(ctx, "B", e)
	if err != nil {
		return err
	}
	defer b.stop()
	for _, c := range []*client{a, b} {
		if _, err := c.call(ctx, "ready", nil); err != nil {
			return err
		}
	}
	fmt.Printf("two clients synced %v after start\n", time.Since(t0).Round(time.Millisecond))

	// 1. A one-line edit each way.
	if _, err := a.call(ctx, "append", "hello from A. "); err != nil {
		return err
	}
	if _, err := b.call(ctx, "append", "hello from B. "); err != nil {
		return err
	}
	txt, _, err := converge(ctx, len("hello from A. hello from B. "), a, b)
	if err != nil {
		return err
	}
	fmt.Printf("converged: %q\n", txt)

	// 2. Latency: a marker stamped with the writer's clock, timed by the
	// reader when it appears. Alternating direction.
	var lat []float64
	for i := 0; i < *rounds; i++ {
		w, r := a, b
		if i%2 == 1 {
			w, r = b, a
		}
		m, _ := node.MethodByName(r.f, "waitFor")
		key := fmt.Sprintf("[%d@", i)
		wc, err := r.s.Call(ctx, r.f.ID, m.ID, key, nil)
		if err != nil {
			return err
		}
		// Let the waiter register before the write.
		time.Sleep(time.Millisecond)
		if _, err := w.call(ctx, "appendStamped", key); err != nil {
			return err
		}
		v, err := wc.Response(ctx)
		if err != nil {
			return err
		}
		lat = append(lat, v.(float64))
	}
	fmt.Printf("latency (writer's stamp to the reader seeing it, one way): p50 %.2f ms, p90 %.2f ms, p99 %.2f ms, max %.2f ms over %d rounds\n",
		pct(lat, 0.5), pct(lat, 0.9), pct(lat, 0.99), pct(lat, 1), len(lat))

	// 3. Concurrent typing, one transaction per character on both sides.
	before := len(a.text(ctx))
	tt := time.Now()
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, c := range []*client{a, b} {
		wg.Add(1)
		go func(c *client) {
			defer wg.Done()
			if _, err := c.call(ctx, "typeChars", uint64(*typing)); err != nil {
				errs <- err
			}
		}(c)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		return err
	}
	_, conv, err := converge(ctx, before+2**typing, a, b)
	if err != nil {
		return err
	}
	fmt.Printf("concurrent typing: %d + %d one-character transactions converged %v after the last keystroke (%v in all)\n",
		*typing, *typing, conv.Round(time.Millisecond), time.Since(tt).Round(time.Millisecond))

	// 4. Bulk: A types many characters alone.
	before = len(a.text(ctx))
	tb := time.Now()
	if _, err := a.call(ctx, "typeChars", uint64(*bulk)); err != nil {
		return err
	}
	_, conv, err = converge(ctx, before+*bulk, a, b)
	if err != nil {
		return err
	}
	fmt.Printf("bulk: %d one-character transactions from A reached B %v after A finished (%v in all, %.0f updates/s)\n",
		*bulk, conv.Round(time.Millisecond), time.Since(tb).Round(time.Millisecond), float64(*bulk)/time.Since(tb).Seconds())

	st, err := extStats(ctx, e)
	if err != nil {
		return err
	}
	sent, _ := a.call(ctx, "sent", nil)
	t.mu.Lock()
	rows, size := t.n, t.size
	t.mu.Unlock()
	fmt.Printf("table: %d updates, %d bytes (%.1f bytes per update); merged state %d bytes for %d characters; A sent %d bytes of update messages; ext persisted %v, pending %v\n",
		rows, size, float64(size)/float64(rows), st[0], len(a.text(ctx)), sent, st[2], st[3])

	// 5. Restart the extension host: it reloads from the table. The
	// clients' sync streams end; they open new ones by themselves.
	want := a.text(ctx)
	e.stop()
	if _, err := a.call(ctx, "append", " offline edit by A."); err != nil {
		return err
	}
	want += " offline edit by A."
	tr := time.Now()
	if err := e.start(ctx, t); err != nil {
		return err
	}
	c, err := startClient(ctx, "C", e)
	if err != nil {
		return err
	}
	defer c.stop()
	if _, err := c.call(ctx, "ready", nil); err != nil {
		return err
	}
	st, err = extStats(ctx, e)
	if err != nil {
		return err
	}
	t.mu.Lock()
	rows, size = t.n, t.size
	t.mu.Unlock()
	fmt.Printf("table after the restart's compaction: %d rows, %d bytes\n", rows, size)
	fmt.Printf("restart: extension host up and new client C synced in %v; load of %v updates took %.1f ms\n",
		time.Since(tr).Round(time.Millisecond), st[5], st[4])
	got, conv, err := converge(ctx, len(want), a, b, c)
	if err != nil {
		return err
	}
	if got != want {
		return errors.New("after the restart the text differs from the text before it plus A's offline edit")
	}
	fmt.Printf("after restart: A, B and C converged (A's offline edit included) %v after C was ready; %d characters\n", conv.Round(time.Millisecond), len(got))
	if _, err := c.call(ctx, "append", " C was here."); err != nil {
		return err
	}
	if _, _, err := converge(ctx, len(got)+len(" C was here."), a, b, c); err != nil {
		return err
	}
	fmt.Println("an edit by C reached A and B")

	// 6. A crash: SIGKILL while appends are in flight. The clients still
	// hold every update, and their next step 2 gives the lost ones back.
	before = len(a.text(ctx))
	if _, err := a.call(ctx, "typeChars", uint64(2000)); err != nil {
		return err
	}
	e.kill()
	t.mu.Lock()
	rowsAtKill := t.n
	t.mu.Unlock()
	if err := e.start(ctx, t); err != nil {
		return err
	}
	got, conv, err = converge(ctx, before+2000, a, b, c)
	if err != nil {
		return err
	}
	fmt.Printf("crash: SIGKILL right after A typed 2000 characters (table had %d rows then); restarted, A, B and C converged %v later\n", rowsAtKill, conv.Round(time.Millisecond))
	if _, err := extStats(ctx, e); err != nil { // waits for its appends
		return err
	}
	a.stop()
	b.stop()
	c.stop()
	e.stop()
	if err := e.start(ctx, t); err != nil {
		return err
	}
	d, err := startClient(ctx, "D", e)
	if err != nil {
		return err
	}
	defer d.stop()
	if _, err := d.call(ctx, "ready", nil); err != nil {
		return err
	}
	if d.text(ctx) != got {
		return fmt.Errorf("the table lost updates: D has %d characters, the clients had %d", len(d.text(ctx)), len(got))
	}
	fmt.Printf("table complete: with every client gone, a fresh replica loaded from the table gives D the same %d characters\n", len(got))
	return nil
}

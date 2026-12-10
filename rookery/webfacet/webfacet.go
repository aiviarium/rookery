// Package webfacet is the facet rookery.web (interface rookery.web@1):
// the web build the hub serves in a browser. A build comes from a web
// source, a URL of a tar.gz archive with an optional checksum, which an
// admin checks and then accepts, or from an upload. Each is unpacked as a
// version and the hub is switched to it in one step, and any version the
// store keeps can be switched back to.
package webfacet

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/webbuild"
)

// Name is the facet's name.
const Name = "rookery.web"

// Module is rookery.web as rookery serve publishes it.
var Module = facet.Module{Name: Name, Build: Build}

var (
	sourceKey    = rk.StorageKey{Namespace: rk.RookeryNamespace, Scope: rk.StorageGlobal, Key: "web/source"}
	candidateKey = rk.StorageKey{Namespace: rk.RookeryNamespace, Scope: rk.StorageGlobal, Key: "web/candidate"}
)

// FetchTimeout is how long a fetch of the source may take.
const FetchTimeout = 5 * time.Minute

// maxChecksumFile is the most a checksum file may hold.
const maxChecksumFile = 64 << 10

type webFacet struct {
	d  facet.Deps
	t  *sval.Types
	mu sync.Mutex // one change at a time
}

// Build makes rookery.web.
func Build(d facet.Deps) (*node.Facet, error) {
	f := &webFacet{d: d, t: sval.New(conform.Facet(interfaces.Web, Name))}
	return conform.Bind(interfaces.Web, Name, map[string]session.Handler{
		"Web.status":       session.HandlerFunc(f.status),
		"Web.setSource":    session.HandlerFunc(f.setSource),
		"Web.removeSource": session.HandlerFunc(f.removeSource),
		"Web.check":        session.HandlerFunc(f.check),
		"Web.accept":       session.HandlerFunc(f.accept),
		"Web.upload":       session.HandlerFunc(f.upload),
		"Web.use":          session.HandlerFunc(f.use),
	})
}

func fail(code status.Code, format string, a ...any) error {
	return &session.Error{Code: code, Message: fmt.Sprintf(format, a...)}
}

func (f *webFacet) store() (*webbuild.Store, error) {
	if f.d.Web == nil {
		return nil, fail(status.FailedPrecondition, "this server keeps no web builds")
	}
	return f.d.Web, nil
}

// Source is a web source as it is kept.
type Source struct {
	URL       string
	SHA256    string
	SHA256URL string
}

func (f *webFacet) source(ctx context.Context) (*Source, error) {
	e, err := f.d.State.Storage().Get(ctx, sourceKey)
	if err != nil || e == nil {
		return nil, err
	}
	v, _ := e.Value.(rk.Values)
	s := &Source{}
	s.URL, _ = v["url"].(string)
	s.SHA256, _ = v["sha256"].(string)
	s.SHA256URL, _ = v["sha256Url"].(string)
	if s.URL == "" {
		return nil, nil
	}
	return s, nil
}

type candidate struct {
	Digest   string
	Size     uint64
	At       time.Time
	Verified bool
}

func (f *webFacet) candidate(ctx context.Context) (*candidate, error) {
	e, err := f.d.State.Storage().Get(ctx, candidateKey)
	if err != nil || e == nil {
		return nil, err
	}
	v, _ := e.Value.(rk.Values)
	c := &candidate{}
	c.Digest, _ = v["digest"].(string)
	if n, ok := v["size"].(int64); ok {
		c.Size = uint64(n)
	}
	if ms, ok := v["checkedAt"].(int64); ok {
		c.At = time.UnixMilli(ms).UTC()
	}
	c.Verified, _ = v["verified"].(bool)
	// A candidate whose archive is gone is no candidate.
	if st, err := f.d.Web.Candidate(c.Digest); err != nil || uint64(st.Size) != c.Size {
		return nil, nil
	}
	return c, nil
}

func (f *webFacet) value(ctx context.Context) (any, error) {
	st, err := f.store()
	if err != nil {
		return nil, err
	}
	cur, err := st.Current()
	if err != nil {
		return nil, err
	}
	vs, err := st.Versions()
	if err != nil {
		return nil, err
	}
	list := make([]any, 0, len(vs))
	var curDigest string
	for _, v := range vs {
		m := map[string]any{"id": v.ID, "digest": v.Digest, "size": uint64(v.Size), "files": uint64(v.Files), "bytes": uint64(v.Bytes), "at": v.At}
		if v.By != "" {
			m["by"] = v.By
		}
		if v.Origin != "" {
			m["origin"] = v.Origin
		}
		list = append(list, f.t.MustStruct("WebVersion", m))
		if v.ID == cur {
			curDigest = v.Digest
		}
	}
	info := map[string]any{"versions": list}
	if cur != "" {
		info["current"] = cur
	}
	if f.d.WebDir != "" {
		info["webDir"] = f.d.WebDir
	}
	if s, err := f.source(ctx); err != nil {
		return nil, err
	} else if s != nil {
		m := map[string]any{"url": s.URL}
		if s.SHA256 != "" {
			m["sha256"] = s.SHA256
		}
		if s.SHA256URL != "" {
			m["sha256Url"] = s.SHA256URL
		}
		info["source"] = f.t.MustStruct("WebSource", m)
	}
	if c, err := f.candidate(ctx); err != nil {
		return nil, err
	} else if c != nil {
		info["candidate"] = f.t.MustStruct("WebCandidate", map[string]any{"digest": c.Digest, "size": c.Size, "checkedAt": c.At, "verified": c.Verified, "current": c.Digest == curDigest})
	}
	return f.t.Struct("WebInfo", info)
}

func (f *webFacet) status(ctx context.Context, _ *session.ServerCall) (any, error) {
	return f.value(ctx)
}

func (f *webFacet) by(ctx context.Context, call *session.ServerCall) string {
	if f.d.Caller == nil {
		return ""
	}
	return f.d.Caller(ctx, call).Principal
}

// ValidSource checks a source's fields.
func ValidSource(s Source) error {
	u, err := url.Parse(s.URL)
	if err != nil || u.Host == "" || u.User != nil {
		return fmt.Errorf("%q is not an address of an archive, such as https://example.com/web.tar.gz", s.URL)
	}
	if err := schemeOK(u, s.SHA256 != "" || s.SHA256URL != ""); err != nil {
		return err
	}
	if s.SHA256 != "" && !webbuild.ValidDigest(s.SHA256) {
		return errors.New("sha256 is 64 hex digits, in lower case")
	}
	if s.SHA256URL != "" {
		cu, err := url.Parse(s.SHA256URL)
		if err != nil || cu.Host == "" || cu.User != nil {
			return fmt.Errorf("%q is not an address of a checksum file", s.SHA256URL)
		}
		if err := schemeOK(cu, true); err != nil {
			return err
		}
	}
	return nil
}

// schemeOK allows https, and http where a checksum protects what is
// fetched or the address is on this machine.
func schemeOK(u *url.URL, checksum bool) error {
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		if checksum || isLoopback(u.Hostname()) {
			return nil
		}
		return errors.New("an http address needs a checksum: give sha256 or sha256Url, or use https")
	}
	return fmt.Errorf("%q: the address is https, or http with a checksum", u.String())
}

func isLoopback(h string) bool {
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func (f *webFacet) setSource(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	m, err := f.t.Fields("WebSource", in)
	if err != nil {
		return nil, err
	}
	s := Source{URL: sval.String(m, "url"), SHA256: strings.ToLower(sval.String(m, "sha256")), SHA256URL: sval.String(m, "sha256Url")}
	if err := ValidSource(s); err != nil {
		return nil, f.t.Invalid([]string{"url"}, err.Error())
	}
	st, err := f.store()
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, err := f.d.State.Storage().Set(ctx, sourceKey, rk.Values{"url": s.URL, "sha256": s.SHA256, "sha256Url": s.SHA256URL}, nil); err != nil {
		return nil, err
	}
	// What was fetched from the old source is not the new one's.
	if err := f.dropCandidate(ctx, st); err != nil {
		return nil, err
	}
	return f.value(ctx)
}

func (f *webFacet) dropCandidate(ctx context.Context, st *webbuild.Store) error {
	st.DropCandidate()
	_, err := f.d.State.Storage().Delete(ctx, candidateKey, nil)
	return err
}

func (f *webFacet) removeSource(ctx context.Context, _ *session.ServerCall) (any, error) {
	st, err := f.store()
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, err := f.d.State.Storage().Delete(ctx, sourceKey, nil); err != nil {
		return nil, err
	}
	if err := f.dropCandidate(ctx, st); err != nil {
		return nil, err
	}
	return f.value(ctx)
}

func (f *webFacet) client() *http.Client {
	if f.d.WebClient != nil {
		return f.d.WebClient
	}
	return &http.Client{Timeout: FetchTimeout, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		if req.URL.Scheme != "https" && req.URL.Scheme != "http" {
			return errors.New("a redirect to " + req.URL.Scheme)
		}
		return nil
	}}
}

func (f *webFacet) get(ctx context.Context, u string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "rookery")
	return f.client().Do(req)
}

// checksum finds what the source says the archive hashes to: its own
// sha256, or the file at sha256Url, or at the archive's address with
// .sha256 added, which may not exist. ok is false when there is none.
func (f *webFacet) checksum(ctx context.Context, s Source) (sum string, ok bool, err error) {
	if s.SHA256 != "" {
		return s.SHA256, true, nil
	}
	u, explicit := s.SHA256URL, true
	if u == "" {
		pu, perr := url.Parse(s.URL)
		if perr != nil {
			return "", false, perr
		}
		pu.Path += ".sha256"
		pu.RawQuery = ""
		u, explicit = pu.String(), false
	}
	resp, err := f.get(ctx, u)
	if err != nil {
		if explicit {
			return "", false, fail(status.Unavailable, "cannot fetch the checksum file: %v", err)
		}
		return "", false, nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		if explicit {
			return "", false, fail(status.Unavailable, "the checksum file's address answered %s", resp.Status)
		}
		return "", false, nil
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxChecksumFile))
	if err != nil {
		return "", false, fail(status.Unavailable, "cannot read the checksum file: %v", err)
	}
	sum, err = parseChecksum(string(b), path.Base(mustPath(s.URL)))
	if err != nil {
		return "", false, fail(status.DataLoss, "the checksum file: %v", err)
	}
	return sum, true, nil
}

func mustPath(u string) string {
	p, err := url.Parse(u)
	if err != nil {
		return ""
	}
	return p.Path
}

// parseChecksum reads a bare SHA-256, or the line of sha256sum's output
// for the file name (or the only line).
func parseChecksum(text, name string) (string, error) {
	var lines []string
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	for _, l := range lines {
		fs := strings.Fields(l)
		h := strings.ToLower(fs[0])
		if !webbuild.ValidDigest(h) {
			continue
		}
		if len(fs) == 1 || len(lines) == 1 || strings.TrimPrefix(fs[len(fs)-1], "*") == name {
			return h, nil
		}
	}
	return "", errors.New("has no SHA-256 for " + name)
}

func (f *webFacet) check(ctx context.Context, _ *session.ServerCall) (any, error) {
	if err := f.refreshCandidate(ctx); err != nil {
		return nil, err
	}
	return f.value(ctx)
}

// refreshCandidate fetches the web source into the candidate and records
// it. The caller holds no lock.
func (f *webFacet) refreshCandidate(ctx context.Context) error {
	st, err := f.store()
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	s, err := f.source(ctx)
	if err != nil {
		return err
	}
	if s == nil {
		return fail(status.FailedPrecondition, "no web source is set: set one first")
	}
	ctx, cancel := context.WithTimeout(ctx, FetchTimeout)
	defer cancel()
	want, verified, err := f.checksum(ctx, *s)
	if err != nil {
		return err
	}
	resp, err := f.get(ctx, s.URL)
	if err != nil {
		return fail(status.Unavailable, "cannot fetch the web source: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fail(status.Unavailable, "the web source answered %s", resp.Status)
	}
	if resp.ContentLength > st.Limits.OrDefault().Archive {
		return fail(status.ResourceExhausted, "the archive is larger than %d bytes", st.Limits.OrDefault().Archive)
	}
	g, err := st.Stage(resp.Body)
	if err != nil {
		if errors.Is(err, webbuild.ErrTooLarge) {
			return fail(status.ResourceExhausted, "%v", err)
		}
		return fail(status.Unavailable, "cannot read the web source: %v", err)
	}
	if verified && g.Digest != want {
		g.Discard()
		return fail(status.DataLoss, "the archive's SHA-256 is %s, not the %s the source gives", g.Digest, want)
	}
	g, err = st.KeepCandidate(g)
	if err != nil {
		return err
	}
	_, err = f.d.State.Storage().Set(ctx, candidateKey, rk.Values{"digest": g.Digest, "size": g.Size, "checkedAt": time.Now().UnixMilli(), "verified": verified}, nil)
	return err
}

func (f *webFacet) accept(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	m, err := f.t.Fields("WebAccept", in)
	if err != nil {
		return nil, err
	}
	digest := strings.ToLower(sval.String(m, "digest"))
	if _, err := f.acceptCandidate(ctx, digest, f.by(ctx, call)); err != nil {
		return nil, err
	}
	return f.value(ctx)
}

// acceptCandidate unpacks the candidate with that digest, switches the hub
// to it and answers the digest the hub now serves.
func (f *webFacet) acceptCandidate(ctx context.Context, digest, by string) (string, error) {
	st, err := f.store()
	if err != nil {
		return "", err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	c, err := f.candidate(ctx)
	if err != nil {
		return "", err
	}
	if c == nil {
		return "", fail(status.NotFound, "nothing is waiting to be accepted: check the source first")
	}
	if c.Digest != digest {
		return "", fail(status.FailedPrecondition, "the candidate's digest is %s, not %s: it may have changed since you looked", c.Digest, digest)
	}
	g, err := st.Candidate(c.Digest)
	if err != nil {
		return "", fail(status.NotFound, "the candidate is gone: check the source again")
	}
	origin := ""
	if s, _ := f.source(ctx); s != nil {
		origin = s.URL
	}
	v, err := f.install(ctx, st, g, by, origin)
	if err != nil {
		return "", err
	}
	if _, err := f.d.State.Storage().Delete(ctx, candidateKey, nil); err != nil {
		return "", err
	}
	return v.Digest, nil
}

// install unpacks a staged archive and switches the hub to it.
func (f *webFacet) install(ctx context.Context, st *webbuild.Store, g webbuild.Staged, by, origin string) (webbuild.Version, error) {
	v, err := st.Install(g, by, origin)
	if err != nil {
		return webbuild.Version{}, fail(status.InvalidArgument, "%v", err)
	}
	if err := st.Use(v.ID); err != nil {
		return webbuild.Version{}, err
	}
	if f.d.Log != nil {
		f.d.Log.Info("the hub's web build was switched", "version", v.ID, "origin", origin, "by", by)
	}
	return v, nil
}

func (f *webFacet) upload(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	m, err := f.t.Fields("WebUpload", in)
	if err != nil {
		return nil, err
	}
	tok, ok := m["data"].(value.Token)
	if !ok {
		return nil, f.t.Invalid([]string{"data"}, "the archive is a byte stream")
	}
	st, err := f.store()
	if err != nil {
		return nil, err
	}
	if n, ok := m["size"].(uint64); ok && int64(n) > st.Limits.OrDefault().Archive {
		return nil, fail(status.ResourceExhausted, "the archive is larger than %d bytes", st.Limits.OrDefault().Archive)
	}
	want := strings.ToLower(sval.String(m, "sha256"))
	if want != "" && !webbuild.ValidDigest(want) {
		return nil, f.t.Invalid([]string{"sha256"}, "64 hex digits")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	r := call.Reader(uint64(tok))
	g, err := st.Stage(readerCtx{ctx, r})
	if err != nil {
		if errors.Is(err, webbuild.ErrTooLarge) {
			return nil, fail(status.ResourceExhausted, "%v", err)
		}
		return nil, err
	}
	if want != "" && g.Digest != want {
		g.Discard()
		return nil, fail(status.DataLoss, "the archive's SHA-256 is %s, not %s", g.Digest, want)
	}
	if _, err := f.install(ctx, st, g, f.by(ctx, call), "upload"); err != nil {
		return nil, err
	}
	return f.value(ctx)
}

type readerCtx struct {
	ctx context.Context
	r   *session.ByteReader
}

func (r readerCtx) Read(p []byte) (int, error) { return r.r.ReadContext(r.ctx, p) }

func (f *webFacet) use(ctx context.Context, call *session.ServerCall) (any, error) {
	in, err := call.Input()
	if err != nil {
		return nil, err
	}
	m, err := f.t.Fields("WebUse", in)
	if err != nil {
		return nil, err
	}
	st, err := f.store()
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	id := sval.String(m, "id")
	if err := st.Use(id); err != nil {
		if errors.Is(err, webbuild.ErrNoVersion) {
			return nil, fail(status.NotFound, "the server keeps no version %q", id)
		}
		return nil, err
	}
	f.d.Log.Info("the hub's web build was switched", "version", id, "by", f.by(ctx, call))
	return f.value(ctx)
}

// FollowMarkerFile is in rookery serve's state directory: it says that the
// web build follows the server's upgrade once the new server is up.
const FollowMarkerFile = "web-after-upgrade"

// FollowMarker is what an upgrade leaves for the server that follows it.
type FollowMarker struct {
	Version string    `json:"version"`
	By      string    `json:"by"`
	At      time.Time `json:"at"`
}

// FollowMarkerPath is the marker in a state directory.
func FollowMarkerPath(dir string) string { return filepath.Join(dir, FollowMarkerFile) }

// ReadFollowMarker reads the marker, nil when there is none.
func ReadFollowMarker(dir string) (*FollowMarker, error) {
	if dir == "" {
		return nil, nil
	}
	b, err := os.ReadFile(FollowMarkerPath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var m FollowMarker
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("%s: %w", FollowMarkerPath(dir), err)
	}
	return &m, nil
}

// RemoveFollowMarker removes the marker, if there is one.
func RemoveFollowMarker(dir string) error {
	if dir == "" {
		return nil
	}
	err := os.Remove(FollowMarkerPath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// SourceSet reports whether the server has a web source to follow.
func SourceSet(ctx context.Context, d facet.Deps) (bool, error) {
	if d.Web == nil {
		return false, nil
	}
	f := &webFacet{d: d}
	s, err := f.source(ctx)
	if err != nil {
		return false, err
	}
	return s != nil, nil
}

// MarkAfterUpgrade writes the marker that the web build follows the
// upgrade, when there is a web source and web is not false. It answers
// whether it wrote one.
func MarkAfterUpgrade(ctx context.Context, d facet.Deps, version, by string, web bool) (bool, error) {
	if !web || d.StateDir == "" {
		return false, nil
	}
	set, err := SourceSet(ctx, d)
	if err != nil || !set {
		return false, err
	}
	if err := WriteFollowMarker(d.StateDir, version, by); err != nil {
		return false, err
	}
	return true, nil
}

// WriteFollowMarker leaves the marker that the web build follows an
// upgrade to a service directory, without asking whether a source is set:
// the root upgrade here runs without the server's state open.
func WriteFollowMarker(dir, version, by string) error {
	if dir == "" {
		return nil
	}
	m := FollowMarker{Version: version, By: by, At: time.Now().UTC()}
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	path := FollowMarkerPath(dir)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// FollowResult is how the last follow of the web source went.
type FollowResult struct {
	Digest string    `json:"digest,omitempty"`
	By     string    `json:"by,omitempty"`
	At     time.Time `json:"at"`
	Error  string    `json:"error,omitempty"`
}

// FollowFile is in the web build store's directory: how the last follow of
// the web source went.
const FollowFile = "follow.json"

func followPath(d facet.Deps) string {
	if d.Web == nil {
		return ""
	}
	return filepath.Join(d.Web.Dir, FollowFile)
}

// FollowSource fetches the web source into a candidate and switches the hub
// to it: what check and accept do in one step, for the web build that
// follows the server's upgrade. It answers the digest the hub now serves.
func FollowSource(ctx context.Context, d facet.Deps, by string) (string, error) {
	if d.Log == nil {
		d.Log = slog.Default()
	}
	f := &webFacet{d: d}
	digest, err := f.follow(ctx, by)
	r := FollowResult{Digest: digest, By: by, At: time.Now().UTC()}
	if err != nil {
		r.Error = err.Error()
	}
	recordFollow(d, r)
	return digest, err
}

func (f *webFacet) follow(ctx context.Context, by string) (string, error) {
	if err := f.refreshCandidate(ctx); err != nil {
		return "", err
	}
	c, err := f.candidate(ctx)
	if err != nil {
		return "", err
	}
	if c == nil {
		return "", fail(status.FailedPrecondition, "nothing was fetched from the web source")
	}
	return f.acceptCandidate(ctx, c.Digest, by)
}

// recordFollow keeps how a follow went, in memory and in the web build
// store, so the next process reports it too.
func recordFollow(d facet.Deps, r FollowResult) {
	if d.WebFollow != nil {
		d.WebFollow.Set(facet.WebFollowResult{Digest: r.Digest, By: r.By, At: r.At, Err: r.Error})
	}
	path := followPath(d)
	if path == "" {
		return
	}
	b, err := json.Marshal(r)
	if err == nil {
		tmp := path + ".tmp"
		if err = os.WriteFile(tmp, b, 0o644); err == nil {
			if err = os.Rename(tmp, path); err != nil {
				os.Remove(tmp)
			}
		}
	}
	if err != nil && d.Log != nil {
		d.Log.Warn("cannot record the web build's follow of the source", "err", err)
	}
}

// LastFollow is how the last follow of the web source went, nil when none
// did. It reads what this process kept, else the web build store's record.
func LastFollow(d facet.Deps) (*FollowResult, error) {
	if d.WebFollow != nil {
		if r := d.WebFollow.Last(); r != nil {
			return &FollowResult{Digest: r.Digest, By: r.By, At: r.At, Error: r.Err}, nil
		}
	}
	path := followPath(d)
	if path == "" {
		return nil, nil
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r FollowResult
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &r, nil
}

// Status is the web build for rookery.server's ServerInfo: what the hub
// serves, its source, the candidate, and how the last follow went.
func Status(ctx context.Context, d facet.Deps) (map[string]any, error) {
	if d.Web == nil {
		return nil, nil
	}
	f := &webFacet{d: d}
	out := map[string]any{}
	cur, err := d.Web.Current()
	if err != nil {
		return nil, err
	}
	if cur != "" {
		if v, err := d.Web.Version(cur); err == nil {
			out["serving"] = v.Digest
		} else {
			out["serving"] = cur
		}
	}
	if s, err := f.source(ctx); err != nil {
		return nil, err
	} else if s != nil {
		out["source"] = s.URL
	}
	if c, err := f.candidate(ctx); err != nil {
		return nil, err
	} else if c != nil {
		out["candidate"] = c.Digest
	}
	last, err := LastFollow(d)
	if err != nil {
		return nil, err
	}
	if last != nil {
		if !last.At.IsZero() {
			out["followedAt"] = last.At
		}
		if last.Error != "" {
			out["followError"] = last.Error
		}
	}
	return out, nil
}

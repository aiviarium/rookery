// Package webfacet is the facet rookery.web (interface rookery.web@1):
// the web build the hub serves in a browser. A build comes from a web
// source, a URL of a tar.gz archive with an optional checksum, which an
// admin checks and then accepts, or from an upload. Each is unpacked as a
// version and the hub is switched to it in one step, and any version the
// store keeps can be switched back to.
package webfacet

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/interfaces/conform"
	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/facet"
	"github.com/aiviarium/rookery/rookery/webbuild"
)

// Name is the facet's name.
const Name = "rookery.web"

// Module is rookery.web as rookery serve publishes it.
var Module = facet.Module{Name: Name, Build: Build}

var (
	sourceKey    = api.StorageKey{Namespace: api.RookeryNamespace, Scope: api.StorageGlobal, Key: "web/source"}
	candidateKey = api.StorageKey{Namespace: api.RookeryNamespace, Scope: api.StorageGlobal, Key: "web/candidate"}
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
	e, err := f.d.Platform.Storage().Get(ctx, sourceKey)
	if err != nil || e == nil {
		return nil, err
	}
	v, _ := e.Value.(api.Values)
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
	e, err := f.d.Platform.Storage().Get(ctx, candidateKey)
	if err != nil || e == nil {
		return nil, err
	}
	v, _ := e.Value.(api.Values)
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
	if _, err := f.d.Platform.Storage().Set(ctx, sourceKey, api.Values{"url": s.URL, "sha256": s.SHA256, "sha256Url": s.SHA256URL}, nil); err != nil {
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
	_, err := f.d.Platform.Storage().Delete(ctx, candidateKey, nil)
	return err
}

func (f *webFacet) removeSource(ctx context.Context, _ *session.ServerCall) (any, error) {
	st, err := f.store()
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, err := f.d.Platform.Storage().Delete(ctx, sourceKey, nil); err != nil {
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
	st, err := f.store()
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	s, err := f.source(ctx)
	if err != nil {
		return nil, err
	}
	if s == nil {
		return nil, fail(status.FailedPrecondition, "no web source is set: set one first")
	}
	ctx, cancel := context.WithTimeout(ctx, FetchTimeout)
	defer cancel()
	want, verified, err := f.checksum(ctx, *s)
	if err != nil {
		return nil, err
	}
	resp, err := f.get(ctx, s.URL)
	if err != nil {
		return nil, fail(status.Unavailable, "cannot fetch the web source: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fail(status.Unavailable, "the web source answered %s", resp.Status)
	}
	if resp.ContentLength > st.Limits.OrDefault().Archive {
		return nil, fail(status.ResourceExhausted, "the archive is larger than %d bytes", st.Limits.OrDefault().Archive)
	}
	g, err := st.Stage(resp.Body)
	if err != nil {
		if errors.Is(err, webbuild.ErrTooLarge) {
			return nil, fail(status.ResourceExhausted, "%v", err)
		}
		return nil, fail(status.Unavailable, "cannot read the web source: %v", err)
	}
	if verified && g.Digest != want {
		g.Discard()
		return nil, fail(status.DataLoss, "the archive's SHA-256 is %s, not the %s the source gives", g.Digest, want)
	}
	g, err = st.KeepCandidate(g)
	if err != nil {
		return nil, err
	}
	if _, err := f.d.Platform.Storage().Set(ctx, candidateKey, api.Values{"digest": g.Digest, "size": g.Size, "checkedAt": time.Now().UnixMilli(), "verified": verified}, nil); err != nil {
		return nil, err
	}
	return f.value(ctx)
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
	st, err := f.store()
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	c, err := f.candidate(ctx)
	if err != nil {
		return nil, err
	}
	if c == nil {
		return nil, fail(status.NotFound, "nothing is waiting to be accepted: check the source first")
	}
	if c.Digest != digest {
		return nil, fail(status.FailedPrecondition, "the candidate's digest is %s, not %s: it may have changed since you looked", c.Digest, digest)
	}
	g, err := st.Candidate(c.Digest)
	if err != nil {
		return nil, fail(status.NotFound, "the candidate is gone: check the source again")
	}
	origin := ""
	if s, _ := f.source(ctx); s != nil {
		origin = s.URL
	}
	if err := f.install(ctx, st, g, f.by(ctx, call), origin); err != nil {
		return nil, err
	}
	if _, err := f.d.Platform.Storage().Delete(ctx, candidateKey, nil); err != nil {
		return nil, err
	}
	return f.value(ctx)
}

// install unpacks a staged archive and switches the hub to it.
func (f *webFacet) install(ctx context.Context, st *webbuild.Store, g webbuild.Staged, by, origin string) error {
	v, err := st.Install(g, by, origin)
	if err != nil {
		return fail(status.InvalidArgument, "%v", err)
	}
	if err := st.Use(v.ID); err != nil {
		return err
	}
	f.d.Log.Info("the hub's web build was switched", "version", v.ID, "origin", origin, "by", by)
	return nil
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
	if err := f.install(ctx, st, g, f.by(ctx, call), "upload"); err != nil {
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

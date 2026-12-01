package hubserver

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"strings"

	"github.com/aiviarium/sparrow/go/web"
)

// Publisher is the name the hub gives its web modules' publisher in GET /sparrow/auth.
const Publisher = "Rookery"

// withPublisher adds the publisher of the hub's web modules to GET
// /sparrow/auth: the web root key rookery serve writes to keyFile. The web
// server still answers (origin checks and CORS included); this only adds
// "modules" to a successful answer. It reads the file on each request, so the
// key shows up once rookery serve has started, also when that is after the
// hub. Without sign-in (info nil) or without the key, the answer is as before.
func withPublisher(next http.Handler, info *web.AuthDiscovery, keyFile string) http.Handler {
	if info == nil || keyFile == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := ""
		if r.URL.Path == web.AuthPath && r.Method == http.MethodGet {
			key = readWebRoot(keyFile)
		}
		if key == "" {
			next.ServeHTTP(w, r)
			return
		}
		rec := &recorder{header: http.Header{}, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		var d web.AuthDiscovery
		if rec.status == http.StatusOK && json.Unmarshal(rec.body.Bytes(), &d) == nil {
			d.Modules = &web.ModulePublisher{Publisher: Publisher, Keys: []string{key}}
			if b, err := json.Marshal(&d); err == nil {
				rec.body.Reset()
				rec.body.Write(append(b, '\n'))
			}
		}
		for k, v := range rec.header {
			w.Header()[k] = v
		}
		w.Header().Del("Content-Length")
		w.WriteHeader(rec.status)
		_, _ = w.Write(rec.body.Bytes())
	})
}

// recorder keeps the web server's answer so withPublisher can add to it.
type recorder struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (r *recorder) Header() http.Header         { return r.header }
func (r *recorder) WriteHeader(code int)        { r.status = code }
func (r *recorder) Write(b []byte) (int, error) { return r.body.Write(b) }

// readWebRoot reads a hex Ed25519 public key, or "" when there is none.
func readWebRoot(file string) string {
	b, err := os.ReadFile(file)
	if err != nil {
		return ""
	}
	k := strings.ToLower(strings.TrimSpace(string(b)))
	if raw, err := hex.DecodeString(k); err != nil || len(raw) != 32 {
		return ""
	}
	return k
}

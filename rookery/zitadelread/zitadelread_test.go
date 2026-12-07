package zitadelread

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// zitadel is a made-up Zitadel: it signs in a machine user by the JWT
// bearer grant and answers the grants of one project, two to a page.
type zitadel struct {
	t      *testing.T
	srv    *httptest.Server
	pub    *rsa.PublicKey
	grants []map[string]any
	tokens int
}

func newZitadel(t *testing.T) (*zitadel, string) {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	z := &zitadel{t: t, pub: &priv.PublicKey}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth/v2/token", z.token)
	mux.HandleFunc("POST /management/v1/users/grants/_search", z.search)
	z.srv = httptest.NewTLSServer(mux)
	t.Cleanup(z.srv.Close)
	key, _ := json.Marshal(machineKey{KeyID: "k1", UserID: "manager-1",
		Key: string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(priv)}))})
	file := filepath.Join(t.TempDir(), "users-key.json")
	if err := os.WriteFile(file, key, 0o600); err != nil {
		t.Fatal(err)
	}
	return z, file
}

// token checks the assertion's signature, audience and subject.
func (z *zitadel) token(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	parts := strings.Split(r.PostForm.Get("assertion"), ".")
	if r.PostForm.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" || len(parts) != 3 {
		http.Error(w, "bad grant", http.StatusBadRequest)
		return
	}
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	claims, _ := base64.RawURLEncoding.DecodeString(parts[1])
	var c struct{ Iss, Sub, Aud string }
	_ = json.Unmarshal(claims, &c)
	if rsa.VerifyPKCS1v15(z.pub, crypto.SHA256, sum[:], sig) != nil || c.Iss != "manager-1" || c.Sub != "manager-1" || c.Aud != z.srv.URL {
		http.Error(w, "bad assertion", http.StatusUnauthorized)
		return
	}
	z.tokens++
	_, _ = w.Write([]byte(`{"access_token":"tok-1"}`))
}

func (z *zitadel) search(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer tok-1" || r.Header.Get("x-zitadel-orgid") != "org-1" {
		http.Error(w, "denied", http.StatusForbidden)
		return
	}
	var in struct {
		Query   struct{ Offset string }
		Queries []struct {
			ProjectIDQuery struct{ ProjectID string } `json:"projectIdQuery"`
		}
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	if len(in.Queries) != 1 || in.Queries[0].ProjectIDQuery.ProjectID != "project-1" {
		http.Error(w, "wrong project", http.StatusBadRequest)
		return
	}
	offset, _ := strconv.Atoi(in.Query.Offset)
	end := min(offset+2, len(z.grants))
	_ = json.NewEncoder(w).Encode(map[string]any{"details": map[string]any{"totalResult": strconv.Itoa(len(z.grants))}, "result": z.grants[offset:end]})
}

func (z *zitadel) config(keyFile string) Config {
	return Config{Issuer: z.srv.URL + "/", OrgID: "org-1", ProjectID: "project-1", KeyFile: keyFile, HTTP: z.srv.Client()}
}

func TestReadAccountsOfTheProject(t *testing.T) {
	z, keyFile := newZitadel(t)
	z.grants = []map[string]any{
		{"userId": "281", "userName": "ada", "preferredLoginName": "Ada@Example.test", "displayName": "Ada Example", "email": "ada@example.test",
			"userType": "TYPE_HUMAN", "state": "USER_GRANT_STATE_ACTIVE", "roleKeys": []string{"member", "admin"}},
		{"userId": "282", "userName": "bo", "firstName": "Bo", "lastName": "Example", "email": "bo@example.test",
			"userType": "TYPE_HUMAN", "state": "USER_GRANT_STATE_ACTIVE", "roleKeys": []string{"member", "ops"}},
		{"userId": "283", "userName": "ci-bot", "userType": "TYPE_MACHINE", "state": "USER_GRANT_STATE_ACTIVE", "roleKeys": []string{"admin"}},
		{"userId": "284", "userName": "cy", "email": "cy@example.test", "userType": "TYPE_HUMAN", "state": "USER_GRANT_STATE_INACTIVE", "roleKeys": []string{"member"}},
		{"userId": "285", "userName": "di", "email": "di@example.test", "userType": "TYPE_HUMAN", "state": "USER_GRANT_STATE_ACTIVE", "roleKeys": []string{"other"}},
	}
	got, err := Read(t.Context(), z.config(keyFile))
	if err != nil {
		t.Fatal(err)
	}
	want := []Account{
		{Subject: "281", Name: "Ada Example", Login: "Ada@Example.test", Email: "ada@example.test", Role: "admin"},
		{Subject: "282", Name: "Bo Example", Login: "bo", Email: "bo@example.test", Role: "ops"},
		{Subject: "285", Name: "di", Login: "di", Email: "di@example.test", Role: "member"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("accounts:\n got %+v\nwant %+v", got, want)
	}
	if z.tokens != 1 {
		t.Fatalf("signed in %d times, want once for all pages", z.tokens)
	}
}

func TestReadSaysWhatIsWrong(t *testing.T) {
	z, keyFile := newZitadel(t)
	bad := filepath.Join(t.TempDir(), "bad.json")
	_ = os.WriteFile(bad, []byte(`{"keyId":"k","userId":"u","key":"not pem"}`), 0o600)
	for name, c := range map[string]func(*Config){
		"no key file":    func(c *Config) { c.KeyFile = filepath.Join(t.TempDir(), "gone.json") },
		"not a key":      func(c *Config) { c.KeyFile = bad },
		"no project":     func(c *Config) { c.ProjectID = "" },
		"no issuer":      func(c *Config) { c.Issuer = "" },
		"wrong org":      func(c *Config) { c.OrgID = "org-2" },
		"unreachable":    func(c *Config) { c.Issuer = "https://127.0.0.1:1" },
		"wrong audience": func(c *Config) { c.Issuer = z.srv.URL + "/other" },
	} {
		cfg := z.config(keyFile)
		c(&cfg)
		if _, err := Read(t.Context(), cfg); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

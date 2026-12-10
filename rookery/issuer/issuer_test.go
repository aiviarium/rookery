package issuer

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/sparrow/go/client"
	"github.com/aiviarium/sparrow/go/names"
	"github.com/aiviarium/sparrow/go/web"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/platform/seal"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/store/storetest"
)

const issuerID = "login.example.test"

// site is a built-in issuer on Rookery's own state, behind a TLS server
// that a made-up name reaches, and a browser of a person.
type site struct {
	t    *testing.T
	ctx  context.Context
	iss  *Issuer
	base string
	http *http.Client
}

func newSite(t *testing.T, mod ...func(*Options)) *site {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	st := storetest.New(t)
	key, err := seal.ParseKey(seal.Generate())
	if err != nil {
		t.Fatal(err)
	}
	s := &site{t: t, ctx: ctx}
	h := http.NotFoundHandler()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h.ServeHTTP(w, r) }))
	t.Cleanup(srv.Close)
	s.base = "https://example.com:" + srv.URL[strings.LastIndex(srv.URL, ":")+1:]
	tr := srv.Client().Transport.(*http.Transport).Clone()
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if strings.HasPrefix(addr, "example.com:") {
			addr = srv.Listener.Addr().String()
		}
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
	s.http = &http.Client{Transport: tr}
	o := Options{Storage: st.Signin(), Key: key, Audit: st.Audit(), Issuer: s.base, IssuerID: issuerID,
		TrustedProxies: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}}
	for _, m := range mod {
		m(&o)
	}
	s.iss, err = New(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	h = s.iss.Handler()
	return s
}

var csrfField = regexp.MustCompile(`name="csrf" value="([^"]+)"`)

// browser is a person's browser, with cookies and a client address.
type browser struct {
	s *site
	c *http.Client
}

func (s *site) browser() *browser {
	jar, _ := cookiejar.New(nil)
	c := *s.http
	c.Jar = jar
	return &browser{s: s, c: &c}
}

func (b *browser) do(req *http.Request) (*http.Response, string) {
	b.s.t.Helper()
	req.Header.Set("X-Forwarded-For", "10.0.0.7")
	res, err := b.c.Do(req)
	if err != nil {
		b.s.t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	return res, string(body)
}

func (b *browser) get(path string) (*http.Response, string) {
	if !strings.HasPrefix(path, "http") {
		path = b.s.base + path
	}
	req, _ := http.NewRequestWithContext(b.s.ctx, "GET", path, nil)
	return b.do(req)
}

func (b *browser) post(path, page string, form url.Values) (*http.Response, string) {
	b.s.t.Helper()
	if m := csrfField.FindStringSubmatch(page); m != nil {
		form.Set("csrf", m[1])
	}
	req, _ := http.NewRequestWithContext(b.s.ctx, "POST", b.s.base+path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	return b.do(req)
}

// redeem opens an invite link and makes the account.
func (b *browser) redeem(link, name, password string) (*http.Response, string) {
	b.s.t.Helper()
	path, token, _ := strings.Cut(link, "#")
	_, page := b.get(path)
	res, page := b.post("/invite/open", page, url.Values{"token": {token}})
	if res.StatusCode != 200 {
		return res, page
	}
	return b.post("/invite", page, url.Values{"token": {token}, "name": {name}, "password": {password}, "password2": {password}})
}

// hubLogin signs a person in from a client, with code and PKCE, and has
// the hub's authenticator take the token: the login it answers.
func (s *site) hubLogin(b *browser) *web.Login {
	s.t.Helper()
	errs := make(chan error, 1)
	c := &client.OIDC{Issuer: s.base, ClientID: ClientID, HTTP: s.http, Out: io.Discard,
		OpenBrowser: func(u string) error {
			go func() {
				res, body := b.get(u)
				if res.StatusCode != 200 || !strings.Contains(body, "Signed in") {
					errs <- errors.New("the sign-in did not reach the client: " + body)
					return
				}
				errs <- nil
			}()
			return nil
		}}
	tok, err := c.AuthCode(s.ctx)
	if err != nil {
		s.t.Fatal(err)
	}
	if err := <-errs; err != nil {
		s.t.Fatal(err)
	}
	hub, err := web.NewOIDCAuthenticator(web.OIDCOptions{Issuer: s.base, ClientID: ClientID, IssuerID: issuerID, HTTPClient: s.http})
	if err != nil {
		s.t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "/sparrow/ws", nil)
	r.Header.Set("Authorization", "Bearer "+tok.AccessToken)
	l, err := hub.Authenticate(r)
	if err != nil {
		s.t.Fatalf("the hub refuses the token: %v", err)
	}
	return l
}

// A fresh install has no identity containers: the first administrator's
// invite is a file that serve keeps, a person redeems it, signs in from a
// client with code and PKCE, and the hub's authenticator takes the token
// as a person of the issuer in its admin and member groups. Once the
// administrator is active the file holds no link.
func TestFirstAdministratorSignsIn(t *testing.T) {
	s := newSite(t, func(o *Options) { o.AdminEmail = "ada@example.test" })
	file := filepath.Join(t.TempDir(), "first-admin-link.json")

	done, err := s.iss.keepFirstAdmin(s.ctx, file)
	if err != nil || done {
		t.Fatalf("the first look: done %v, err %v", done, err)
	}
	link, err := config.ReadAdminLink(file)
	if err != nil || link.URL == "" || !link.Expires.After(time.Now()) {
		t.Fatalf("the link: %+v, %v", link, err)
	}
	if fi, err := os.Stat(file); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("the file: %v, %v", fi, err)
	}
	// Looking again keeps the same link rather than making one per look.
	if _, err := s.iss.keepFirstAdmin(s.ctx, file); err != nil {
		t.Fatal(err)
	}
	if again, _ := config.ReadAdminLink(file); again.URL != link.URL {
		t.Fatal("a new invite replaced one that had not ended")
	}

	b := s.browser()
	if res, body := b.redeem(link.URL, "Ada Example", "correct horse battery"); res.StatusCode != 200 {
		t.Fatalf("redeeming: %d %s", res.StatusCode, body)
	}

	// The install's administrator e-mail address signs in as the login does.
	b2 := s.browser()
	_, page := b2.get("/device")
	if _, body := b2.post("/login", page, url.Values{"next": {"/device"}, "login": {"ada@example.test"}, "password": {"correct horse battery"}}); !strings.Contains(body, "Signed in") {
		t.Fatalf("signing in with the e-mail address: %s", body)
	}

	l := s.hubLogin(b)
	if !strings.HasPrefix(l.Principal, "user:") || !strings.HasSuffix(l.Principal, "@"+issuerID) ||
		!slices.Equal(l.Groups, []string{names.IssuerGroup(issuerID, "admin"), names.IssuerGroup(issuerID, "member")}) {
		t.Fatalf("the hub's login: %+v", l)
	}

	// The account is one the accounts facet lists and maps to its principal.
	as, _, err := s.iss.Accounts(s.ctx, 10, "")
	if err != nil || len(as) != 1 || as[0].Role != "admin" || as[0].State != rk.AccountActive || as[0].Name != "Ada Example" {
		t.Fatalf("the accounts: %+v, %v", as, err)
	}
	if sub, err := s.iss.Own(l.Principal); err != nil || sub != as[0].Subject {
		t.Fatalf("Own(%s) = %q, %v; want %q", l.Principal, sub, err, as[0].Subject)
	}

	// An administrator is active, so the file holds no link and the loop ends.
	done, err = s.iss.keepFirstAdmin(s.ctx, file)
	if err != nil || !done {
		t.Fatalf("after sign-in: done %v, err %v", done, err)
	}
	if after, err := config.ReadAdminLink(file); err != nil || after.URL != "" {
		t.Fatalf("the link after sign-in: %+v, %v", after, err)
	}
	if _, err := s.iss.FirstAdmin(s.ctx); !errors.Is(err, rk.ErrPrecondition) {
		t.Fatalf("a second first administrator: %v", err)
	}
}

// An account imported from the stack of an earlier release keeps its
// subject: its link sets its first credential, the hub then sees the same
// principal as before (the subject under the issuer's ID), with the groups
// of its role, and the facet manages it by that subject. Importing it again
// is answered with ErrImported, and a login another account has with
// rk.ErrExists.
func TestImportKeepsTheSubject(t *testing.T) {
	s := newSite(t)
	const sub = "281474976710656"
	in := Imported{Subject: sub, Name: "Ada Example", Login: "Ada@Example.test", Email: "ada@example.test", Role: "ops"}
	link, err := s.iss.Import(s.ctx, in, "user:test")
	if err != nil || link.URL == "" || !link.Expires.After(time.Now()) {
		t.Fatalf("import: %+v, %v", link, err)
	}
	// Until the person redeems it the account is not active and has no way in.
	as, _, err := s.iss.Accounts(s.ctx, 10, "")
	if err != nil || len(as) != 1 || as[0].Subject != sub || as[0].State == rk.AccountActive || as[0].Role != "ops" || as[0].Login != "ada@example.test" {
		t.Fatalf("the accounts: %+v, %v", as, err)
	}

	if _, err := s.iss.Import(s.ctx, in, "user:test"); !errors.Is(err, ErrImported) {
		t.Fatalf("a second import: %v", err)
	}
	other := Imported{Subject: "281474976710657", Name: "Other", Login: "ada@example.test", Role: "member"}
	if _, err := s.iss.Import(s.ctx, other, "user:test"); !errors.Is(err, rk.ErrExists) {
		t.Fatalf("a login that is taken: %v", err)
	}

	b := s.browser()
	if res, body := b.redeem(link.URL, "Ada Example", "correct horse battery"); res.StatusCode != 200 {
		t.Fatalf("redeeming: %d %s", res.StatusCode, body)
	}
	l := s.hubLogin(b)
	want := names.PersonPrincipal(issuerID, sub)
	groups := []string{names.IssuerGroup(issuerID, "member"), names.IssuerGroup(issuerID, "ops")}
	slices.Sort(l.Groups)
	if l.Principal != want || !slices.Equal(l.Groups, groups) {
		t.Fatalf("the hub's login: %+v; want %s in %v", l, want, groups)
	}
	if got, err := s.iss.Own(want); err != nil || got != sub {
		t.Fatalf("Own(%s) = %q, %v", want, got, err)
	}
	if a, err := s.iss.SetRole(s.ctx, sub, "admin"); err != nil || a.Subject != sub || a.Role != "admin" {
		t.Fatalf("set role: %+v, %v", a, err)
	}
	if a, err := s.iss.SetActive(s.ctx, sub, false); !errors.Is(err, rk.ErrPrecondition) {
		t.Fatalf("deactivating the only administrator: %+v, %v", a, err)
	}
	// An import that came after the first account is no "first administrator".
	if _, err := s.iss.FirstAdmin(s.ctx); !errors.Is(err, rk.ErrPrecondition) {
		t.Fatalf("a first administrator beside an active one: %v", err)
	}
}

// The operator role is declared: an account in it is one of the ops and
// member groups, and the facet lists its role.
func TestOperatorRole(t *testing.T) {
	s := newSite(t)
	in, err := s.iss.Invite(s.ctx, rk.Invite{Email: "ops@example.test", Name: "Op Example", Role: "ops", By: "user:test"})
	if err != nil {
		t.Fatal(err)
	}
	b := s.browser()
	if res, body := b.redeem(in.Link.URL, "Op Example", "another long passphrase"); res.StatusCode != 200 {
		t.Fatalf("redeeming: %d %s", res.StatusCode, body)
	}
	l := s.hubLogin(b)
	slices.Sort(l.Groups)
	if want := []string{names.IssuerGroup(issuerID, "member"), names.IssuerGroup(issuerID, "ops")}; !slices.Equal(l.Groups, want) {
		t.Fatalf("groups %v; want %v", l.Groups, want)
	}
	if a, err := s.iss.SetRole(s.ctx, in.Account.Subject, "ops"); err != nil || a.Role != "ops" {
		t.Fatalf("set role: %+v, %v", a, err)
	}
	if _, err := s.iss.SetRole(s.ctx, in.Account.Subject, "root"); !errors.Is(err, rk.ErrInvalid) {
		t.Fatalf("a role that is not declared: %v", err)
	}
}

// The server makes the first administrator's invite once, and does not
// make another when it ends: the operator asks for it on the local socket,
// which ends the one before.
func TestFirstAdministratorInviteIsNotRemadeWhenItEnds(t *testing.T) {
	s := newSite(t)
	file := filepath.Join(t.TempDir(), "first-admin-link.json")
	if done, err := s.iss.keepFirstAdmin(s.ctx, file); err != nil || done {
		t.Fatalf("the first look: done %v, err %v", done, err)
	}
	old, err := config.ReadAdminLink(file)
	if err != nil || old.URL == "" {
		t.Fatalf("the link: %+v, %v", old, err)
	}
	// It ends unredeemed: the file is cleared and nothing replaces it.
	if err := config.Write(file, config.AdminLink{URL: old.URL, Expires: time.Now().Add(-time.Minute)}, 0o600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if done, err := s.iss.keepFirstAdmin(s.ctx, file); err != nil || !done {
			t.Fatalf("after it ended: done %v, err %v", done, err)
		}
		if l, err := config.ReadAdminLink(file); err != nil || l.URL != "" {
			t.Fatalf("the file after it ended: %+v, %v", l, err)
		}
	}
	fresh, err := s.iss.FirstAdmin(s.ctx)
	if err != nil || fresh.URL == "" || fresh.URL == old.URL {
		t.Fatalf("the invite the operator asks for: %+v, %v", fresh, err)
	}
	if res, _ := s.browser().redeem(old.URL, "Ada Example", "correct horse battery"); res.StatusCode == 200 {
		t.Fatal("the earlier invite still works")
	}
	if res, body := s.browser().redeem(fresh.URL, "Ada Example", "correct horse battery"); res.StatusCode != 200 {
		t.Fatalf("redeeming the new invite: %d %s", res.StatusCode, body)
	}
	if _, err := s.iss.FirstAdmin(s.ctx); !errors.Is(err, rk.ErrPrecondition) {
		t.Fatalf("asking with an administrator active: %v", err)
	}
}

// Passwords are on unless the operator turns them off: with NoPasswords an
// invite's page takes no password and a person cannot set one.
func TestNoPasswordsTurnsPasswordsOff(t *testing.T) {
	on, off := newSite(t), newSite(t, func(o *Options) { o.NoPasswords = true })
	for name, c := range map[string]struct {
		s    *site
		want int
	}{"on": {on, 200}, "off": {off, 0}} {
		link, err := c.s.iss.FirstAdmin(c.s.ctx)
		if err != nil {
			t.Fatal(err)
		}
		res, body := c.s.browser().redeem(link.URL, "Ada Example", "correct horse battery")
		if (res.StatusCode == 200) != (c.want == 200) {
			t.Fatalf("passwords %s: redeeming with one answered %d %.200s", name, res.StatusCode, body)
		}
	}
}

// member makes an active account with a password.
func (s *site) member(name, email string) rk.Account {
	s.t.Helper()
	in, err := s.iss.Invite(s.ctx, rk.Invite{Email: email, Name: name, Role: "member", By: "user:test"})
	if err != nil || in.Link.URL == "" {
		s.t.Fatalf("invite: %+v, %v", in, err)
	}
	if res, body := s.browser().redeem(in.Link.URL, name, "another long passphrase"); res.StatusCode != 200 {
		s.t.Fatalf("redeeming: %d %s", res.StatusCode, body)
	}
	return in.Account
}

// Roles, the active state and removal go through the accounts the facet
// manages, and the last administrator stays one and stays active.
func TestManageAccounts(t *testing.T) {
	s := newSite(t)
	bo, cy := s.member("Bo Example", "bo@example.test"), s.member("Cy Example", "cy@example.test")
	if a, err := s.iss.SetRole(s.ctx, bo.Subject, "admin"); err != nil || a.Role != "admin" {
		t.Fatalf("set role: %+v, %v", a, err)
	}
	if _, err := s.iss.SetRole(s.ctx, bo.Subject, "member"); !errors.Is(err, rk.ErrPrecondition) {
		t.Fatalf("demoting the last administrator: %v", err)
	}
	if _, err := s.iss.SetActive(s.ctx, bo.Subject, false); !errors.Is(err, rk.ErrPrecondition) {
		t.Fatalf("deactivating the last administrator: %v", err)
	}
	a, err := s.iss.SetActive(s.ctx, cy.Subject, false)
	if err != nil || a.State != rk.AccountInactive {
		t.Fatalf("deactivate: %+v, %v", a, err)
	}
	if a, err = s.iss.SetActive(s.ctx, cy.Subject, true); err != nil || a.State != rk.AccountActive {
		t.Fatalf("reactivate: %+v, %v", a, err)
	}
	if err := s.iss.Remove(s.ctx, cy.Subject); err != nil {
		t.Fatal(err)
	}
	if as, _, err := s.iss.Accounts(s.ctx, 10, ""); err != nil || len(as) != 1 || as[0].Subject != bo.Subject {
		t.Fatalf("the accounts after removal: %+v, %v", as, err)
	}
	if _, err := s.iss.SetRole(s.ctx, "not-a-subject", "admin"); !errors.Is(err, rk.ErrNotFound) {
		t.Fatalf("a subject that is none: %v", err)
	}
}

// Serve waits for the certificate that Let's Encrypt has not issued yet
// and then answers over HTTPS.
func TestServeWaitsForItsCertificate(t *testing.T) {
	s := newSite(t)
	s.iss.certWait = 5 * time.Millisecond
	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "issuer.pem"), filepath.Join(dir, "issuer.key")

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(s.ctx)
	stopped := make(chan error, 1)
	go func() { stopped <- s.iss.serveOn(ctx, []net.Listener{ln}, certFile, keyFile) }()

	cert := selfSigned(t, certFile, keyFile)
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	c := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "example.com"}}}
	var res *http.Response
	deadline := time.Now().Add(20 * time.Second)
	for {
		req, _ := http.NewRequestWithContext(s.ctx, "GET", "https://"+ln.Addr().String()+"/.well-known/openid-configuration", nil)
		res, err = c.Do(req)
		if err == nil || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Issuer string `json:"issuer"`
	}
	err = json.NewDecoder(res.Body).Decode(&doc)
	_ = res.Body.Close()
	if err != nil || doc.Issuer != s.base {
		t.Fatalf("the discovery document: %+v, %v", doc, err)
	}
	cancel()
	if err := <-stopped; err != nil {
		t.Fatalf("serve: %v", err)
	}
}

// A taken address is an error at once, not after the wait for a
// certificate.
func TestServeFailsOnATakenAddress(t *testing.T) {
	s := newSite(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	err = s.iss.Serve(s.ctx, []string{ln.Addr().String()}, "none.pem", "none.key")
	if err == nil || !strings.Contains(err.Error(), ln.Addr().String()) {
		t.Fatalf("serve on a taken address: %v", err)
	}
}

// selfSigned writes a certificate for example.com and its key.
func selfSigned(t *testing.T, certFile, keyFile string) *x509.Certificate {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: "example.com"}, DNSNames: []string{"example.com"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	kd, err := x509.MarshalECPrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	// The key first: the certificate is what the issuer looks for.
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kd}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

package main

// Checks Sparrow's web.OIDCAuthenticator against the tokens real Zitadel
// hands out: a person's JWT and opaque access tokens from PKCE sign-in,
// a service account's personal access token, and its client credentials
// token.

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/web"
)

type checker struct {
	hc       *http.Client
	st       *state
	dir      string
	failures int
}

func (c *checker) auth(audience string, introspect bool, mods ...func(*web.OIDCOptions)) *web.OIDCAuthenticator {
	o := web.OIDCOptions{Issuer: issuer, ClientID: c.st.CLIClientID, Audience: audience, HTTPClient: c.hc}
	for _, m := range mods {
		m(&o)
	}
	if introspect {
		o.IntrospectionURL = issuer + "/oauth/v2/introspect"
		o.IntrospectionClientID, o.IntrospectionClientSecret = c.st.HubClientID, c.st.HubSecret
	}
	a, err := web.NewOIDCAuthenticator(o)
	if err != nil {
		panic(err)
	}
	return a
}

func authenticate(a *web.OIDCAuthenticator, tok string) (*web.Login, time.Duration, error) {
	r, _ := http.NewRequest("POST", "https://hub.mesh.internal/sparrow/connect", nil)
	r.Header.Set("Authorization", "Bearer "+tok)
	t := time.Now()
	l, err := a.Authenticate(r)
	return l, time.Since(t), err
}

// expect checks one case: want is the principal and groups, or nil when
// the token must be refused.
func (c *checker) expect(name string, a *web.OIDCAuthenticator, tok, principal string, groups []string) {
	l, d, err := authenticate(a, tok)
	switch {
	case principal == "" && err != nil:
		fmt.Printf("ok    %-58s refused (%v) %s\n", name, err, d.Round(time.Microsecond))
	case principal == "":
		c.failures++
		fmt.Printf("FAIL  %-58s accepted as %s %v, want refused\n", name, l.Principal, l.Groups)
	case err != nil:
		c.failures++
		fmt.Printf("FAIL  %-58s refused (%v), want %s %v\n", name, err, principal, groups)
	case l.Principal != principal || !reflect.DeepEqual(l.Groups, groups):
		c.failures++
		fmt.Printf("FAIL  %-58s got %s %v, want %s %v\n", name, l.Principal, l.Groups, principal, groups)
	default:
		fmt.Printf("ok    %-58s %s %v until %s, %s\n", name, l.Principal, l.Groups, l.Expires.Format(time.TimeOnly), d.Round(time.Microsecond))
	}
}

func jwtClaims(tok string) map[string]any {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return nil
	}
	b, _ := base64.RawURLEncoding.DecodeString(parts[1])
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return m
}

func jwtHeader(tok string) map[string]any {
	b, _ := base64.RawURLEncoding.DecodeString(strings.Split(tok, ".")[0])
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return m
}

func (c *checker) dump(name string, v any) {
	b, _ := json.MarshalIndent(v, "", "  ")
	_ = os.WriteFile(filepath.Join(c.dir, name+".json"), b, 0o600)
}

func (c *checker) introspectRaw(tok string) map[string]any {
	var m map[string]any
	if err := postForm(c.hc, issuer+"/oauth/v2/introspect", url.Values{"token": {tok}}, c.st.HubClientID, c.st.HubSecret, &m); err != nil {
		fmt.Println("introspect:", err)
	}
	return m
}

func runCheck(hc *http.Client, st *state, dir, certDir string) error {
	c := &checker{hc: hc, st: st, dir: dir}
	alice, bob := st.Users["alice"], st.Users["bob"]
	// The scopes Sparrow's desktop app and web client ask for by default.
	scopes := "openid profile email offline_access"

	fmt.Println("signing in alice through the login pages (rookery-cli, JWT access token)")
	ta, d1, err := browserSignIn(hc, certDir, st.CLIClientID, alice, scopes)
	if err != nil {
		return err
	}
	fmt.Printf("  signed in in %s, expires_in %d s, refresh token: %v\n", d1.Round(time.Millisecond), ta.ExpiresIn, ta.RefreshToken != "")
	c.dump("alice-jwt-access-claims", jwtClaims(ta.AccessToken))
	c.dump("alice-id-claims", jwtClaims(ta.IDToken))
	c.dump("jwt-headers", map[string]any{"access": jwtHeader(ta.AccessToken), "id": jwtHeader(ta.IDToken)})

	fmt.Println("signing in alice (spike-opaque, opaque access token)")
	to, d2, err := browserSignIn(hc, certDir, st.OpaqueClientID, alice, scopes)
	if err != nil {
		return err
	}
	fmt.Printf("  signed in in %s, token is %d bytes with %d dots\n", d2.Round(time.Millisecond), len(to.AccessToken), strings.Count(to.AccessToken, "."))
	c.dump("alice-opaque-introspection", c.introspectRaw(to.AccessToken))

	fmt.Println("signing in bob (rookery-cli)")
	tb, _, err := browserSignIn(hc, certDir, st.CLIClientID, bob, scopes)
	if err != nil {
		return err
	}

	fmt.Println("signing in bob through an app of another project, asking for the Rookery project as audience")
	tx, _, err := browserSignIn(hc, certDir, st.ElsewhereClientID, bob,
		"openid profile urn:zitadel:iam:org:projects:roles urn:zitadel:iam:org:project:id:"+st.ProjectID+":aud")
	if err != nil {
		return err
	}
	c.dump("bob-elsewhere-access-claims", jwtClaims(tx.AccessToken))

	// The service account: its PAT, and a client credentials token whose
	// audience is the Rookery project.
	c.dump("pat-introspection", c.introspectRaw(st.ServicePAT))
	var cc tokens
	if err := postForm(hc, issuer+"/oauth/v2/token", url.Values{"grant_type": {"client_credentials"},
		"scope": {"openid urn:zitadel:iam:org:project:id:" + st.ProjectID + ":aud urn:zitadel:iam:org:projects:roles"}},
		st.ServiceClientID, st.ServiceCS, &cc); err != nil {
		return err
	}
	c.dump("cc-introspection", c.introspectRaw(cc.AccessToken))

	ua, ub, us := "user:"+alice.ID, "user:"+bob.ID, "user:"+st.ServiceUserID
	ga, gb, gs := []string{"group:member", "group:ops"}, []string{"group:member"}, []string{"group:ops"}

	fmt.Println("\nweb.OIDCAuthenticator:")
	jwtOnly := c.auth("", false)
	c.expect("JWT access token, audience = PKCE client id", jwtOnly, ta.AccessToken, ua, ga)
	c.expect("JWT access token of bob", jwtOnly, tb.AccessToken, ub, gb)
	c.expect("ID token used as a bearer token", jwtOnly, ta.IDToken, "", nil)
	tampered := ta.AccessToken[:len(ta.AccessToken)-6] + "AAAAAA"
	c.expect("JWT with a damaged signature", jwtOnly, tampered, "", nil)
	c.expect("opaque token, no introspection configured", jwtOnly, to.AccessToken, "", nil)

	projAud := c.auth(st.ProjectID, true)
	c.expect("JWT access token, audience = project id", projAud, ta.AccessToken, ua, ga)
	c.expect("opaque access token, introspection, audience = project id", projAud, to.AccessToken, ua, ga)
	c.expect("service account PAT, introspection, audience = project id", projAud, st.ServicePAT, us, gs)
	c.expect("client credentials token, introspection, aud = project id", projAud, cc.AccessToken, us, gs)
	c.expect("JWT with a damaged signature, introspection on", projAud, tampered, "", nil)
	c.expect("random opaque string, introspection on", projAud, "not-a-token", "", nil)

	cliAud := c.auth("", true)
	c.expect("opaque access token, introspection, audience = client id", cliAud, to.AccessToken, ua, ga)
	// A PAT's audience is the project (and the introspecting app), never a
	// PKCE client: the hub needs the project ID as its audience.
	c.expect("service account PAT, introspection, audience = client id", cliAud, st.ServicePAT, "", nil)

	c.expect("bob via another project's app, aud = Rookery project", projAud, tx.AccessToken, ub, gb)
	// Without the action's claim: only Zitadel's own role claims.
	rolesOnly := c.auth(st.ProjectID, true, func(o *web.OIDCOptions) { o.GroupsClaim = "no-such-claim" })
	// That token carries only the other project's role claim, so without
	// the action's claim bob has no groups here (and must not get ops).
	c.expect("same, Zitadel role claims only", rolesOnly, tx.AccessToken, ub, []string{})
	c.expect("alice's JWT, Zitadel role claims only", rolesOnly, ta.AccessToken, ua, ga)
	c.expect("service account PAT, Zitadel role claims only", rolesOnly, st.ServicePAT, us, gs)

	other := c.auth(st.OtherProjectID, true)
	c.expect("JWT access token, audience = another project", other, ta.AccessToken, "", nil)
	c.expect("opaque token, audience = another project", other, to.AccessToken, "", nil)

	// The refresh: the CLI and the desktop app renew the access token and
	// send AuthRefresh with a ticket from the new one, which the hub
	// accepts only for the same login session.
	before := map[string]string{}
	for name, k := range map[string]struct {
		a   *web.OIDCAuthenticator
		tok string
	}{"JWT": {jwtOnly, ta.AccessToken}, "opaque": {projAud, to.AccessToken}} {
		l, _, err := authenticate(k.a, k.tok)
		if err != nil {
			return err
		}
		before[name] = l.Session
	}
	var tr tokens
	if err := postForm(hc, issuer+"/oauth/v2/token", url.Values{"grant_type": {"refresh_token"},
		"refresh_token": {ta.RefreshToken}, "client_id": {st.CLIClientID}}, "", "", &tr); err != nil {
		return err
	}
	c.dump("alice-refreshed-access-claims", jwtClaims(tr.AccessToken))
	var tor tokens
	if err := postForm(hc, issuer+"/oauth/v2/token", url.Values{"grant_type": {"refresh_token"},
		"refresh_token": {to.RefreshToken}, "client_id": {st.OpaqueClientID}}, "", "", &tor); err != nil {
		return err
	}

	for _, r := range []struct {
		name string
		a    *web.OIDCAuthenticator
		tok  string
	}{{"JWT", jwtOnly, tr.AccessToken}, {"opaque", projAud, tor.AccessToken}} {
		name := "refreshed " + r.name + " access token keeps the login session"
		l, _, err := authenticate(r.a, r.tok)
		switch {
		case err != nil:
			c.failures++
			fmt.Printf("FAIL  %-58s %v\n", name, err)
		case l.Session != before[r.name]:
			c.failures++
			fmt.Printf("FAIL  %-58s login session %s, then %s\n", name, before[r.name], l.Session)
		default:
			fmt.Printf("ok    %-58s %s\n", name, l.Session)
		}
	}
	// Zitadel ends the old access token at the refresh: introspection
	// says inactive (a JWT stays valid where it is checked locally).
	c.expect("opaque access token after its refresh", projAud, to.AccessToken, "", nil)
	c.expect("JWT access token after its refresh (checked locally)", jwtOnly, ta.AccessToken, ua, ga)

	// Latency, warm: local JWT checks and introspection round trips.
	for _, k := range []struct {
		name string
		a    *web.OIDCAuthenticator
		tok  string
	}{{"JWT (local, JWKS cached)", jwtOnly, ta.AccessToken}, {"opaque (introspection)", projAud, tor.AccessToken}, {"PAT (introspection)", projAud, st.ServicePAT}} {
		var total time.Duration
		const n = 50
		for i := 0; i < n; i++ {
			_, d, _ := authenticate(k.a, k.tok)
			total += d
		}
		fmt.Printf("latency %-28s %8s per check (mean of %d)\n", k.name, (total / n).Round(time.Microsecond), n)
	}

	if c.failures > 0 {
		return fmt.Errorf("%d check(s) failed", c.failures)
	}
	fmt.Println("all checks passed")
	return nil
}

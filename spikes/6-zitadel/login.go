package main

// Signs a test user in through Zitadel's real login pages, as a person does
// in the CLI's or the desktop app's PKCE flow (RFC 8252: the system browser
// and a loopback redirect). Headless Chrome, driven with chromedp, stands in
// for the person, as Playwright does in crow's oidc-check/check.py.

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/chromedp/chromedp"
)

type tokens struct {
	AccessToken  string `json:"access_token"`
	IDToken      string `json:"id_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
}

func spkiPin(certFile string) (string, error) {
	b, err := os.ReadFile(certFile)
	if err != nil {
		return "", err
	}
	blk, _ := pem.Decode(b)
	if blk == nil {
		return "", errors.New("no PEM")
	}
	c, err := x509.ParseCertificate(blk.Bytes)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(c.RawSubjectPublicKeyInfo)
	return base64.StdEncoding.EncodeToString(sum[:]), nil
}

func chromePath() string {
	if p := os.Getenv("CHROME"); p != "" {
		return p
	}
	return "google-chrome"
}

// browserSignIn returns the tokens of user u for the PKCE client clientID.
func browserSignIn(hc *http.Client, certDir, clientID string, u testUser, scopes string) (*tokens, time.Duration, error) {
	start := time.Now()
	verifier := randHex(32)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	stateParam := randHex(8)

	// The loopback redirect: the CLI listens here for the code.
	codeCh := make(chan url.Values, 1)
	ln, err := net.Listen("tcp", "127.0.0.1:47999")
	if err != nil {
		return nil, 0, err
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/callback" {
			select {
			case codeCh <- r.URL.Query():
			default:
			}
			fmt.Fprintln(w, "signed in, you can close this window")
		}
	})}
	go srv.Serve(ln)
	defer srv.Close()

	auth := issuer + "/oauth/v2/authorize?" + url.Values{
		"client_id": {clientID}, "redirect_uri": {redirectURI}, "response_type": {"code"},
		"scope": {scopes}, "state": {stateParam}, "code_challenge": {challenge}, "code_challenge_method": {"S256"},
	}.Encode()

	pin, err := spkiPin(certDir + "/id.mesh.internal.pem")
	if err != nil {
		return nil, 0, err
	}
	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.ExecPath(chromePath()),
		// The browser trusts the leaf by its SPKI pin, the closest a
		// throwaway profile gets to the CA in the user's trust store.
		chromedp.Flag("ignore-certificate-errors-spki-list", pin),
	)
	if a := os.Getenv("RK6_ADDR"); a != "" {
		opts = append(opts, chromedp.Flag("host-resolver-rules", "MAP id.mesh.internal:443 "+a))
	}
	actx, cancelA := chromedp.NewExecAllocator(context.Background(), opts...)
	defer cancelA()
	ctx, cancel := chromedp.NewContext(actx)
	defer cancel()
	ctx, cancelT := context.WithTimeout(ctx, 90*time.Second)
	defer cancelT()

	submit := chromedp.CSS(`button[data-testid="submit-button"]`)
	isEnabled := chromedp.Evaluate[bool](`(function(){var b=document.querySelector('button[data-testid="submit-button"]');return !!b && !b.disabled})()`)
	waitEnabled := chromedp.Func(func(ctx context.Context, t *chromedp.Target) error {
		for {
			ok, err := isEnabled(ctx, t)
			if err != nil {
				return err
			}
			if ok {
				return nil
			}
			time.Sleep(100 * time.Millisecond)
		}
	})
	step := func(field chromedp.CSS, value string, then chromedp.CSS) error {
		var last error
		for attempt := 0; attempt < 3; attempt++ {
			fctx, fc := context.WithTimeout(ctx, 20*time.Second)
			err := chromedp.Do(fctx, chromedp.WaitVisible(field))
			fc()
			if err != nil {
				last = err
				continue
			}
			acts := []chromedp.Action[chromedp.Void]{chromedp.Sleep(300 * time.Millisecond)} // the Next.js page hydrates
			if value != "" {
				acts = append(acts, chromedp.SendKeys(field, value))
			}
			err = chromedp.Do(ctx, append(acts, waitEnabled, chromedp.Click(submit))...)
			if err != nil {
				return err
			}
			if then == "" {
				return nil
			}
			wctx, c := context.WithTimeout(ctx, 15*time.Second)
			last = chromedp.Do(wctx, chromedp.WaitVisible(then))
			c()
			if last == nil {
				return nil
			}
		}
		return last
	}
	// A fresh Chrome sometimes fails its first load with
	// ERR_CERT_VERIFIER_CHANGED while its verifier starts: load again.
	for attempt := 0; ; attempt++ {
		err := chromedp.Do(ctx, chromedp.Navigate(auth))
		if err == nil {
			break
		}
		if attempt == 2 || !strings.Contains(err.Error(), "ERR_CERT_VERIFIER_CHANGED") {
			return nil, 0, fmt.Errorf("open %s: %w", auth, err)
		}
		time.Sleep(500 * time.Millisecond)
	}
	if err := step(`input[name="loginName"]`, u.LoginName, `input[type="password"]`); err != nil {
		loc, _ := chromedp.Run(ctx, chromedp.Location())
		html, _ := chromedp.Run(ctx, chromedp.Evaluate[string](`document.body ? document.body.innerText.slice(0, 400) : ""`))
		return nil, 0, fmt.Errorf("login name page (at %s, showing %q): %w", loc, html, err)
	}
	if err := step(`input[type="password"]`, u.Password, ""); err != nil {
		return nil, 0, fmt.Errorf("password page: %w", err)
	}
	pwAt := time.Now()
	var q url.Values
	deadline := time.After(30 * time.Second)
wait:
	for {
		select {
		case q = <-codeCh:
			break wait
		case <-deadline:
			loc, _ := chromedp.Run(ctx, chromedp.Location())
			return nil, 0, fmt.Errorf("no callback; the browser stopped at %s", loc)
		case <-time.After(300 * time.Millisecond):
			// A click on the password page that the page lost before it
			// hydrated: submit it again.
			if loc, _ := chromedp.Run(ctx, chromedp.Location()); strings.Contains(loc, "/login/password") && time.Since(pwAt) > 5*time.Second {
				pwAt = time.Now()
				_ = step(`input[type="password"]`, "", "")
				continue
			}
			// An optional step such as setting up a second factor.
			_, _ = chromedp.Run(ctx, chromedp.Evaluate[bool](`(function(){var b=[...document.querySelectorAll('button')].find(b=>b.textContent.trim()==='Skip');if(b){b.click();return true}return false})()`))
		}
	}
	if e := q.Get("error"); e != "" {
		return nil, 0, fmt.Errorf("provider error %s: %s", e, q.Get("error_description"))
	}
	if q.Get("state") != stateParam {
		return nil, 0, errors.New("state does not match")
	}
	var t tokens
	if err := postForm(hc, issuer+"/oauth/v2/token", url.Values{
		"grant_type": {"authorization_code"}, "code": {q.Get("code")}, "redirect_uri": {redirectURI},
		"client_id": {clientID}, "code_verifier": {verifier},
	}, "", "", &t); err != nil {
		return nil, 0, err
	}
	if !strings.EqualFold(t.TokenType, "bearer") {
		return nil, 0, fmt.Errorf("token type %q", t.TokenType)
	}
	return &t, time.Since(start), nil
}

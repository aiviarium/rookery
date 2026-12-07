//go:build e2e

package e2e

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// person is someone at a browser: it keeps cookies, sends what a browser
// sends with a form, and trusts the sign-in's certificate by its SPKI pin
// (base64). The sign-in's pages are plain HTML forms, so no browser
// program is needed.
type person struct {
	ctx context.Context
	c   *http.Client
}

func newPerson(ctx context.Context, spkiPin string) *person {
	jar, _ := cookiejar.New(nil)
	dialer := &net.Dialer{Timeout: 15 * time.Second}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			// The edge's names, whatever this machine's DNS does.
			if host, port, err := net.SplitHostPort(addr); err == nil && strings.HasSuffix(host, "."+sslip) {
				addr = net.JoinHostPort(address, port)
			}
			return dialer.DialContext(ctx, network, addr)
		},
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS12,
			// The pin is the check: the certificate is Rookery's own.
			InsecureSkipVerify: true,
			VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
				for _, der := range raw {
					c, err := x509.ParseCertificate(der)
					if err != nil {
						continue
					}
					sum := sha256.Sum256(c.RawSubjectPublicKeyInfo)
					if base64.StdEncoding.EncodeToString(sum[:]) == spkiPin {
						return nil
					}
				}
				return errors.New("the sign-in's certificate is not the pinned one")
			},
		},
	}
	return &person{ctx: ctx, c: &http.Client{Transport: tr, Jar: jar, Timeout: 60 * time.Second}}
}

var csrfField = regexp.MustCompile(`name="csrf" value="([^"]+)"`)

// do sends a request, with a form when there is one, and answers the
// last response's status and page after the redirects.
func (p *person) do(method, to string, form url.Values) (int, string, error) {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(p.ctx, method, to, body)
	if err != nil {
		return 0, "", err
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
	}
	res, err := p.c.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	return res.StatusCode, string(b), err
}

// post sends a form with the token of the page the person is on.
func (p *person) post(to, page string, form url.Values) (int, string, error) {
	if m := csrfField.FindStringSubmatch(page); m != nil {
		form.Set("csrf", m[1])
	}
	return p.do(http.MethodPost, to, form)
}

// text is the start of a page, for an error.
func text(page string) string {
	page = regexp.MustCompile(`(?s)<[^>]*>`).ReplaceAllString(page, " ")
	page = strings.Join(strings.Fields(page), " ")
	if len(page) > 300 {
		page = page[:300]
	}
	return page
}

// redeem opens an invite link and sets up the account, which signs the
// person in at that issuer.
func (p *person) redeem(link, name, password string) error {
	path, token, ok := strings.Cut(link, "#")
	u, err := url.Parse(path)
	if err != nil || !ok || token == "" {
		return fmt.Errorf("%q is no invite link", path)
	}
	origin := u.Scheme + "://" + u.Host
	code, page, err := p.do(http.MethodGet, path, nil)
	if err != nil || code != http.StatusOK {
		return fmt.Errorf("the invite page: %d %s %v", code, text(page), err)
	}
	if code, page, err = p.post(origin+"/invite/open", page, url.Values{"token": {token}}); err != nil || code != http.StatusOK {
		return fmt.Errorf("opening the invite: %d %s %v", code, text(page), err)
	}
	if code, page, err = p.post(origin+"/invite", page, url.Values{"token": {token}, "name": {name}, "password": {password}, "password2": {password}}); err != nil || code != http.StatusOK {
		return fmt.Errorf("setting up the account: %d %s %v", code, text(page), err)
	}
	return nil
}

// signIn opens the sign-in URL as the person who redeemed an invite, who
// is signed in already, so the issuer sends the browser on to the CLI's
// loopback listener, which answers with its own page.
func (p *person) signIn(to string) error {
	code, page, err := p.do(http.MethodGet, to, nil)
	if err != nil || code != http.StatusOK {
		return fmt.Errorf("the sign-in: %d %s %v", code, text(page), err)
	}
	if strings.Contains(page, `name="password"`) {
		return fmt.Errorf("the issuer asks for a password, so the person was not signed in: %s", text(page))
	}
	return nil
}

// deviceSignIn goes through the issuer's device page: it signs in with the
// login and password when the person is not signed in, then approves the
// user code.
func (p *person) deviceSignIn(deviceURL, userCode, login, password string) error {
	u, err := url.Parse(deviceURL)
	if err != nil {
		return err
	}
	origin := u.Scheme + "://" + u.Host
	code, page, err := p.do(http.MethodGet, deviceURL, nil)
	if err != nil || code != http.StatusOK {
		return fmt.Errorf("the device page: %d %s %v", code, text(page), err)
	}
	if strings.Contains(page, `name="password"`) {
		form := url.Values{"login": {login}, "password": {password}, "next": {"/device?user_code=" + userCode}}
		if code, page, err = p.post(origin+"/login", page, form); err != nil || code != http.StatusOK {
			return fmt.Errorf("signing in: %d %s %v", code, text(page), err)
		}
	}
	form := url.Values{"user_code": {userCode}, "action": {"approve"}}
	if code, page, err = p.post(origin+"/device", page, form); err != nil || code != http.StatusOK {
		return fmt.Errorf("approving the device: %d %s %v", code, text(page), err)
	}
	return nil
}

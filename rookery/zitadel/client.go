// Package zitadel sets Zitadel v4 up for Rookery through its APIs: every
// step reads first and changes only what is missing or different, so a second run changes nothing. It signs in as the setup
// service account Zitadel's first instance makes (a machine key, JWT
// bearer grant).
//
// What it makes: the organisation Rookery with a human admin; the project
// Rookery (role assertion on) with the roles admin, ops and member, whose
// ID is the hub's audience; the PKCE native app rookery-cli (loopback
// redirect, device code, JWT access tokens); the API app rookery-hub with
// a client secret for introspection; the action rookeryGroups, which puts
// the person's roles in this project only into a flat groups claim; no
// self-registration; Sparrow's dark look on the login pages; and the machine user rookery-users, which holds only
// ORG_USER_MANAGER in the organisation, with a key rookery serve manages
// people with (Users).
//
// Generated passwords and secrets go to files in a directory the caller
// names, mode 0600, never to the output.
package zitadel

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Timeout bounds one API request.
const Timeout = 20 * time.Second

// client calls Zitadel's APIs as the setup service account.
type client struct {
	issuer string
	hc     *http.Client
	token  string
	org    string // x-zitadel-orgid for the management API, once known
}

type machineKey struct {
	KeyID  string `json:"keyId"`
	Key    string `json:"key"`
	UserID string `json:"userId"`
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// signIn gets an access token with the JWT bearer grant (RFC 7523).
func signIn(ctx context.Context, hc *http.Client, issuer string, key []byte) (string, error) {
	var k machineKey
	if err := json.Unmarshal(key, &k); err != nil {
		return "", fmt.Errorf("the setup key: %w", err)
	}
	blk, _ := pem.Decode([]byte(k.Key))
	if blk == nil {
		return "", errors.New("the setup key holds no PEM key")
	}
	var priv *rsa.PrivateKey
	if p, err := x509.ParsePKCS1PrivateKey(blk.Bytes); err == nil {
		priv = p
	} else if p8, err := x509.ParsePKCS8PrivateKey(blk.Bytes); err == nil {
		rp, ok := p8.(*rsa.PrivateKey)
		if !ok {
			return "", errors.New("the setup key is not an RSA key")
		}
		priv = rp
	} else {
		return "", fmt.Errorf("the setup key: %v", err)
	}
	now := time.Now().Unix()
	h, _ := json.Marshal(map[string]any{"alg": "RS256", "kid": k.KeyID})
	p, _ := json.Marshal(map[string]any{"iss": k.UserID, "sub": k.UserID, "aud": issuer, "iat": now, "exp": now + 300})
	in := b64(h) + "." + b64(p)
	sum := sha256.Sum256([]byte(in))
	sig, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	form := url.Values{
		"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"},
		"scope":      {"openid urn:zitadel:iam:org:project:id:zitadel:aud"},
		"assertion":  {in + "." + b64(sig)},
	}
	var out struct {
		AccessToken string `json:"access_token"`
	}
	if err := postForm(ctx, hc, issuer+"/oauth/v2/token", form, &out); err != nil {
		return "", fmt.Errorf("the setup account's sign-in: %w", err)
	}
	return out.AccessToken, nil
}

func postForm(ctx context.Context, hc *http.Client, u string, form url.Values, out any) error {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, u, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("POST %s: %d %s", u, resp.StatusCode, body)
	}
	return json.Unmarshal(body, out)
}

// apiError is a non-2xx answer.
type apiError struct {
	Status int
	Body   string
}

func (e *apiError) Error() string { return fmt.Sprintf("%d %s", e.Status, e.Body) }

func (z *client) call(ctx context.Context, method, path string, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	var body io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		body = bytes.NewReader(b)
	}
	req, _ := http.NewRequestWithContext(ctx, method, z.issuer+path, body)
	req.Header.Set("Authorization", "Bearer "+z.token)
	req.Header.Set("Content-Type", "application/json")
	if z.org != "" {
		req.Header.Set("x-zitadel-orgid", z.org)
	}
	resp, err := z.hc.Do(req)
	if err != nil {
		return fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("%s %s: %w", method, path, &apiError{resp.StatusCode, string(b)})
	}
	if out != nil && len(b) > 0 {
		return json.Unmarshal(b, out)
	}
	return nil
}

// upload posts a file to Zitadel's assets API, as the form field "file".
func (z *client) upload(ctx context.Context, path, contentType string, data []byte) error {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", `form-data; name="file"; filename="`+filepath.Base(path)+`"`)
	h.Set("Content-Type", contentType)
	part, _ := w.CreatePart(h)
	_, _ = part.Write(data)
	_ = w.Close()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, z.issuer+path, &body)
	req.Header.Set("Authorization", "Bearer "+z.token)
	req.Header.Set("Content-Type", w.FormDataContentType())
	resp, err := z.hc.Do(req)
	if err != nil {
		return fmt.Errorf("POST %s: %w", path, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("POST %s: %w", path, &apiError{resp.StatusCode, string(b)})
	}
	return nil
}

// obj is a loosely typed JSON object, for answers read once.
type obj = map[string]any

func get(v any, path ...string) any {
	for _, p := range path {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[p]
	}
	return v
}

func str(v any, path ...string) string { s, _ := get(v, path...).(string); return s }

func first(v any, key string) any {
	arr, _ := get(v, key).([]any)
	if len(arr) == 0 {
		return nil
	}
	return arr[0]
}

func eq(name string) obj { return obj{"name": name, "method": "TEXT_QUERY_METHOD_EQUALS"} }

// WaitReady polls the issuer's discovery document until it answers or
// ctx ends (callers give it at most two minutes).
func WaitReady(ctx context.Context, hc *http.Client, issuer string) error {
	var last error
	for {
		rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		req, _ := http.NewRequestWithContext(rctx, http.MethodGet, issuer+"/.well-known/openid-configuration", nil)
		resp, err := hc.Do(req)
		if err == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				cancel()
				return nil
			}
			err = fmt.Errorf("answered %s", resp.Status)
		}
		cancel()
		last = err
		select {
		case <-ctx.Done():
			return fmt.Errorf("the identity provider at %s is not ready: %v", issuer, last)
		case <-time.After(time.Second):
		}
	}
}

// readFile reads a file, for the setup key.
func readFile(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(b)) == 0 {
		return nil, fmt.Errorf("%s is empty", path)
	}
	return b, nil
}

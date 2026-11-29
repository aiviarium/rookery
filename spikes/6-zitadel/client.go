package main

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const issuer = "https://id.mesh.internal"

// meshClient trusts only the mesh CA. When RK6_ADDR is set (running on the
// Docker host), id.mesh.internal:443 is dialed at that address instead, the
// way /etc/hosts or the lighthouse's DNS would resolve it; TLS still checks
// the name id.mesh.internal against the CA.
func meshClient(caFile string) (*http.Client, error) {
	pemBytes, err := os.ReadFile(caFile)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pemBytes) {
		return nil, fmt.Errorf("no certificate in %s", caFile)
	}
	addr := os.Getenv("RK6_ADDR")
	d := &net.Dialer{Timeout: 5 * time.Second}
	tr := &http.Transport{
		TLSClientConfig:   &tls.Config{RootCAs: pool},
		ForceAttemptHTTP2: true,
		DialContext: func(ctx context.Context, network, a string) (net.Conn, error) {
			if addr != "" && a == "id.mesh.internal:443" {
				a = addr
			}
			return d.DialContext(ctx, network, a)
		},
	}
	return &http.Client{Transport: tr, Timeout: 20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, nil
}

// zitadel calls Zitadel's APIs as the setup service account.
type zitadel struct {
	hc    *http.Client
	token string
	org   string // x-zitadel-orgid for the management API, once known
}

type machineKey struct {
	KeyID  string `json:"keyId"`
	Key    string `json:"key"`
	UserID string `json:"userId"`
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// signIn gets an access token with the JWT bearer grant (RFC 7523), as
// crow's setup.sh does with openssl.
func signIn(hc *http.Client, keyFile string) (string, error) {
	raw, err := os.ReadFile(keyFile)
	if err != nil {
		return "", err
	}
	var k machineKey
	if err := json.Unmarshal(raw, &k); err != nil {
		return "", err
	}
	blk, _ := pem.Decode([]byte(k.Key))
	if blk == nil {
		return "", fmt.Errorf("no PEM key in %s", keyFile)
	}
	var priv *rsa.PrivateKey
	if p, err := x509.ParsePKCS1PrivateKey(blk.Bytes); err == nil {
		priv = p
	} else if p8, err := x509.ParsePKCS8PrivateKey(blk.Bytes); err == nil {
		priv = p8.(*rsa.PrivateKey)
	} else {
		return "", fmt.Errorf("setup key: %v", err)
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
	if err := postForm(hc, issuer+"/oauth/v2/token", form, "", "", &out); err != nil {
		return "", err
	}
	return out.AccessToken, nil
}

func postForm(hc *http.Client, u string, form url.Values, user, pass string, out any) error {
	req, _ := http.NewRequest(http.MethodPost, u, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if user != "" {
		req.SetBasicAuth(user, pass)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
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

func (z *zitadel) call(method, path string, in any, out any) error {
	var body io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		body = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, issuer+path, body)
	req.Header.Set("Authorization", "Bearer "+z.token)
	req.Header.Set("Content-Type", "application/json")
	if z.org != "" {
		req.Header.Set("x-zitadel-orgid", z.org)
	}
	resp, err := z.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return fmt.Errorf("%s %s: %w", method, path, &apiError{resp.StatusCode, string(b)})
	}
	if out != nil && len(b) > 0 {
		return json.Unmarshal(b, out)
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

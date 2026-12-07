// Package zitadelread reads the people of the Zitadel that an earlier
// release installed, so that they can move into the built-in issuer. It
// only reads: it signs in as the machine user that install made, with the
// key file it left, and asks for the grants of Rookery's project, which
// say who may sign in and as what. It sends no key, token or secret
// anywhere but to that Zitadel, and returns none.
package zitadelread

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
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/aiviarium/rookery/rookery/config"
)

// Timeout bounds one request to Zitadel.
const Timeout = 20 * time.Second

// The roles of Rookery's project, lowest last.
const (
	RoleAdmin  = "admin"
	RoleOps    = "ops"
	RoleMember = "member"
)

// Config says where the Zitadel is and how to sign in to it.
type Config struct {
	// Issuer is Zitadel's external URL, hub.oidc's issuer.
	Issuer string
	// OrgID and ProjectID are the organisation the people are in and
	// Rookery's project there, as the earlier server.json recorded them.
	OrgID, ProjectID string
	// KeyFile is the machine key of the user that manages them, which
	// the earlier install wrote.
	KeyFile string
	// HTTP trusts Zitadel's certificate; nil uses the system's.
	HTTP *http.Client
}

// FromServer is the Zitadel server.json of an earlier release names, at the
// hub's issuer, trusting the CA the hub's issuer entry names.
func FromServer(c *config.Server) (Config, error) {
	o := c.Hub.OIDC
	if o == nil || c.Zitadel == nil {
		return Config{}, errors.New("server.json names no Zitadel")
	}
	hc := &http.Client{Timeout: Timeout}
	if o.CAFile != "" {
		b, err := os.ReadFile(o.CAFile)
		if err != nil {
			return Config{}, fmt.Errorf("hub.oidc.caFile: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(b) {
			return Config{}, fmt.Errorf("hub.oidc.caFile %s holds no certificate", o.CAFile)
		}
		hc.Transport = &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}, TLSHandshakeTimeout: 10 * time.Second}
	}
	return Config{Issuer: o.Issuer, OrgID: c.Zitadel.OrgID, ProjectID: c.Zitadel.ProjectID, KeyFile: c.Zitadel.KeyFile, HTTP: hc}, nil
}

// Account is a person of Rookery's project.
type Account struct {
	Subject, Name, Login, Email string
	// Role is the highest of admin, ops and member the person holds.
	Role string
}

// Read signs in and lists the people with an active grant in the project:
// the humans, not the machine users.
func Read(ctx context.Context, c Config) ([]Account, error) {
	switch {
	case c.Issuer == "":
		return nil, errors.New("the Zitadel's address is not known: hub.oidc.issuer names none")
	case c.OrgID == "" || c.ProjectID == "" || c.KeyFile == "":
		return nil, errors.New("server.json names no organisation, project or key file for the Zitadel")
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{}
	}
	issuer := strings.TrimRight(c.Issuer, "/")
	key, err := os.ReadFile(c.KeyFile)
	if err != nil {
		return nil, fmt.Errorf("the key of Zitadel's user manager: %w", err)
	}
	token, err := signIn(ctx, hc, issuer, key)
	if err != nil {
		return nil, err
	}
	var out []Account
	for offset := 0; ; {
		var res struct {
			Details struct {
				TotalResult string `json:"totalResult"`
			} `json:"details"`
			Result []grant `json:"result"`
		}
		err := call(ctx, hc, token, issuer+"/management/v1/users/grants/_search", c.OrgID, map[string]any{
			"query":   map[string]any{"offset": strconv.Itoa(offset), "limit": pageSize, "asc": true},
			"queries": []any{map[string]any{"projectIdQuery": map[string]any{"projectId": c.ProjectID}}},
		}, &res)
		if err != nil {
			return nil, err
		}
		for _, g := range res.Result {
			if a, ok := g.account(); ok {
				out = append(out, a)
			}
		}
		offset += len(res.Result)
		if total, _ := strconv.Atoi(res.Details.TotalResult); len(res.Result) == 0 || offset >= total {
			return out, nil
		}
	}
}

const pageSize = 100

// grant is a user grant of Zitadel's management API: a person's roles in
// a project, with the person's profile.
type grant struct {
	UserID         string   `json:"userId"`
	UserName       string   `json:"userName"`
	PreferredLogin string   `json:"preferredLoginName"`
	DisplayName    string   `json:"displayName"`
	FirstName      string   `json:"firstName"`
	LastName       string   `json:"lastName"`
	Email          string   `json:"email"`
	UserType       string   `json:"userType"`
	State          string   `json:"state"`
	RoleKeys       []string `json:"roleKeys"`
}

// account is the person a grant is of; not a machine user, nor a grant
// that is not active.
func (g grant) account() (Account, bool) {
	if g.UserID == "" || g.UserType == "TYPE_MACHINE" || (g.State != "" && g.State != "USER_GRANT_STATE_ACTIVE") {
		return Account{}, false
	}
	a := Account{Subject: g.UserID, Login: g.PreferredLogin, Email: g.Email, Name: g.DisplayName, Role: highest(g.RoleKeys)}
	if a.Login == "" {
		a.Login = g.UserName
	}
	if a.Name == "" {
		a.Name = strings.TrimSpace(g.FirstName + " " + g.LastName)
	}
	if a.Name == "" {
		a.Name = a.Login
	}
	return a, true
}

// highest is the highest of the project's roles in keys. A grant with
// none of them was made by hand and lets the person in as a member.
func highest(keys []string) string {
	role := RoleMember
	for _, k := range keys {
		switch k {
		case RoleAdmin:
			return RoleAdmin
		case RoleOps:
			role = RoleOps
		}
	}
	return role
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
	if err := json.Unmarshal(key, &k); err != nil || k.UserID == "" {
		return "", errors.New("the key of Zitadel's user manager is not a machine key")
	}
	blk, _ := pem.Decode([]byte(k.Key))
	if blk == nil {
		return "", errors.New("the key of Zitadel's user manager holds no PEM key")
	}
	var priv *rsa.PrivateKey
	if p, err := x509.ParsePKCS1PrivateKey(blk.Bytes); err == nil {
		priv = p
	} else if p8, err := x509.ParsePKCS8PrivateKey(blk.Bytes); err == nil {
		rp, ok := p8.(*rsa.PrivateKey)
		if !ok {
			return "", errors.New("the key of Zitadel's user manager is not an RSA key")
		}
		priv = rp
	} else {
		return "", fmt.Errorf("the key of Zitadel's user manager: %v", err)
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
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, issuer+"/oauth/v2/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var out struct {
		AccessToken string `json:"access_token"`
	}
	if err := do(hc, req, &out); err != nil {
		return "", fmt.Errorf("signing in to Zitadel: %w", err)
	}
	if out.AccessToken == "" {
		return "", errors.New("signing in to Zitadel: it answered no token")
	}
	return out.AccessToken, nil
}

// call posts a request to Zitadel's management API.
func call(ctx context.Context, hc *http.Client, token, u, org string, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	b, _ := json.Marshal(in)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-zitadel-orgid", org)
	if err := do(hc, req, out); err != nil {
		return fmt.Errorf("reading Zitadel's grants: %w", err)
	}
	return nil
}

// do sends a request and reads a JSON answer. An error says the status and
// the start of the body, which holds no secret of ours.
func do(hc *http.Client, req *http.Request, out any) error {
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode != http.StatusOK {
		if len(body) > 300 {
			body = body[:300]
		}
		return fmt.Errorf("%s answered %d %s", req.URL.Path, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return json.Unmarshal(body, out)
}

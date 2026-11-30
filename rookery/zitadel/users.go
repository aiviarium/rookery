package zitadel

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"

	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/config"
)

// Users is Rookery's identity provider on Zitadel: the accounts of the
// organisation Rookery, managed by the machine user UsersAccount, which
// holds ORG_USER_MANAGER there and nothing else. Its key is the file the
// setup writes (UsersKeyFile).
type Users struct {
	issuer  string
	org     string
	project string
	hc      *http.Client
	key     []byte
	self    string // the machine user's id, left out of the accounts

	mu      sync.Mutex
	token   string
	tokenAt time.Time
}

// tokenEvery is how often the machine user signs in again; Zitadel's
// tokens live 12 hours by default.
const tokenEvery = 30 * time.Minute

var _ api.IdentityProvider = (*Users)(nil)

// NewUsers reads the machine user's key. Nothing is called until the
// first method. Invited people get the role member in project, which
// lets them past the hub; Rookery's groups and grants give the rest.
func NewUsers(issuer, org, project, keyFile string, hc *http.Client) (*Users, error) {
	key, err := readFile(keyFile)
	if err != nil {
		return nil, fmt.Errorf("the key of Zitadel's %s: %w", UsersAccount, err)
	}
	var k machineKey
	if err := json.Unmarshal(key, &k); err != nil || k.UserID == "" {
		return nil, fmt.Errorf("the key of Zitadel's %s in %s is not a machine key", UsersAccount, keyFile)
	}
	if org == "" {
		return nil, errors.New("zitadel: the organisation's id is required")
	}
	return &Users{issuer: strings.TrimRight(issuer, "/"), org: org, project: project, hc: hc, key: key, self: k.UserID}, nil
}

// Name implements api.IdentityProvider.
func (*Users) Name() string { return "Zitadel" }

func (u *Users) client(ctx context.Context, fresh bool) (*client, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if fresh || u.token == "" || time.Since(u.tokenAt) > tokenEvery {
		tok, err := signIn(ctx, u.hc, u.issuer, u.key)
		if err != nil {
			return nil, unavailable(err)
		}
		u.token, u.tokenAt = tok, time.Now()
	}
	return &client{issuer: u.issuer, hc: u.hc, token: u.token, org: u.org}, nil
}

// call calls Zitadel as the machine user, signing in again once when the
// token was refused.
func (u *Users) call(ctx context.Context, method, path string, in, out any) error {
	z, err := u.client(ctx, false)
	if err != nil {
		return err
	}
	err = z.call(ctx, method, path, in, out)
	var ae *apiError
	if errors.As(err, &ae) && ae.Status == http.StatusUnauthorized {
		if z, err = u.client(ctx, true); err != nil {
			return err
		}
		err = z.call(ctx, method, path, in, out)
	}
	return mapError(err)
}

func unavailable(err error) error {
	return session.Errorf(status.Unavailable, "Zitadel: %v", err)
}

// mapError turns Zitadel's gRPC codes into the platform's errors.
func mapError(err error) error {
	if err == nil {
		return nil
	}
	var ae *apiError
	if !errors.As(err, &ae) {
		return unavailable(err)
	}
	var body struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal([]byte(ae.Body), &body)
	msg := body.Message
	if msg == "" {
		msg = ae.Body
	}
	var kind error
	switch {
	case body.Code == 5 || ae.Status == http.StatusNotFound:
		kind = api.ErrNotFound
	case body.Code == 6 || ae.Status == http.StatusConflict:
		kind = api.ErrExists
	case body.Code == 9:
		kind = api.ErrPrecondition
	case body.Code == 3:
		kind = api.ErrInvalid
	case body.Code == 7 || ae.Status == http.StatusForbidden:
		kind = api.ErrDenied
	default:
		return fmt.Errorf("zitadel: %w", err)
	}
	return fmt.Errorf("zitadel: %s: %w", msg, kind)
}

// accountOf reads a v2 user.
func accountOf(v any) api.Account {
	a := api.Account{Subject: str(v, "userId"), Login: str(v, "preferredLoginName")}
	if a.Login == "" {
		a.Login = str(v, "username")
	}
	switch str(v, "state") {
	case "USER_STATE_ACTIVE":
		a.State = api.AccountActive
	case "USER_STATE_INITIAL":
		a.State = api.AccountInitial
	case "USER_STATE_LOCKED":
		a.State = api.AccountLocked
	default:
		a.State = api.AccountInactive
	}
	if m := get(v, "machine"); m != nil {
		a.Machine = true
		a.Name = str(m, "name")
	} else {
		a.Name = str(v, "human", "profile", "displayName")
		if a.Name == "" {
			a.Name = strings.TrimSpace(str(v, "human", "profile", "givenName") + " " + str(v, "human", "profile", "familyName"))
		}
		a.Email = str(v, "human", "email", "email")
		// Zitadel's v2 users are active from the start; one invited who
		// has not verified their address or set a password is initial.
		if a.State == api.AccountActive && get(v, "human", "passwordChanged") == nil && get(v, "human", "email", "isVerified") != true {
			a.State = api.AccountInitial
		}
	}
	if a.Name == "" {
		a.Name = a.Login
	}
	return a
}

// Accounts implements api.IdentityProvider. The cursor is an offset.
func (u *Users) Accounts(ctx context.Context, limit int, after string) ([]api.Account, string, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	offset := 0
	if after != "" {
		n, err := strconv.Atoi(after)
		if err != nil || n < 0 {
			return nil, "", fmt.Errorf("a bad cursor: %w", api.ErrInvalid)
		}
		offset = n
	}
	var res obj
	err := u.call(ctx, "POST", "/v2/users", obj{
		"query":         obj{"offset": strconv.Itoa(offset), "limit": limit, "asc": true},
		"sortingColumn": "USER_FIELD_NAME_CREATION_DATE",
		"queries":       []obj{{"organizationIdQuery": obj{"organizationId": u.org}}},
	}, &res)
	if err != nil {
		return nil, "", err
	}
	list, _ := get(res, "result").([]any)
	out := make([]api.Account, 0, len(list))
	for _, v := range list {
		if a := accountOf(v); a.Subject != u.self {
			out = append(out, a)
		}
	}
	next := ""
	total, _ := strconv.Atoi(str(res, "details", "totalResult"))
	if end := offset + len(list); len(list) > 0 && end < total {
		next = strconv.Itoa(end)
	}
	return out, next, nil
}

// Account implements api.IdentityProvider.
func (u *Users) Account(ctx context.Context, subject string) (api.Account, error) {
	if subject == "" || strings.ContainsAny(subject, "/?#") || subject == u.self {
		return api.Account{}, fmt.Errorf("account %q: %w", subject, api.ErrNotFound)
	}
	var res obj
	if err := u.call(ctx, "GET", "/v2/users/"+url.PathEscape(subject), nil, &res); err != nil {
		return api.Account{}, err
	}
	// The machine user may read only its organisation's accounts, but
	// say so plainly for one of another.
	if str(get(res, "details"), "resourceOwner") != u.org {
		return api.Account{}, fmt.Errorf("account %s is not in the organisation %s: %w", subject, OrgName, api.ErrNotFound)
	}
	return accountOf(get(res, "user")), nil
}

// splitName makes Zitadel's given and family names from one name, which
// it requires both of.
func splitName(name string) (given, family string) {
	name = strings.TrimSpace(name)
	if i := strings.LastIndex(name, " "); i > 0 {
		return strings.TrimSpace(name[:i]), name[i+1:]
	}
	return name, name
}

// loginURL is a page of Zitadel's login with a query.
func (u *Users) loginURL(page string, q url.Values) string {
	return u.issuer + "/ui/v2/login/" + page + "?" + q.Encode()
}

// template is a login page's address as Zitadel's mail templates fill it.
func (u *Users) template(page, extra string) string {
	return u.issuer + "/ui/v2/login/" + page + "?userId={{.UserID}}&code={{.Code}}&organization={{.OrgID}}" + extra
}

// Invite implements api.IdentityProvider: a human user whose email
// address is their login, then an invite code, which the login's verify
// page takes to verify the address and set a password.
func (u *Users) Invite(ctx context.Context, in api.Invite) (api.Invited, error) {
	given, family := splitName(in.Name)
	var made obj
	err := u.call(ctx, "POST", "/v2/users/human", obj{
		"organization": obj{"orgId": u.org},
		"username":     in.Email,
		"profile":      obj{"givenName": given, "familyName": family, "displayName": strings.TrimSpace(in.Name)},
		// The code is not used: the invite verifies the address.
		"email": obj{"email": in.Email, "returnCode": obj{}},
	}, &made)
	if err != nil {
		return api.Invited{}, err
	}
	id := str(made, "userId")
	if u.project != "" {
		if err := u.call(ctx, "POST", "/management/v1/users/"+url.PathEscape(id)+"/grants", obj{"projectId": u.project, "roleKeys": []string{MemberRole}}, nil); err != nil {
			return api.Invited{}, err
		}
	}
	body := obj{"returnCode": obj{}}
	if in.Mail {
		body = obj{"sendCode": obj{"urlTemplate": u.template("verify", "&invite=true"), "applicationName": "Rookery"}}
	}
	var code obj
	if err := u.call(ctx, "POST", "/v2/users/"+url.PathEscape(id)+"/invite_code", body, &code); err != nil {
		return api.Invited{}, err
	}
	out := api.Invited{}
	if !in.Mail {
		out.Link = u.loginURL("verify", url.Values{"userId": {id}, "code": {str(code, "inviteCode")}, "organization": {u.org}, "invite": {"true"}})
	}
	a, err := u.Account(ctx, id)
	if err != nil {
		// Just made: what Zitadel was given.
		a = api.Account{Subject: id, Name: strings.TrimSpace(in.Name), Login: in.Email, Email: in.Email, State: api.AccountInitial}
	}
	out.Account = a
	return out, nil
}

// SetActive implements api.IdentityProvider. An account already in the
// state asked for is left as it is.
func (u *Users) SetActive(ctx context.Context, subject string, active bool) (api.Account, error) {
	a, err := u.Account(ctx, subject)
	if err != nil {
		return a, err
	}
	if active == (a.State != api.AccountInactive) {
		return a, nil
	}
	verb := "deactivate"
	if active {
		verb = "reactivate"
	}
	if err := u.call(ctx, "POST", "/v2/users/"+url.PathEscape(subject)+"/"+verb, obj{}, nil); err != nil {
		return a, err
	}
	return u.Account(ctx, subject)
}

// Remove implements api.IdentityProvider.
func (u *Users) Remove(ctx context.Context, subject string) error {
	if _, err := u.Account(ctx, subject); err != nil {
		return err
	}
	return u.call(ctx, "DELETE", "/v2/users/"+url.PathEscape(subject), nil, nil)
}

// ResetPassword implements api.IdentityProvider: the code goes to the
// login's page that sets a password.
func (u *Users) ResetPassword(ctx context.Context, subject string, mail bool) (string, error) {
	a, err := u.Account(ctx, subject)
	if err != nil {
		return "", err
	}
	if a.Machine {
		return "", fmt.Errorf("%s is a service account, which has keys, not a password: %w", a.Login, api.ErrPrecondition)
	}
	body := obj{"returnCode": obj{}}
	if mail {
		body = obj{"sendLink": obj{"notificationType": "NOTIFICATION_TYPE_Email", "urlTemplate": u.template("password/set", "")}}
	}
	var res obj
	if err := u.call(ctx, "POST", "/v2/users/"+url.PathEscape(subject)+"/password_reset", body, &res); err != nil {
		return "", err
	}
	if mail {
		return "", nil
	}
	return u.loginURL("password/set", url.Values{"userId": {subject}, "code": {str(res, "verificationCode")}, "organization": {u.org}}), nil
}

// FromServer is the identity provider server.json describes: Zitadel's
// user management at hub.oidc's issuer when the install set Zitadel up,
// else nil (another OIDC provider, where people are managed there).
func FromServer(c *config.Server) (*Users, error) {
	if c.Zitadel == nil {
		return nil, nil
	}
	o := c.Hub.OIDC
	if o == nil {
		return nil, errors.New("server.json: zitadel needs hub.oidc's issuer")
	}
	hc := &http.Client{Timeout: Timeout}
	if o.CAFile != "" {
		b, err := os.ReadFile(o.CAFile)
		if err != nil {
			return nil, fmt.Errorf("hub.oidc.caFile: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(b) {
			return nil, fmt.Errorf("hub.oidc.caFile %s holds no certificate", o.CAFile)
		}
		hc.Transport = &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}, TLSHandshakeTimeout: 10 * time.Second}
	}
	return NewUsers(o.Issuer, c.Zitadel.OrgID, c.Zitadel.ProjectID, c.Zitadel.KeyFile, hc)
}

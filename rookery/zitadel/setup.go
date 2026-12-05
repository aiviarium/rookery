package zitadel

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"
)

// Names in Zitadel.
const (
	OrgName     = "Rookery"
	ProjectName = "Rookery"
	CLIApp      = "rookery-cli"
	HubApp      = "rookery-hub"
	ActionName  = "rookeryGroups"
	AdminUser   = "admin"
	// UsersAccount is the machine user rookery serve manages people as.
	UsersAccount = "rookery-users"
	// UsersRole is all it holds: user management in the organisation.
	UsersRole = "ORG_USER_MANAGER"
)

// MemberRole is the role invited people get.
const MemberRole = "member"

// Roles are the project's roles; the hub sees them as group:<role>@<issuer ID>.
var Roles = [][2]string{{"admin", "Rookery administrator"}, {"ops", "Operations"}, {"member", "Member"}}

// Files in the secrets directory.
const (
	HubSecretFile     = "zitadel-hub-secret"
	AdminPasswordFile = "zitadel-admin-password"
	// UsersKeyFile is UsersAccount's machine key, which rookery serve
	// reads.
	UsersKeyFile = "zitadel-users-key.json"
)

// Options configure Setup.
type Options struct {
	// Issuer is Zitadel's external URL.
	Issuer string
	// HTTP trusts the issuer's certificate.
	HTTP *http.Client
	// SetupKeyFile is the machine key of the setup service account.
	SetupKeyFile string
	// SecretsDir receives the hub's client secret and the admin's
	// password, each mode 0600.
	SecretsDir string
	// AdminEmail is the human admin's address.
	AdminEmail string
	// RedirectURIs of the CLI's app (the loopback redirect).
	RedirectURIs []string
	// Log, if set, gets one line per change.
	Log io.Writer
}

// Result is what the hub and the CLI need.
type Result struct {
	OrgID       string `json:"orgId"`
	ProjectID   string `json:"projectId"`
	CLIClientID string `json:"cliClientId"`
	HubClientID string `json:"hubClientId"`
	// AdminLoginName is how the admin signs in.
	AdminLoginName string `json:"adminLoginName"`
	AdminUserID    string `json:"adminUserId"`
	// Changes counts what this run changed; 0 on a second run.
	Changes int `json:"-"`
	// Branded says the login pages' look changed. The login app caches it, so it needs a restart to show it.
	Branded bool `json:"-"`
}

type setup struct {
	z       *client
	o       Options
	st      Result
	changes int
}

func (s *setup) changed(format string, a ...any) {
	s.changes++
	if s.o.Log != nil {
		fmt.Fprintf(s.o.Log, "  zitadel: "+format+"\n", a...)
	}
}

func (s *setup) path(name string) string { return filepath.Join(s.o.SecretsDir, name) }

func writeSecret(path string, v []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, v, 0o600); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// newPassword meets Zitadel's default complexity (upper, lower, digit,
// symbol, length).
func newPassword() string { return "Rk-" + randHex(12) + "-Aa1!" }

// Setup makes Zitadel what Rookery needs. It is idempotent.
func Setup(ctx context.Context, o Options) (*Result, error) {
	key, err := readFile(o.SetupKeyFile)
	if err != nil {
		return nil, fmt.Errorf("the setup account's key: %w", err)
	}
	tok, err := signIn(ctx, o.HTTP, o.Issuer, key)
	if err != nil {
		return nil, err
	}
	// Every step finds what it needs in Zitadel by name, so nothing is
	// kept between runs.
	s := &setup{z: &client{issuer: o.Issuer, hc: o.HTTP, token: tok}, o: o}
	steps := []struct {
		name string
		fn   func(context.Context) error
	}{
		{"organisation and admin", s.org},
		{"project and roles", s.project},
		{"applications", s.apps},
		{"the groups action", s.action},
		{"no self-registration", s.loginPolicy},
		{"the login pages' address", s.loginV2},
		{"the login pages' look", s.branding},
		{"the admin's role", s.adminRole},
		{"the account that manages people", s.usersAccount},
	}
	for _, st := range steps {
		if err := st.fn(ctx); err != nil {
			return nil, fmt.Errorf("zitadel, %s: %w", st.name, err)
		}
	}
	r := s.st
	r.Changes = s.changes
	return &r, nil
}

func (s *setup) org(ctx context.Context) error {
	var res obj
	if err := s.z.call(ctx, "POST", "/v2/organizations/_search", obj{"queries": []obj{{"nameQuery": eq(OrgName)}}}, &res); err != nil {
		return err
	}
	if id := str(first(res, "result"), "id"); id != "" {
		s.st.OrgID = id
		s.z.org = id
		return s.ensureAdminPassword(ctx)
	}
	pw := newPassword()
	if err := writeSecret(s.path(AdminPasswordFile), []byte(pw+"\n")); err != nil {
		return err
	}
	local, _, _ := strings.Cut(s.o.AdminEmail, "@")
	if local == "" {
		local = "Admin"
	}
	var out obj
	err := s.z.call(ctx, "POST", "/v2/organizations", obj{"name": OrgName, "admins": []obj{{"human": obj{
		"username": AdminUser,
		"profile":  obj{"givenName": local, "familyName": "(Rookery admin)"},
		"email":    obj{"email": s.o.AdminEmail, "isVerified": true},
		"password": obj{"password": pw, "changeRequired": false},
	}}}}, &out)
	if err != nil {
		return err
	}
	s.st.OrgID = str(out, "organizationId")
	s.z.org = s.st.OrgID
	s.changed("created the organisation %s with the admin %s", OrgName, s.o.AdminEmail)
	return s.ensureAdminPassword(ctx)
}

// ensureAdminPassword finds the admin, and sets a new password when the
// password file is gone (Zitadel shows no password back).
func (s *setup) ensureAdminPassword(ctx context.Context) error {
	// Zitadel's search reads a projection, which can lag a moment behind a
	// user it has just created.
	var u obj
	for end := time.Now().Add(15 * time.Second); ; {
		var err error
		if u, err = s.findUser(ctx, AdminUser); err != nil {
			return err
		}
		if u != nil || time.Now().After(end) {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
	if u == nil {
		return fmt.Errorf("the organisation %s has no user %s; remove the organisation in Zitadel's console or add the user", OrgName, AdminUser)
	}
	s.st.AdminUserID = str(u, "id")
	if s.st.AdminLoginName = str(u, "preferredLoginName"); s.st.AdminLoginName == "" {
		s.st.AdminLoginName = AdminUser
	}
	if _, err := os.Stat(s.path(AdminPasswordFile)); err == nil {
		return nil
	}
	pw := newPassword()
	if err := s.z.call(ctx, "POST", "/management/v1/users/"+s.st.AdminUserID+"/password", obj{"password": pw, "noChangeRequired": true}, nil); err != nil {
		return err
	}
	if err := writeSecret(s.path(AdminPasswordFile), []byte(pw+"\n")); err != nil {
		return err
	}
	s.changed("set a new password for %s (its file was gone)", AdminUser)
	return nil
}

func (s *setup) project(ctx context.Context) error {
	want := obj{"name": ProjectName, "projectRoleAssertion": true, "projectRoleCheck": false, "hasProjectCheck": false}
	var res obj
	if err := s.z.call(ctx, "POST", "/management/v1/projects/_search", obj{"queries": []obj{{"nameQuery": eq(ProjectName)}}}, &res); err != nil {
		return err
	}
	if p := first(res, "result"); p != nil {
		s.st.ProjectID = str(p, "id")
		if get(p, "projectRoleAssertion") != true {
			if err := s.z.call(ctx, "PUT", "/management/v1/projects/"+s.st.ProjectID, want, nil); err != nil {
				return err
			}
			s.changed("turned on role assertion in project %s", ProjectName)
		}
	} else {
		var out obj
		if err := s.z.call(ctx, "POST", "/management/v1/projects", want, &out); err != nil {
			return err
		}
		s.st.ProjectID = str(out, "id")
		s.changed("created the project %s", ProjectName)
	}
	for _, r := range Roles {
		if err := s.ensureRole(ctx, r[0], r[1]); err != nil {
			return err
		}
	}
	return nil
}

func (s *setup) ensureRole(ctx context.Context, key, display string) error {
	var res obj
	if err := s.z.call(ctx, "POST", "/management/v1/projects/"+s.st.ProjectID+"/roles/_search",
		obj{"queries": []obj{{"keyQuery": obj{"key": key, "method": "TEXT_QUERY_METHOD_EQUALS"}}}}, &res); err != nil {
		return err
	}
	if first(res, "result") != nil {
		return nil
	}
	if err := s.z.call(ctx, "POST", "/management/v1/projects/"+s.st.ProjectID+"/roles", obj{"roleKey": key, "displayName": display}, nil); err != nil {
		return err
	}
	s.changed("created the role %s", key)
	return nil
}

func (s *setup) findApp(ctx context.Context, name string) (obj, error) {
	var res obj
	if err := s.z.call(ctx, "POST", "/management/v1/projects/"+s.st.ProjectID+"/apps/_search", obj{"queries": []obj{{"nameQuery": eq(name)}}}, &res); err != nil {
		return nil, err
	}
	a, _ := first(res, "result").(obj)
	return a, nil
}

// ensureCLI makes the CLI's native application: PKCE and no secret, the
// loopback redirect (RFC 8252), the device code grant for machines with no
// browser, and JWT access tokens the hub checks by the provider's keys.
func (s *setup) ensureCLI(ctx context.Context) error {
	redirects := append([]string(nil), s.o.RedirectURIs...)
	sort.Strings(redirects)
	want := obj{
		"redirectUris": redirects, "postLogoutRedirectUris": []string{},
		"responseTypes": []string{"OIDC_RESPONSE_TYPE_CODE"},
		"grantTypes":    []string{"OIDC_GRANT_TYPE_AUTHORIZATION_CODE", "OIDC_GRANT_TYPE_REFRESH_TOKEN", "OIDC_GRANT_TYPE_DEVICE_CODE"},
		"appType":       "OIDC_APP_TYPE_NATIVE", "authMethodType": "OIDC_AUTH_METHOD_TYPE_NONE",
		"devMode": false, "accessTokenType": "OIDC_TOKEN_TYPE_JWT",
		"accessTokenRoleAssertion": true, "idTokenRoleAssertion": true, "idTokenUserinfoAssertion": true,
	}
	a, err := s.findApp(ctx, CLIApp)
	if err != nil {
		return err
	}
	if a == nil {
		body := obj{"name": CLIApp, "version": "OIDC_VERSION_1_0"}
		for k, v := range want {
			body[k] = v
		}
		var out obj
		if err := s.z.call(ctx, "POST", "/management/v1/projects/"+s.st.ProjectID+"/apps/oidc", body, &out); err != nil {
			return err
		}
		s.st.CLIClientID = str(out, "clientId")
		s.changed("created the application %s", CLIApp)
		return nil
	}
	cfg, _ := get(a, "oidcConfig").(obj)
	have := obj{}
	for k := range want {
		have[k] = cfg[k]
	}
	// Zitadel leaves false, empty and zero enum values out of its answers.
	zeroEnum := map[string]string{"accessTokenType": "OIDC_TOKEN_TYPE_BEARER", "appType": "OIDC_APP_TYPE_WEB",
		"authMethodType": "OIDC_AUTH_METHOD_TYPE_BASIC"}
	for k, v := range want {
		if have[k] == nil && zeroEnum[k] != "" {
			have[k] = zeroEnum[k]
		}
		if have[k] == nil {
			switch v.(type) {
			case bool:
				have[k] = false
			case []string:
				have[k] = []any{}
			}
		}
	}
	if l, ok := have["redirectUris"].([]any); ok {
		sort.Slice(l, func(i, j int) bool { return fmt.Sprint(l[i]) < fmt.Sprint(l[j]) })
	}
	if !jsonEqual(have, want) {
		if err := s.z.call(ctx, "PUT", "/management/v1/projects/"+s.st.ProjectID+"/apps/"+str(a, "id")+"/oidc_config", want, nil); err != nil {
			return err
		}
		s.changed("updated the application %s", CLIApp)
	}
	s.st.CLIClientID = str(cfg, "clientId")
	return nil
}

func jsonEqual(a, b any) bool {
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	var x, y any
	_ = json.Unmarshal(ja, &x)
	_ = json.Unmarshal(jb, &y)
	return reflect.DeepEqual(x, y)
}

func (s *setup) apps(ctx context.Context) error {
	if err := s.ensureCLI(ctx); err != nil {
		return err
	}
	// The hub is a resource: an API application whose secret it uses for
	// introspection, sent as client_secret_basic.
	a, err := s.findApp(ctx, HubApp)
	if err != nil {
		return err
	}
	_, statErr := os.Stat(s.path(HubSecretFile))
	switch {
	case a == nil:
		var out obj
		if err := s.z.call(ctx, "POST", "/management/v1/projects/"+s.st.ProjectID+"/apps/api", obj{"name": HubApp, "authMethodType": "API_AUTH_METHOD_TYPE_BASIC"}, &out); err != nil {
			return err
		}
		if err := writeSecret(s.path(HubSecretFile), []byte(str(out, "clientSecret")+"\n")); err != nil {
			return err
		}
		s.st.HubClientID = str(out, "clientId")
		s.changed("created the application %s", HubApp)
	case statErr != nil:
		var out obj
		if err := s.z.call(ctx, "POST", "/management/v1/projects/"+s.st.ProjectID+"/apps/"+str(a, "id")+"/api_config/_generate_client_secret", obj{}, &out); err != nil {
			return err
		}
		if err := writeSecret(s.path(HubSecretFile), []byte(str(out, "clientSecret")+"\n")); err != nil {
			return err
		}
		s.st.HubClientID = str(a, "apiConfig", "clientId")
		s.changed("made a new secret for %s (its file was gone)", HubApp)
	default:
		s.st.HubClientID = str(a, "apiConfig", "clientId")
	}
	return nil
}

// ActionScript puts the person's roles in the Rookery project into a flat
// "groups" claim. It filters by project: ctx.v1.user.grants holds the
// grants of every project, and a role in another project must not become
// a group at the hub.
func ActionScript(project string) string {
	return `function rookeryGroups(ctx, api) {
  var groups = [];
  var grants = ctx.v1.user.grants;
  if (grants !== undefined && grants !== null && grants.count > 0) {
    grants.grants.forEach(function (grant) {
      if (grant.projectId !== '` + project + `') { return; }
      grant.roles.forEach(function (role) { if (groups.indexOf(role) < 0) { groups.push(role); } });
    });
  }
  api.v1.claims.setClaim('groups', groups);
}`
}

func (s *setup) action(ctx context.Context) error {
	var res obj
	if err := s.z.call(ctx, "POST", "/management/v1/actions/_search", obj{"queries": []obj{{"actionNameQuery": eq(ActionName)}}}, &res); err != nil {
		return err
	}
	script := ActionScript(s.st.ProjectID)
	body := obj{"name": ActionName, "script": script, "timeout": "10s", "allowedToFail": true}
	var id string
	if a := first(res, "result"); a == nil {
		var out obj
		if err := s.z.call(ctx, "POST", "/management/v1/actions", body, &out); err != nil {
			return err
		}
		id = str(out, "id")
		s.changed("created the action %s", ActionName)
	} else {
		id = str(a, "id")
		if str(a, "script") != script {
			if err := s.z.call(ctx, "PUT", "/management/v1/actions/"+id, body, nil); err != nil {
				return err
			}
			s.changed("updated the action %s", ActionName)
		}
	}
	// Flow 2, complement token: trigger 4 before userinfo and
	// introspection, 5 before a JWT access token is made.
	var flow obj
	if err := s.z.call(ctx, "GET", "/management/v1/flows/2", nil, &flow); err != nil {
		return err
	}
	for _, trig := range []string{"4", "5"} {
		found := false
		ta, _ := get(flow, "flow", "triggerActions").([]any)
		for _, t := range ta {
			if str(t, "triggerType", "id") != trig {
				continue
			}
			acts, _ := get(t, "actions").([]any)
			for _, a := range acts {
				if str(a, "id") == id {
					found = true
				}
			}
		}
		if !found {
			if err := s.z.call(ctx, "POST", "/management/v1/flows/2/trigger/"+trig, obj{"actionIds": []string{id}}, nil); err != nil {
				return err
			}
			s.changed("attached %s to trigger %s", ActionName, trig)
		}
	}
	return nil
}

func (s *setup) loginPolicy(ctx context.Context) error {
	var res obj
	if err := s.z.call(ctx, "GET", "/admin/v1/policies/login", nil, &res); err != nil {
		return err
	}
	pol, _ := get(res, "policy").(obj)
	if pol["allowRegister"] != true {
		return nil
	}
	delete(pol, "details")
	delete(pol, "isDefault")
	pol["allowRegister"] = false
	if err := s.z.call(ctx, "PUT", "/admin/v1/policies/login", pol, nil); err != nil {
		return err
	}
	s.changed("turned off self-registration")
	return nil
}

// loginV2 keeps the instance's login pages at the issuer. Zitadel takes
// their address from the environment only when it makes the instance, so
// a new identity name would leave it at the old one.
func (s *setup) loginV2(ctx context.Context) error {
	want := strings.TrimRight(s.o.Issuer, "/") + "/ui/v2/login/"
	var res obj
	if err := s.z.call(ctx, "GET", "/v2/features/instance", nil, &res); err != nil {
		return err
	}
	lv, _ := get(res, "loginV2").(obj)
	if lv["required"] == true && lv["baseUri"] == want {
		return nil
	}
	if err := s.z.call(ctx, "PUT", "/v2/features/instance", obj{"loginV2": obj{"required": true, "baseUri": want}}, nil); err != nil {
		return err
	}
	s.changed("set the login pages to %s", want)
	return nil
}

func (s *setup) findUser(ctx context.Context, name string) (obj, error) {
	var res obj
	err := s.z.call(ctx, "POST", "/management/v1/users/_search",
		obj{"queries": []obj{{"userNameQuery": obj{"userName": name, "method": "TEXT_QUERY_METHOD_EQUALS"}}}}, &res)
	u, _ := first(res, "result").(obj)
	return u, err
}

// adminRole gives the admin the role admin in the project, besides any
// other roles someone gave it.
func (s *setup) adminRole(ctx context.Context) error {
	var res obj
	if err := s.z.call(ctx, "POST", "/management/v1/users/grants/_search", obj{"queries": []obj{
		{"userIdQuery": obj{"userId": s.st.AdminUserID}}, {"projectIdQuery": obj{"projectId": s.st.ProjectID}}}}, &res); err != nil {
		return err
	}
	g := first(res, "result")
	if g == nil {
		if err := s.z.call(ctx, "POST", "/management/v1/users/"+s.st.AdminUserID+"/grants", obj{"projectId": s.st.ProjectID, "roleKeys": []string{"admin"}}, nil); err != nil {
			return err
		}
		s.changed("gave %s the role admin", AdminUser)
		return nil
	}
	var have []string
	if l, ok := get(g, "roleKeys").([]any); ok {
		for _, r := range l {
			if r, ok := r.(string); ok {
				if r == "admin" {
					return nil
				}
				have = append(have, r)
			}
		}
	}
	if err := s.z.call(ctx, "PUT", "/management/v1/users/"+s.st.AdminUserID+"/grants/"+str(g, "id"), obj{"roleKeys": append(have, "admin")}, nil); err != nil {
		return err
	}
	s.changed("gave %s the role admin", AdminUser)
	return nil
}

// usersAccount makes the machine user rookery serve manages people as: a
// member of the organisation with UsersRole only, and a key in
// UsersKeyFile. A new key replaces the old ones when the file is gone.
func (s *setup) usersAccount(ctx context.Context) error {
	u, err := s.findUser(ctx, UsersAccount)
	if err != nil {
		return err
	}
	id := str(u, "id")
	if u == nil {
		var out obj
		if err := s.z.call(ctx, "POST", "/management/v1/users/machine", obj{"userName": UsersAccount, "name": "Rookery user management",
			"description": "rookery serve manages the organisation's people as this account", "accessTokenType": "ACCESS_TOKEN_TYPE_JWT"}, &out); err != nil {
			return err
		}
		id = str(out, "userId")
		s.changed("created the machine user %s", UsersAccount)
	}
	var members obj
	if err := s.z.call(ctx, "POST", "/management/v1/orgs/me/members/_search", obj{"queries": []obj{{"userIdQuery": obj{"userId": id}}}}, &members); err != nil {
		return err
	}
	switch m := first(members, "result"); {
	case m == nil:
		if err := s.z.call(ctx, "POST", "/management/v1/orgs/me/members", obj{"userId": id, "roles": []string{UsersRole}}, nil); err != nil {
			return err
		}
		s.changed("made %s a member of %s with %s", UsersAccount, OrgName, UsersRole)
	case !jsonEqual(get(m, "roles"), []string{UsersRole}):
		if err := s.z.call(ctx, "PUT", "/management/v1/orgs/me/members/"+id, obj{"roles": []string{UsersRole}}, nil); err != nil {
			return err
		}
		s.changed("gave %s the role %s only", UsersAccount, UsersRole)
	}
	if _, err := os.Stat(s.path(UsersKeyFile)); err == nil {
		return nil
	}
	var key obj
	if err := s.z.call(ctx, "POST", "/management/v1/users/"+id+"/keys", obj{"type": "KEY_TYPE_JSON"}, &key); err != nil {
		return err
	}
	details, err := base64.StdEncoding.DecodeString(str(key, "keyDetails"))
	if err != nil {
		return fmt.Errorf("the key of %s: %w", UsersAccount, err)
	}
	if err := writeSecret(s.path(UsersKeyFile), details); err != nil {
		return err
	}
	var keys obj
	if err := s.z.call(ctx, "POST", "/management/v1/users/"+id+"/keys/_search", obj{}, &keys); err != nil {
		return err
	}
	ks, _ := get(keys, "result").([]any)
	for _, k := range ks {
		if kid := str(k, "id"); kid != "" && kid != str(key, "keyId") {
			if err := s.z.call(ctx, "DELETE", "/management/v1/users/"+id+"/keys/"+kid, nil, nil); err != nil {
				return err
			}
		}
	}
	s.changed("made a key for %s", UsersAccount)
	return nil
}

// The login pages' logo and icon: Sparrow's marks, as its own UI shows them.
//
//go:embed brand/lockup-sparrow-text.svg
var brandLogo []byte

//go:embed brand/sparrow-icon.svg
var brandIcon []byte

// labelPolicy is the instance's look, which the login pages take: Sparrow's immersive palette (a flat neutral dark
// with its lime accent), always dark. The light colours only matter if someone switches the theme back.
var labelPolicy = obj{
	"primaryColor": "#4d6b0d", "backgroundColor": "#fafafa", "warnColor": "#cd3b40", "fontColor": "#18181b",
	"primaryColorDark": "#b5d94c", "backgroundColorDark": "#0c0c0c", "warnColorDark": "#ff6369", "fontColorDark": "#ededed",
	"hideLoginNameSuffix": true, "disableWatermark": true, "themeMode": "THEME_MODE_DARK",
}

// branding gives the login pages Sparrow's look. Zitadel keeps changes to the look in a preview until they are
// activated, so it activates once after setting the colours and uploading the marks that are missing.
func (s *setup) branding(ctx context.Context) error {
	var res obj
	if err := s.z.call(ctx, "GET", "/admin/v1/policies/label", nil, &res); err != nil {
		return err
	}
	pol, _ := get(res, "policy").(obj)
	colours := false
	for k, v := range labelPolicy {
		if have, ok := pol[k].(string); ok {
			if !strings.EqualFold(have, v.(string)) {
				colours = true
			}
		} else if pol[k] != v {
			colours = true
		}
	}
	missing := map[string][]byte{}
	if str(pol, "logoUrlDark") == "" {
		missing["logo/dark"] = brandLogo
		missing["logo"] = brandLogo
	}
	if str(pol, "iconUrlDark") == "" {
		missing["icon/dark"] = brandIcon
		missing["icon"] = brandIcon
	}
	if !colours && len(missing) == 0 {
		return nil
	}
	if colours {
		if err := s.z.call(ctx, "PUT", "/admin/v1/policies/label", labelPolicy, nil); err != nil {
			return err
		}
	}
	for _, which := range []string{"logo/dark", "logo", "icon/dark", "icon"} {
		if b, ok := missing[which]; ok {
			if err := s.z.upload(ctx, "/assets/v1/instance/policy/label/"+which, "image/svg+xml", b); err != nil {
				return err
			}
		}
	}
	if err := s.z.call(ctx, "POST", "/admin/v1/policies/label/_activate", obj{}, nil); err != nil {
		return err
	}
	s.st.Branded = true
	s.changed("gave the login pages Sparrow's look")
	return nil
}

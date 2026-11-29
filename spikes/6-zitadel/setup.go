package main

// What `rookery server install` would do in Zitadel, against its APIs, the
// way crow/deploy/setup.sh does: every step reads first and changes only
// what is missing or different, so a second run changes nothing.

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"sort"
	"time"
)

const redirectURI = "http://127.0.0.1:47999/callback"

// state is what the setup learns and what only it can know afterwards
// (secrets Zitadel shows once). It plays the role of crow's .env.
type state struct {
	OrgID, ProjectID           string
	CLIClientID                string // PKCE, JWT access tokens
	OpaqueClientID             string // PKCE, opaque access tokens (spike only)
	HubClientID, HubSecret     string // API app: introspection
	OtherProjectID             string // a second project, for negative checks
	ElsewhereClientID          string // a PKCE app of that project
	Users                      map[string]testUser
	ServiceUserID, ServicePAT  string
	ServiceClientID, ServiceCS string
}

type testUser struct {
	ID, LoginName, Password string
	Roles                   []string
}

func loadState(path string) *state {
	s := &state{Users: map[string]testUser{}}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, s)
	}
	if s.Users == nil {
		s.Users = map[string]testUser{}
	}
	return s
}

func (s *state) save(path string) error {
	b, _ := json.MarshalIndent(s, "", "  ")
	return os.WriteFile(path, b, 0o600)
}

type setup struct {
	z       *zitadel
	st      *state
	changes int
}

func (s *setup) changed(format string, a ...any) {
	s.changes++
	fmt.Printf("  "+format+"\n", a...)
}

func runSetup(z *zitadel, statePath string) error {
	start := time.Now()
	s := &setup{z: z, st: loadState(statePath)}
	defer func() { _ = s.st.save(statePath) }()
	steps := []struct {
		name string
		fn   func() error
	}{
		{"organisation and admin", s.org},
		{"project and roles", s.project},
		{"applications", s.apps},
		{"action: roles as a flat groups claim", s.action},
		{"no self-registration", s.loginPolicy},
		{"test users", s.users},
		{"service account", s.serviceAccount},
	}
	for _, st := range steps {
		t := time.Now()
		if err := st.fn(); err != nil {
			return fmt.Errorf("%s: %w", st.name, err)
		}
		fmt.Printf("%-40s %4d ms\n", st.name, time.Since(t).Milliseconds())
	}
	if s.changes == 0 {
		fmt.Println("nothing changed")
	} else {
		fmt.Printf("%d change(s)\n", s.changes)
	}
	fmt.Printf("setup took %d ms\n", time.Since(start).Milliseconds())
	return nil
}

func (s *setup) org() error {
	var res obj
	if err := s.z.call("POST", "/v2/organizations/_search", obj{"queries": []obj{{"nameQuery": eq("Rookery")}}}, &res); err != nil {
		return err
	}
	if id := str(first(res, "result"), "id"); id != "" {
		s.st.OrgID = id
	} else {
		pw := "Rk-" + randHex(8) + "-Aa1!"
		var out obj
		err := s.z.call("POST", "/v2/organizations", obj{"name": "Rookery", "admins": []obj{{"human": obj{
			"username": "admin",
			"profile":  obj{"givenName": "Rookery", "familyName": "Admin"},
			"email":    obj{"email": "admin@rookery.test", "isVerified": true},
			"password": obj{"password": pw, "changeRequired": false},
		}}}}, &out)
		if err != nil {
			return err
		}
		s.st.OrgID = str(out, "organizationId")
		s.st.Users["admin"] = testUser{LoginName: "admin", Password: pw}
		s.changed("created organisation Rookery (%s) with the human admin", s.st.OrgID)
	}
	s.z.org = s.st.OrgID
	return nil
}

func (s *setup) ensureProject(name string) (string, error) {
	want := obj{"name": name, "projectRoleAssertion": true, "projectRoleCheck": false, "hasProjectCheck": false}
	var res obj
	if err := s.z.call("POST", "/management/v1/projects/_search", obj{"queries": []obj{{"nameQuery": eq(name)}}}, &res); err != nil {
		return "", err
	}
	if p := first(res, "result"); p != nil {
		id := str(p, "id")
		if get(p, "projectRoleAssertion") != true {
			if err := s.z.call("PUT", "/management/v1/projects/"+id, want, nil); err != nil {
				return "", err
			}
			s.changed("updated project %s", name)
		}
		return id, nil
	}
	var out obj
	if err := s.z.call("POST", "/management/v1/projects", want, &out); err != nil {
		return "", err
	}
	s.changed("created project %s", name)
	return str(out, "id"), nil
}

var roles = [][2]string{{"admin", "Rookery administrator"}, {"ops", "Operations"}, {"member", "Member"}}

func (s *setup) project() error {
	id, err := s.ensureProject("Rookery")
	if err != nil {
		return err
	}
	s.st.ProjectID = id
	for _, r := range roles {
		if err := s.ensureRole(id, r[0], r[1]); err != nil {
			return err
		}
	}
	// Another project with a role of the same name, for the cross-project checks.
	other, err := s.ensureProject("Elsewhere")
	if err != nil {
		return err
	}
	s.st.OtherProjectID = other
	return s.ensureRole(other, "ops", "Elsewhere operations")
}

func (s *setup) ensureRole(project, key, display string) error {
	var res obj
	if err := s.z.call("POST", "/management/v1/projects/"+project+"/roles/_search",
		obj{"queries": []obj{{"keyQuery": obj{"key": key, "method": "TEXT_QUERY_METHOD_EQUALS"}}}}, &res); err != nil {
		return err
	}
	if first(res, "result") != nil {
		return nil
	}
	if err := s.z.call("POST", "/management/v1/projects/"+project+"/roles", obj{"roleKey": key, "displayName": display}, nil); err != nil {
		return err
	}
	s.changed("created role %s in project %s", key, project)
	return nil
}

func (s *setup) findApp(project, name string) (obj, error) {
	var res obj
	if err := s.z.call("POST", "/management/v1/projects/"+project+"/apps/_search", obj{"queries": []obj{{"nameQuery": eq(name)}}}, &res); err != nil {
		return nil, err
	}
	a, _ := first(res, "result").(obj)
	return a, nil
}

// ensurePKCE makes a native application with PKCE and no secret, for the
// CLI and the desktop app (loopback redirect, RFC 8252).
func (s *setup) ensurePKCE(p, name, tokenType string) (string, error) {
	want := obj{
		"redirectUris": []string{redirectURI}, "postLogoutRedirectUris": []string{},
		"responseTypes": []string{"OIDC_RESPONSE_TYPE_CODE"},
		"grantTypes":    []string{"OIDC_GRANT_TYPE_AUTHORIZATION_CODE", "OIDC_GRANT_TYPE_REFRESH_TOKEN"},
		"appType":       "OIDC_APP_TYPE_NATIVE", "authMethodType": "OIDC_AUTH_METHOD_TYPE_NONE",
		"devMode": false, "accessTokenType": tokenType,
		"accessTokenRoleAssertion": true, "idTokenRoleAssertion": true, "idTokenUserinfoAssertion": true,
	}
	a, err := s.findApp(p, name)
	if err != nil {
		return "", err
	}
	if a == nil {
		body := obj{"name": name, "version": "OIDC_VERSION_1_0"}
		for k, v := range want {
			body[k] = v
		}
		var out obj
		if err := s.z.call("POST", "/management/v1/projects/"+p+"/apps/oidc", body, &out); err != nil {
			return "", err
		}
		s.changed("created PKCE application %s (%s)", name, tokenType)
		return str(out, "clientId"), nil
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
	if !jsonEqual(have, want) {
		if os.Getenv("RK6_DEBUG") != "" {
			hb, _ := json.Marshal(have)
			wb, _ := json.Marshal(want)
			fmt.Printf("have %s\nwant %s\n", hb, wb)
		}
		if err := s.z.call("PUT", "/management/v1/projects/"+p+"/apps/"+str(a, "id")+"/oidc_config", want, nil); err != nil {
			return "", err
		}
		s.changed("updated application %s", name)
	}
	return str(cfg, "clientId"), nil
}

func jsonEqual(a, b any) bool {
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	var x, y any
	_ = json.Unmarshal(ja, &x)
	_ = json.Unmarshal(jb, &y)
	return reflect.DeepEqual(x, y)
}

func (s *setup) apps() error {
	var err error
	if s.st.CLIClientID, err = s.ensurePKCE(s.st.ProjectID, "rookery-cli", "OIDC_TOKEN_TYPE_JWT"); err != nil {
		return err
	}
	if s.st.OpaqueClientID, err = s.ensurePKCE(s.st.ProjectID, "spike-opaque", "OIDC_TOKEN_TYPE_BEARER"); err != nil {
		return err
	}
	if s.st.ElsewhereClientID, err = s.ensurePKCE(s.st.OtherProjectID, "elsewhere-app", "OIDC_TOKEN_TYPE_JWT"); err != nil {
		return err
	}
	// The hub is a resource: an API application whose credentials it uses
	// for introspection. Basic auth, since Sparrow's introspection sends
	// client_secret_basic (Zitadel's other choice is a private key JWT).
	p := s.st.ProjectID
	a, err := s.findApp(p, "rookery-hub")
	if err != nil {
		return err
	}
	if a == nil {
		var out obj
		if err := s.z.call("POST", "/management/v1/projects/"+p+"/apps/api", obj{"name": "rookery-hub", "authMethodType": "API_AUTH_METHOD_TYPE_BASIC"}, &out); err != nil {
			return err
		}
		s.st.HubClientID, s.st.HubSecret = str(out, "clientId"), str(out, "clientSecret")
		s.changed("created API application rookery-hub")
	} else if s.st.HubSecret == "" {
		var out obj
		if err := s.z.call("POST", "/management/v1/projects/"+p+"/apps/"+str(a, "id")+"/api_config/_generate_client_secret", obj{}, &out); err != nil {
			return err
		}
		s.st.HubClientID, s.st.HubSecret = str(a, "apiConfig", "clientId"), str(out, "clientSecret")
		s.changed("new secret for rookery-hub (it was not in the state file)")
	}
	return nil
}

// The action puts the user's roles in the Rookery project into a flat
// "groups" claim. It must filter by project: ctx.v1.user.grants holds the
// grants of every project, so without the filter a role in any other
// project of the instance would become a group at the hub (crow's action
// does not filter; this spike shows the leak, see README). Zitadel v4.20
// passes service accounts' grants as well, so no metadata fallback.
func actionScript(project string) string {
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

func (s *setup) action() error {
	var res obj
	if err := s.z.call("POST", "/management/v1/actions/_search", obj{"queries": []obj{{"actionNameQuery": eq("rookeryGroups")}}}, &res); err != nil {
		return err
	}
	script := actionScript(s.st.ProjectID)
	body := obj{"name": "rookeryGroups", "script": script, "timeout": "10s", "allowedToFail": true}
	var id string
	if a := first(res, "result"); a == nil {
		var out obj
		if err := s.z.call("POST", "/management/v1/actions", body, &out); err != nil {
			return err
		}
		id = str(out, "id")
		s.changed("created action rookeryGroups")
	} else {
		id = str(a, "id")
		if str(a, "script") != script {
			if err := s.z.call("PUT", "/management/v1/actions/"+id, body, nil); err != nil {
				return err
			}
			s.changed("updated action rookeryGroups")
		}
	}
	// Flow 2, complement token: trigger 4 before userinfo and introspection,
	// 5 before a JWT access token is made.
	var flow obj
	if err := s.z.call("GET", "/management/v1/flows/2", nil, &flow); err != nil {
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
			if err := s.z.call("POST", "/management/v1/flows/2/trigger/"+trig, obj{"actionIds": []string{id}}, nil); err != nil {
				return err
			}
			s.changed("attached rookeryGroups to trigger %s", trig)
		}
	}
	return nil
}

func (s *setup) loginPolicy() error {
	var res obj
	if err := s.z.call("GET", "/admin/v1/policies/login", nil, &res); err != nil {
		return err
	}
	pol, _ := get(res, "policy").(obj)
	if pol["allowRegister"] != true {
		return nil
	}
	delete(pol, "details")
	delete(pol, "isDefault")
	pol["allowRegister"] = false
	if err := s.z.call("PUT", "/admin/v1/policies/login", pol, nil); err != nil {
		return err
	}
	s.changed("turned off self-registration")
	return nil
}

func (s *setup) findUser(name string) (obj, error) {
	var res obj
	err := s.z.call("POST", "/management/v1/users/_search",
		obj{"queries": []obj{{"userNameQuery": obj{"userName": name, "method": "TEXT_QUERY_METHOD_EQUALS"}}}}, &res)
	u, _ := first(res, "result").(obj)
	return u, err
}

// grant gives user exactly these roles in project.
func (s *setup) grant(user, project string, want []string) error {
	sort.Strings(want)
	var res obj
	if err := s.z.call("POST", "/management/v1/users/grants/_search", obj{"queries": []obj{
		{"userIdQuery": obj{"userId": user}}, {"projectIdQuery": obj{"projectId": project}}}}, &res); err != nil {
		return err
	}
	g := first(res, "result")
	if g == nil {
		if err := s.z.call("POST", "/management/v1/users/"+user+"/grants", obj{"projectId": project, "roleKeys": want}, nil); err != nil {
			return err
		}
		s.changed("granted %v to %s", want, user)
		return nil
	}
	var have []string
	for _, r := range get(g, "roleKeys").([]any) {
		have = append(have, r.(string))
	}
	sort.Strings(have)
	if !reflect.DeepEqual(have, want) {
		if err := s.z.call("PUT", "/management/v1/users/"+user+"/grants/"+str(g, "id"), obj{"roleKeys": want}, nil); err != nil {
			return err
		}
		s.changed("set the roles of %s to %v", user, want)
	}
	return nil
}

func (s *setup) users() error {
	for _, u := range []struct {
		name  string
		roles []string
	}{{"alice", []string{"ops", "member"}}, {"bob", []string{"member"}}} {
		cur := s.st.Users[u.name]
		found, err := s.findUser(u.name)
		if err != nil {
			return err
		}
		if found == nil {
			if cur.Password == "" {
				cur.Password = "Rk-" + randHex(8) + "-Aa1!"
			}
			var out obj
			if err := s.z.call("POST", "/management/v1/users/human/_import", obj{
				"userName": u.name,
				"profile":  obj{"firstName": u.name, "lastName": "Tester", "displayName": u.name + " Tester", "preferredLanguage": "en"},
				"email":    obj{"email": u.name + "@rookery.test", "isEmailVerified": true},
				"password": cur.Password, "passwordChangeRequired": false,
			}, &out); err != nil {
				return err
			}
			cur.ID = str(out, "userId")
			s.changed("created test user %s", u.name)
		} else {
			cur.ID = str(found, "id")
			if cur.Password == "" {
				cur.Password = "Rk-" + randHex(8) + "-Aa1!"
				if err := s.z.call("POST", "/management/v1/users/"+cur.ID+"/password", obj{"password": cur.Password, "noChangeRequired": true}, nil); err != nil {
					return err
				}
				s.changed("reset the password of %s (it was not in the state file)", u.name)
			}
		}
		var me obj
		if err := s.z.call("GET", "/management/v1/users/"+cur.ID, nil, &me); err != nil {
			return err
		}
		cur.LoginName = str(me, "user", "preferredLoginName")
		cur.Roles = u.roles
		if err := s.grant(cur.ID, s.st.ProjectID, u.roles); err != nil {
			return err
		}
		if u.name == "bob" { // ops, but in the other project only
			if err := s.grant(cur.ID, s.st.OtherProjectID, []string{"ops"}); err != nil {
				return err
			}
		}
		s.st.Users[u.name] = cur
	}
	return nil
}

// A service account with a personal access token (opaque), the way
// automation reaches the hub, and a client secret for the client
// credentials grant.
func (s *setup) serviceAccount() error {
	u, err := s.findUser("rk-ci")
	if err != nil {
		return err
	}
	id := str(u, "id")
	if u == nil {
		var out obj
		if err := s.z.call("POST", "/management/v1/users/machine", obj{"userName": "rk-ci", "name": "Rookery CI", "accessTokenType": "ACCESS_TOKEN_TYPE_BEARER"}, &out); err != nil {
			return err
		}
		id = str(out, "userId")
		s.changed("created service account rk-ci")
	}
	s.st.ServiceUserID = id
	if err := s.grant(id, s.st.ProjectID, []string{"ops"}); err != nil {
		return err
	}
	if s.st.ServicePAT == "" {
		var out obj
		if err := s.z.call("POST", "/management/v1/users/"+id+"/pats", obj{"expirationDate": time.Now().AddDate(0, 0, 2).UTC().Format(time.RFC3339)}, &out); err != nil {
			return err
		}
		s.st.ServicePAT = str(out, "token")
		s.changed("made a personal access token for rk-ci")
	}
	if s.st.ServiceCS == "" {
		var out obj
		if err := s.z.call("PUT", "/management/v1/users/"+id+"/secret", obj{}, &out); err != nil {
			return err
		}
		s.st.ServiceClientID, s.st.ServiceCS = str(out, "clientId"), str(out, "clientSecret")
		s.changed("made a client secret for rk-ci")
	}
	return nil
}

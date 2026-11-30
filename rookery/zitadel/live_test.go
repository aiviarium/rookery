package zitadel

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aiviarium/rookery/platform/api"
)

// TestLiveZitadel runs the setup and the people's management against a
// real Zitadel v4, when ROOKERY_TEST_ZITADEL names its issuer and
// ROOKERY_TEST_ZITADEL_KEY the setup account's key (TestInstallOverSSH
// covers the installed server).
func TestLiveZitadel(t *testing.T) {
	issuer, keyFile := os.Getenv("ROOKERY_TEST_ZITADEL"), os.Getenv("ROOKERY_TEST_ZITADEL_KEY")
	if issuer == "" || keyFile == "" {
		t.Skip("ROOKERY_TEST_ZITADEL and ROOKERY_TEST_ZITADEL_KEY are not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	dir := t.TempDir()
	hc := &http.Client{Timeout: 20 * time.Second}
	o := Options{Issuer: issuer, HTTP: hc, SetupKeyFile: keyFile, SecretsDir: dir, AdminEmail: "admin@example.com",
		RedirectURIs: []string{"http://127.0.0.1:8765/callback"}}
	r, err := Setup(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	if r2, err := Setup(ctx, o); err != nil || r2.Changes != 0 {
		t.Fatalf("the second run: %v, %d changes", err, r2.Changes)
	}
	u, err := NewUsers(issuer, r.OrgID, r.ProjectID, filepath.Join(dir, UsersKeyFile), hc)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := u.Account(ctx, r.AdminUserID)
	if err != nil {
		t.Fatal(err)
	}
	if admin.Email != "admin@example.com" || admin.Login == "" || admin.Name == "" || admin.Name == admin.Subject || admin.State != api.AccountActive {
		t.Fatalf("the admin: %+v", admin)
	}
	email := fmt.Sprintf("ada-%d@example.com", time.Now().UnixNano())
	inv, err := u.Invite(ctx, api.Invite{Email: email, Name: "Ada Lovelace"})
	if err != nil {
		t.Fatal(err)
	}
	if inv.Account.Name != "Ada Lovelace" || inv.Account.Email != email || inv.Account.State != api.AccountInitial ||
		!strings.HasPrefix(inv.Link, issuer+"/ui/v2/login/verify?") || !strings.Contains(inv.Link, "code=") {
		t.Fatalf("invited: %+v", inv)
	}
	if _, err := u.Invite(ctx, api.Invite{Email: email, Name: "Ada Again"}); !errors.Is(err, api.ErrExists) {
		t.Fatalf("invited twice: %v", err)
	}
	var found bool
	for after := ""; ; {
		as, next, err := u.Accounts(ctx, 2, after)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range as {
			found = found || a.Subject == inv.Account.Subject
			if a.Login == UsersAccount || strings.HasPrefix(a.Login, UsersAccount+"@") {
				t.Fatalf("the machine user is listed: %+v", a)
			}
		}
		if next == "" {
			break
		}
		after = next
	}
	if !found {
		t.Fatal("the invited person is not listed")
	}
	if a, err := u.SetActive(ctx, inv.Account.Subject, false); err != nil || a.State != api.AccountInactive {
		t.Fatalf("deactivating someone who has not set up: %+v %v", a, err)
	}
	link, err := u.ResetPassword(ctx, r.AdminUserID, false)
	if err != nil || !strings.Contains(link, "/ui/v2/login/password/set?") {
		t.Fatalf("reset: %q %v", link, err)
	}
	if a, err := u.SetActive(ctx, r.AdminUserID, false); err != nil || a.State != api.AccountInactive {
		t.Fatalf("deactivate: %+v %v", a, err)
	}
	if a, err := u.SetActive(ctx, r.AdminUserID, true); err != nil || a.State != api.AccountActive {
		t.Fatalf("reactivate: %+v %v", a, err)
	}
	// Mailed: Zitadel takes the template and answers no link.
	mailed, err := u.Invite(ctx, api.Invite{Email: "m-" + email, Name: "Mo", Mail: true})
	if err != nil || mailed.Link != "" {
		t.Fatalf("a mailed invite: %+v %v", mailed, err)
	}
	if link, err := u.ResetPassword(ctx, mailed.Account.Subject, true); err != nil || link != "" {
		t.Fatalf("a mailed reset: %q %v", link, err)
	}
	if err := u.Remove(ctx, mailed.Account.Subject); err != nil {
		t.Fatal(err)
	}
	if err := u.Remove(ctx, inv.Account.Subject); err != nil {
		t.Fatal(err)
	}
	if _, err := u.Account(ctx, inv.Account.Subject); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("removed, still there: %v", err)
	}
}

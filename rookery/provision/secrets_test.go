package provision_test

import (
	"reflect"
	"testing"

	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/provision/fakeansible"
)

func demoCatalogue(t *testing.T) provision.Catalogue {
	t.Helper()
	p, err := fakeansible.Demo()
	if err != nil {
		t.Fatal(err)
	}
	return provision.NewCatalogue(map[string]*provision.Plugin{"demo": p})
}

func use(token any, set bool, secrets ...string) provision.Profile {
	cfg := map[string]any{}
	if set {
		cfg["token"] = token
	}
	return provision.Profile{Type: "nest", Features: []provision.FeatureUse{{Feature: "demo/thing", Config: cfg, Secrets: secrets}}}
}

func TestSplitSecrets(t *testing.T) {
	c := demoCatalogue(t)
	if got := c.SecretFields("demo/thing"); !reflect.DeepEqual(got, map[string]bool{"token": true}) {
		t.Fatalf("secret fields: %v", got)
	}

	// A value sets it, and leaves the profile without it.
	p, ch, err := provision.SplitSecrets(use("abc", true), provision.Profile{}, c)
	if err != nil || len(p.Features[0].Config) != 0 || !reflect.DeepEqual(p.Features[0].Secrets, []string{"token"}) ||
		!reflect.DeepEqual(ch, []provision.SecretChange{{Feature: "demo/thing", Field: "token", Value: "abc"}}) {
		t.Fatalf("set: %+v %+v %v", p, ch, err)
	}
	// Left out, it is kept, with nothing to change.
	prev := use(nil, false, "token")
	p, ch, err = provision.SplitSecrets(use(nil, false), prev, c)
	if err != nil || !reflect.DeepEqual(p.Features[0].Secrets, []string{"token"}) || len(ch) != 0 {
		t.Fatalf("kept: %+v %+v %v", p, ch, err)
	}
	// What the caller says of Secrets is ignored: it is Rookery's to set.
	p, _, err = provision.SplitSecrets(use(nil, false, "token"), provision.Profile{}, c)
	if err != nil || len(p.Features[0].Secrets) != 0 {
		t.Fatalf("a claimed secret: %+v %v", p, err)
	}
	// An empty value clears it.
	p, ch, err = provision.SplitSecrets(use("", true), prev, c)
	if err != nil || len(p.Features[0].Secrets) != 0 ||
		!reflect.DeepEqual(ch, []provision.SecretChange{{Feature: "demo/thing", Field: "token", Clear: true}}) {
		t.Fatalf("cleared: %+v %+v %v", p, ch, err)
	}
	// Clearing what was never set changes nothing.
	if _, ch, err = provision.SplitSecrets(use("", true), provision.Profile{}, c); err != nil || len(ch) != 0 {
		t.Fatalf("cleared but unset: %+v %v", ch, err)
	}
	// A profile that drops the feature forgets its secrets.
	p, ch, err = provision.SplitSecrets(provision.Profile{Type: "nest"}, prev, c)
	if err != nil || len(p.Features) != 0 ||
		!reflect.DeepEqual(ch, []provision.SecretChange{{Feature: "demo/thing", Field: "token", Clear: true}}) {
		t.Fatalf("dropped: %+v %+v %v", p, ch, err)
	}
	// A secret is text.
	if _, _, err = provision.SplitSecrets(use(true, true), provision.Profile{}, c); err == nil {
		t.Fatal("a secret that is a boolean")
	}
	// A check sees a stored secret as given, so that a required one is not asked for again.
	if probs := provision.Check(use(nil, false, "token"), c); len(probs) != 0 {
		t.Fatalf("check: %v", probs)
	}
}

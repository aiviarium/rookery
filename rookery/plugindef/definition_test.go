package plugindef_test

import (
	"os"
	"strings"
	"testing"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/schema"

	"github.com/aiviarium/rookery/rookery/plugindef"
)

// A definition stored before rookery.plugin@2, with the platform's fields
// (collections, webhooks and the rest, empty) still in it, decodes: the
// fields are tombstones now. testdata/docker-before-2.cbor is the docker
// plugin's definition as the release before evaluated it.
func TestDefinitionStoredBeforeDecodes(t *testing.T) {
	b, err := os.ReadFile("testdata/docker-before-2.cbor")
	if err != nil {
		t.Fatal(err)
	}
	d, err := plugindef.DecodeDefinition(b)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := d.Feature("engine"); !ok {
		t.Fatalf("features: %+v", d.Features)
	}
	again, err := d.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := plugindef.DecodeDefinition(again); err != nil {
		t.Fatalf("encoded again: %v", err)
	}
}

// TestSecretInConfigRefused: a feature config field still marked
// the password format is refused, and the secret belongs under secrets.
func TestSecretInConfigRefused(t *testing.T) {
	token := plugindef.ConfigField("token", schema.Optional(schema.Named(schema.TypeString)), "Token", nil)
	b, err := cbor.AppendValue(nil, map[string]any{"format": "password"})
	if err != nil {
		t.Fatal(err)
	}
	token.Annotations["sparrow.constraints"] = b
	d := &plugindef.Definition{Features: []plugindef.Feature{{
		ID: "thing", Label: "Thing", HostTypes: []string{"nest"},
		Facet: plugindef.FeatureFacet("demo.thing", "1.0.0", token),
	}}}
	enc, err := d.Encode()
	if err != nil {
		t.Fatal(err)
	}
	_, err = plugindef.DecodeDefinition(enc)
	if err == nil || !strings.Contains(err.Error(), "a secret is declared under secrets, not in config: token") {
		t.Fatalf("a secret in config: %v", err)
	}
}

// TestSecrets: a feature's declared secrets are in its definition, with
// their files and modes, and its config has no secret field.
func TestSecrets(t *testing.T) {
	d := &plugindef.Definition{Features: []plugindef.Feature{{
		ID: "thing", Label: "Thing", HostTypes: []string{"nest"},
		Facet:   plugindef.FeatureFacet("demo.thing", "1.0.0", plugindef.ConfigField("greeting", schema.Named(schema.TypeString), "Greeting", "hi")),
		Secrets: []plugindef.FeatureSecret{{Name: "token", Label: "Token", Help: "A token.", File: "~/.config/demo/token", Mode: "0600"}},
	}}}
	b, err := d.Encode()
	if err != nil {
		t.Fatal(err)
	}
	got, err := plugindef.DecodeDefinition(b)
	if err != nil {
		t.Fatal(err)
	}
	f, ok := got.Feature("thing")
	if !ok || len(f.Secrets) != 1 || f.Secrets[0].Name != "token" || f.Secrets[0].File != "~/.config/demo/token" || f.Secrets[0].Mode != "0600" {
		t.Fatalf("the secrets: %+v", f.Secrets)
	}
}

// TestSecretsArePluginWide: a secret's task variable is named for the plugin
// and the secret only, so two features may not declare one name, and no
// secret may share a name with a config field of any feature of the plugin.
func TestSecretsArePluginWide(t *testing.T) {
	encode := func(t *testing.T, d *plugindef.Definition) []byte {
		t.Helper()
		b, err := d.Encode()
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	feature := func(id string, fields ...schema.Field) plugindef.Feature {
		return plugindef.Feature{ID: id, Label: strings.ToUpper(id), HostTypes: []string{"nest"},
			Facet: plugindef.FeatureFacet("demo."+id, "1.0.0", fields...)}
	}
	token := func() plugindef.FeatureSecret {
		return plugindef.FeatureSecret{Name: "token", Label: "Token", Mode: "0600"}
	}

	one, two := feature("one"), feature("two")
	one.Secrets, two.Secrets = []plugindef.FeatureSecret{token()}, []plugindef.FeatureSecret{token()}
	_, err := plugindef.DecodeDefinition(encode(t, &plugindef.Definition{Features: []plugindef.Feature{one, two}}))
	if err == nil || !strings.Contains(err.Error(), "one and two both declare the secret token") {
		t.Fatalf("two features declaring one secret name: %v", err)
	}

	one, two = feature("one", plugindef.ConfigField("token", schema.Optional(schema.Named(schema.TypeString)), "Token", nil)), feature("two")
	two.Secrets = []plugindef.FeatureSecret{token()}
	_, err = plugindef.DecodeDefinition(encode(t, &plugindef.Definition{Features: []plugindef.Feature{one, two}}))
	if err == nil || !strings.Contains(err.Error(), "the secret token of two is a config field of one") {
		t.Fatalf("a secret that is another feature's config field: %v", err)
	}
}

package plugindef_test

import (
	"bytes"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/aiviarium/rookery/rookery/plugindef"
)

func signedBy(t *testing.T, typ string, files map[string][]byte, digest []byte) (pub string, key *plugindef.SigningKey) {
	t.Helper()
	priv, pub, err := plugindef.NewKey(typ)
	if err != nil {
		t.Fatal(err)
	}
	key, err = plugindef.ParsePrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	if key.Public() != pub {
		t.Fatalf("the key reads as %s, made as %s", key.Public(), pub)
	}
	sig, err := plugindef.Sign(key, digest)
	if err != nil {
		t.Fatal(err)
	}
	files[plugindef.SignatureFile] = sig
	return pub, key
}

func TestSignatures(t *testing.T) {
	for _, typ := range []string{plugindef.Hybrid, plugindef.Ed25519} {
		t.Run(typ, func(t *testing.T) {
			files := map[string][]byte{"plugin.json": []byte(`{"id":"x"}`), "plugin.ts": []byte("export default 1\n"), "scripts/x.sh": []byte("echo\n")}
			d := plugindef.Digest(files["plugin.json"], []byte{1, 2}, files)
			if _, err := plugindef.Signer(files, d); !errors.Is(err, plugindef.ErrUnsigned) {
				t.Fatalf("unsigned: %v", err)
			}
			pub, _ := signedBy(t, typ, files, d)
			id, err := plugindef.KeyID(pub)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(plugindef.Digest(files["plugin.json"], []byte{1, 2}, files), d) {
				t.Fatal("the digest covers plugin.sig")
			}
			if s, err := plugindef.Signer(files, d); err != nil || s != id {
				t.Fatalf("signed: %q %v, want %s", s, err, id)
			}

			// A file, the definition or a file's name changing changes the digest.
			for name, other := range map[string][]byte{
				"a file":         plugindef.Digest(files["plugin.json"], []byte{1, 2}, with(files, "scripts/x.sh", "echo hi\n")),
				"the definition": plugindef.Digest(files["plugin.json"], []byte{1, 3}, files),
				"a new file":     plugindef.Digest(files["plugin.json"], []byte{1, 2}, with(files, "tasks/y.yml", "")),
			} {
				if _, err := plugindef.Signer(files, other); err == nil || !strings.Contains(err.Error(), "does not match") {
					t.Fatalf("%s changed: %v", name, err)
				}
			}

			// Trust: none trusts anything; otherwise only a good signature by a
			// key of the list, of the signer's own type.
			_, ed2, _ := plugindef.NewKey(plugindef.Ed25519)
			_, hy2, _ := plugindef.NewKey(plugindef.Hybrid)
			if s, why := plugindef.Trusted(nil, files, d); s != id || why != "" {
				t.Fatalf("no keys: %q %q", s, why)
			}
			if _, why := plugindef.Trusted([]string{ed2, hy2, pub}, files, d); why != "" {
				t.Fatalf("a trusted key: %q", why)
			}
			if _, why := plugindef.Trusted([]string{ed2, hy2}, files, d); !strings.Contains(why, "is not one") {
				t.Fatalf("other keys: %q", why)
			}
			delete(files, plugindef.SignatureFile)
			if _, why := plugindef.Trusted([]string{pub}, files, d); !strings.Contains(why, "not signed") {
				t.Fatalf("unsigned: %q", why)
			}
		})
	}
}

// A source may trust a hybrid key by its short form, and an Ed25519 key
// does not trust a hybrid signer or the other way round.
func TestTrustByShortForm(t *testing.T) {
	files := map[string][]byte{"plugin.json": []byte(`{"id":"x"}`)}
	d := plugindef.Digest(files["plugin.json"], nil, files)
	pub, _ := signedBy(t, plugindef.Hybrid, files, d)
	short, err := plugindef.KeyID(pub)
	if err != nil || !strings.HasPrefix(short, "mldsa65-ed25519:sha256:") || len(short) != len("mldsa65-ed25519:sha256:")+64 {
		t.Fatalf("short form: %q %v", short, err)
	}
	if _, why := plugindef.Trusted([]string{short}, files, d); why != "" {
		t.Fatalf("trust by the short form: %q", why)
	}
	if _, why := plugindef.Trusted([]string{strings.ToUpper(short)}, files, d); why != "" {
		// Upper case is not the short form: it must not parse.
		t.Logf("upper case: %q", why)
	}
	if _, err := plugindef.ParseKey(strings.ToUpper(short)); err == nil {
		t.Fatal("an upper-case short form parsed")
	}
	// The Ed25519 key made from nothing of the hybrid one never matches.
	_, ed, _ := plugindef.NewKey(plugindef.Ed25519)
	if _, why := plugindef.Trusted([]string{ed}, files, d); why == "" {
		t.Fatal("an Ed25519 entry trusted a hybrid signer")
	}
}

// A signature of one type does not verify as the other, a half-valid
// hybrid signature fails, and an unknown key type counts as unsigned.
func TestSignatureTypes(t *testing.T) {
	files := map[string][]byte{"plugin.json": []byte(`{"id":"x"}`)}
	d := plugindef.Digest(files["plugin.json"], nil, files)
	signedBy(t, plugindef.Hybrid, files, d)
	hybridSig := files[plugindef.SignatureFile]

	edFiles := map[string][]byte{"plugin.json": files["plugin.json"]}
	signedBy(t, plugindef.Ed25519, edFiles, d)
	_, edSig, _ := strings.Cut(strings.TrimSpace(string(edFiles[plugindef.SignatureFile])), " ")
	hybridKey, _, _ := strings.Cut(string(hybridSig), " ")

	// The hybrid key with an Ed25519 signature.
	bent := map[string][]byte{"plugin.json": files["plugin.json"], plugindef.SignatureFile: []byte(hybridKey + " " + edSig + "\n")}
	if _, err := plugindef.Signer(bent, d); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("a hybrid key with an Ed25519 signature: %v", err)
	}
	// A hybrid signature with a bit of either half flipped.
	_, sig64, _ := strings.Cut(strings.TrimSpace(string(hybridSig)), " ")
	raw, _ := base64.StdEncoding.DecodeString(sig64)
	for _, at := range []int{10, len(raw) - 10} {
		c := bytes.Clone(raw)
		c[at] ^= 1
		bent[plugindef.SignatureFile] = []byte(hybridKey + " " + base64.StdEncoding.EncodeToString(c) + "\n")
		if _, err := plugindef.Signer(bent, d); err == nil || !strings.Contains(err.Error(), "does not match") {
			t.Fatalf("a flipped bit at %d: %v", at, err)
		}
	}
	// The signature on another digest.
	if _, err := plugindef.Signer(files, plugindef.Digest(nil, []byte{1}, nil)); err == nil {
		t.Fatal("a hybrid signature of another digest verified")
	}
	// An unknown key type is unsigned, and a source that trusts keys refuses it.
	bent[plugindef.SignatureFile] = []byte("slh-dsa:AAAA " + sig64 + "\n")
	if _, err := plugindef.Signer(bent, d); !errors.Is(err, plugindef.ErrUnsigned) {
		t.Fatalf("an unknown key type: %v", err)
	}
	_, ed, _ := plugindef.NewKey(plugindef.Ed25519)
	if _, why := plugindef.Trusted([]string{ed}, bent, d); !strings.Contains(why, "not signed") {
		t.Fatalf("an unknown key type, trusted source: %q", why)
	}
	// A short form cannot check a signature.
	short, _ := plugindef.KeyID(hybridKey)
	bent[plugindef.SignatureFile] = []byte(short + " " + sig64 + "\n")
	if _, err := plugindef.Signer(bent, d); err == nil || errors.Is(err, plugindef.ErrUnsigned) {
		t.Fatalf("a short form in plugin.sig: %v", err)
	}
}

func TestKeys(t *testing.T) {
	for _, typ := range []string{plugindef.Hybrid, plugindef.Ed25519} {
		_, pub, err := plugindef.NewKey(typ)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := plugindef.ParseKey(pub); err != nil || got != pub {
			t.Fatalf("%s: %q %v", abbr(pub), abbr(got), err)
		}
		for _, bad := range []string{"", typ + ":", typ + ":AAAA", strings.TrimPrefix(pub, typ+":"), "rsa:" + pub[len(typ)+1:], pub + "AA"} {
			if _, err := plugindef.ParseKey(bad); err == nil {
				t.Fatalf("%q parsed", abbr(bad))
			}
		}
		if _, err := plugindef.ParsePrivateKey([]byte(pub)); err == nil {
			t.Fatal("a public key read as a private one")
		}
	}
	if _, _, err := plugindef.NewKey("rsa"); err == nil {
		t.Fatal("a key of an unknown type was made")
	}
	if _, pub, err := plugindef.NewKey(""); err != nil || !strings.HasPrefix(pub, "mldsa65-ed25519:") {
		t.Fatalf("the default key: %v", err)
	}
}

func abbr(s string) string {
	if len(s) > 40 {
		return s[:40] + "..."
	}
	return s
}

func TestReadFiles(t *testing.T) {
	fsys := fstest.MapFS{
		"p/plugin.json":          {Data: []byte("{}")},
		"p/scripts/a.sh":         {Data: []byte("a")},
		"p/node_modules/x/x.js":  {Data: []byte("x")},
		"p/.git/HEAD":            {Data: []byte("h")},
		"p/target/debug/out.bin": {Data: []byte("o")},
	}
	got, err := plugindef.ReadFiles(fsys, "p")
	if err != nil || len(got) != 2 || string(got["scripts/a.sh"]) != "a" || got["plugin.json"] == nil {
		t.Fatalf("%v %v", got, err)
	}
}

func with(files map[string][]byte, name, data string) map[string][]byte {
	out := map[string][]byte{}
	for k, v := range files {
		out[k] = v
	}
	out[name] = []byte(data)
	return out
}

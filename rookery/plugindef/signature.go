package plugindef

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"

	"github.com/aiviarium/sparrow/go/hybridsig"
)

// A plugin's digest and its signature.
//
// The digest covers the manifest, the evaluated definition and every
// file of the plugin's folder but its signature. A review shows it,
// install and accept take it, and an author signs it: plugin.sig in the
// folder holds one line, the signer's public key and a signature of the
// digest, Ed25519 or Sparrow's composite mldsa65-ed25519. A source that
// trusts keys installs only plugins one of them signed.

// SignatureFile is the file in a plugin's folder that holds its
// signature. The digest leaves it out.
const SignatureFile = "plugin.sig"

// KeyPrefix starts an Ed25519 public key's text, and HybridPrefix a
// composite mldsa65-ed25519 one.
const (
	KeyPrefix    = "ed25519:"
	HybridPrefix = hybridsig.Name + ":"
	// hybridShort starts the short form of a hybrid key, which a source
	// may trust: the SHA-256 of its 1984 bytes, in lowercase hex.
	hybridShort = HybridPrefix + "sha256:"
)

// Key types, for NewKey.
const (
	Ed25519 = "ed25519"
	Hybrid  = hybridsig.Name
)

// signed is what an Ed25519 signature signs: this, then the digest. A
// hybrid signature signs the digest with this, less the zero byte, as
// its context.
const signed = "rookery plugin digest\x00"

const hybridContext = "rookery plugin digest"

// Digest names what a review shows, an install accepts and an author
// signs: the manifest, the encoded definition and the plugin's files
// by path, without its signature.
func Digest(manifest, definition []byte, files map[string][]byte) []byte {
	h := sha256.New()
	fmt.Fprintf(h, "%d\x00", len(manifest))
	h.Write(manifest)
	fmt.Fprintf(h, "%d\x00", len(definition))
	h.Write(definition)
	names := make([]string, 0, len(files))
	for n := range files {
		if n != SignatureFile {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	for _, n := range names {
		fmt.Fprintf(h, "%s\x00%d\x00", n, len(files[n]))
		h.Write(files[n])
	}
	return h.Sum(nil)
}

// skipped are folders that are never part of a plugin.
var skipped = map[string]bool{".git": true, "node_modules": true, "target": true}

// Skipped says a folder of this name is never part of a plugin.
func Skipped(name string) bool { return skipped[name] }

// ReadFiles reads every regular file below root, by its path under root,
// leaving out the folders Skipped names.
func ReadFiles(fsys fs.FS, root string) (map[string][]byte, error) {
	out := map[string][]byte{}
	err := fs.WalkDir(fsys, root, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if skipped[d.Name()] && name != root {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		b, err := fs.ReadFile(fsys, name)
		if err != nil {
			return err
		}
		rel := name
		if root != "." {
			rel = strings.TrimPrefix(strings.TrimPrefix(name, root), "/")
		}
		out[rel] = b
		return nil
	})
	return out, err
}

// A public key's text is ed25519:<base64 of 32 bytes>, or
// mldsa65-ed25519:<base64 of 1984 bytes>. A source may also trust a
// hybrid key by its short form, mldsa65-ed25519:sha256:<hex>.

// hybridID is the short form of a hybrid key's bytes.
func hybridID(pub []byte) string {
	h := sha256.Sum256(pub)
	return hybridShort + hex.EncodeToString(h[:])
}

type publicKey struct {
	ed     ed25519.PublicKey
	hybrid *hybridsig.PublicKey
	// short is the hash of a key written in the short form, which only
	// trusts.
	short string
}

func (k publicKey) text() string {
	switch {
	case k.ed != nil:
		return KeyPrefix + base64.StdEncoding.EncodeToString(k.ed)
	case k.hybrid != nil:
		return HybridPrefix + base64.StdEncoding.EncodeToString(k.hybrid.Bytes())
	}
	return hybridShort + k.short
}

// id says which key it is, in a form that equals another's of the same key
// however it was written: an Ed25519 key's text, a hybrid key's short form.
func (k publicKey) id() string {
	if k.hybrid != nil {
		return hybridID(k.hybrid.Bytes())
	}
	return k.text()
}

// errKeyType is parse's error for a type it doesn't know.
var errKeyType = errors.New("an unknown key type")

func parse(s string) (publicKey, error) {
	s = strings.TrimSpace(s)
	bad := func() (publicKey, error) {
		return publicKey{}, fmt.Errorf("%q is not a public key; one reads %s and 44 characters of base64, %s and the base64 of 1984 bytes, or %s and 64 hex digits", abbrev(s), KeyPrefix, HybridPrefix, hybridShort)
	}
	switch {
	case strings.HasPrefix(s, hybridShort):
		h := strings.TrimPrefix(s, hybridShort)
		if b, err := hex.DecodeString(h); err != nil || len(b) != sha256.Size || strings.ToLower(h) != h {
			return bad()
		}
		return publicKey{short: h}, nil
	case strings.HasPrefix(s, HybridPrefix):
		b, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(s, HybridPrefix))
		if err != nil {
			return bad()
		}
		pub, err := hybridsig.ParsePublicKey(b)
		if err != nil {
			return bad()
		}
		return publicKey{hybrid: pub}, nil
	case strings.HasPrefix(s, KeyPrefix):
		b, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(s, KeyPrefix))
		if err != nil || len(b) != ed25519.PublicKeySize {
			return bad()
		}
		return publicKey{ed: b}, nil
	}
	if name, _, ok := strings.Cut(s, ":"); ok && name != "" && !strings.ContainsAny(name, " \t") {
		return publicKey{}, fmt.Errorf("%q: %w", abbrev(s), errKeyType)
	}
	return bad()
}

func abbrev(s string) string {
	if len(s) > 60 {
		return s[:57] + "..."
	}
	return s
}

// ParseKey checks a public key's text, Ed25519, hybrid or the short form
// of a hybrid key, and answers it written one way: what a source stores
// as trusted. The same key in its full and its short form is the same
// KeyID.
func ParseKey(s string) (string, error) {
	k, err := parse(s)
	if err != nil {
		return "", err
	}
	return k.text(), nil
}

// KeyID names a public key the same way however its text is written: an
// Ed25519 key by its text, a hybrid key by its short form.
func KeyID(s string) (string, error) {
	k, err := parse(s)
	if err != nil {
		return "", err
	}
	return k.id(), nil
}

// SigningKey is a key that signs plugins: Ed25519 or hybrid.
type SigningKey struct {
	ed     ed25519.PrivateKey
	hybrid *hybridsig.PrivateKey
}

// Public is the key's public text, as a source trusts it.
func (k *SigningKey) Public() string {
	if k.hybrid != nil {
		return publicKey{hybrid: k.hybrid.PublicKey()}.text()
	}
	pub, _ := k.ed.Public().(ed25519.PublicKey)
	return publicKey{ed: pub}.text()
}

// Sign is the plugin.sig of a digest, signed with key.
func Sign(key *SigningKey, digest []byte) ([]byte, error) {
	var sig []byte
	if key.hybrid != nil {
		var err error
		if sig, err = key.hybrid.Sign(digest, hybridContext); err != nil {
			return nil, err
		}
	} else {
		sig = ed25519.Sign(key.ed, append([]byte(signed), digest...))
	}
	return []byte(key.Public() + " " + base64.StdEncoding.EncodeToString(sig) + "\n"), nil
}

// ErrUnsigned is Signer's error for a plugin without plugin.sig, or whose
// plugin.sig names a key type this release doesn't know.
var ErrUnsigned = errors.New("it is not signed")

// Signer checks a plugin's plugin.sig against its digest and answers
// the key that signed it, as KeyID names it. ErrUnsigned when there is no
// signature, or its key is of a type unknown here.
func Signer(files map[string][]byte, digest []byte) (string, error) {
	b, ok := files[SignatureFile]
	if !ok {
		return "", ErrUnsigned
	}
	key, sig, _ := strings.Cut(strings.TrimSpace(string(b)), " ")
	pub, err := parse(key)
	if errors.Is(err, errKeyType) {
		return "", ErrUnsigned
	}
	if err != nil {
		return "", fmt.Errorf("its %s: %w", SignatureFile, err)
	}
	raw, err := base64.StdEncoding.DecodeString(sig)
	good := err == nil
	switch {
	case !good:
	case pub.ed != nil:
		good = ed25519.Verify(pub.ed, append([]byte(signed), digest...), raw)
	case pub.hybrid != nil:
		good = hybridsig.Verify(pub.hybrid, digest, raw, hybridContext)
	default:
		return "", fmt.Errorf("its %s names a key by its hash, which cannot check a signature; it needs the whole key", SignatureFile)
	}
	if !good {
		return "", fmt.Errorf("its %s does not match it: it changed after %s signed it, or was signed with another release's SDK", SignatureFile, abbrev(key))
	}
	return pub.id(), nil
}

// Trusted says whether a plugin may be installed from a source that
// trusts keys: any plugin when it trusts none, otherwise only one that
// one of them signed, with a key of its own type. When not, it says why.
func Trusted(keys []string, files map[string][]byte, digest []byte) (signer string, why string) {
	signer, err := Signer(files, digest)
	if len(keys) == 0 {
		return signer, ""
	}
	if err != nil {
		return "", "the source installs only plugins signed by a key it trusts, and " + err.Error()
	}
	for _, k := range keys {
		if id, err := KeyID(k); err == nil && id == signer {
			return signer, ""
		}
	}
	return signer, "the source installs only plugins signed by a key it trusts, and " + signer + " is not one"
}

// NewKey makes a signing key of type Ed25519 or Hybrid ("" is Hybrid), as
// a PEM file's contents, and its public key's text.
func NewKey(typ string) (private []byte, public string, err error) {
	switch typ {
	case "", Hybrid:
		k, err := hybridsig.GenerateKey()
		if err != nil {
			return nil, "", err
		}
		sk := &SigningKey{hybrid: k}
		return pem.EncodeToMemory(&pem.Block{Type: hybridPEM, Bytes: k.Seed()}), sk.Public(), nil
	case Ed25519:
		_, priv, err := ed25519.GenerateKey(nil)
		if err != nil {
			return nil, "", err
		}
		der, err := x509.MarshalPKCS8PrivateKey(priv)
		if err != nil {
			return nil, "", err
		}
		return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), (&SigningKey{ed: priv}).Public(), nil
	}
	return nil, "", fmt.Errorf("%q is not a key type; use %s or %s", typ, Hybrid, Ed25519)
}

// hybridPEM is the PEM type of a hybrid signing key, which holds its
// 64-byte seed.
const hybridPEM = "MLDSA65-ED25519 PRIVATE KEY"

// ParsePrivateKey reads a signing key NewKey made.
func ParsePrivateKey(b []byte) (*SigningKey, error) {
	blk, _ := pem.Decode(bytes.TrimSpace(b))
	if blk == nil {
		return nil, errors.New("not a PEM private key")
	}
	switch blk.Type {
	case hybridPEM:
		k, err := hybridsig.NewPrivateKey(blk.Bytes)
		if err != nil {
			return nil, err
		}
		return &SigningKey{hybrid: k}, nil
	case "PRIVATE KEY":
		k, err := x509.ParsePKCS8PrivateKey(blk.Bytes)
		if err != nil {
			return nil, err
		}
		ek, ok := k.(ed25519.PrivateKey)
		if !ok {
			return nil, errors.New("not an Ed25519 or mldsa65-ed25519 key")
		}
		return &SigningKey{ed: ek}, nil
	}
	return nil, errors.New("not a PEM private key")
}

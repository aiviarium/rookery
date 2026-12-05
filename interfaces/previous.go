package interfaces

import (
	"bytes"
	_ "embed"
	"fmt"
	"sync"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/schema"
)

// Hosts run rookeryd of their own release, which can be older than the
// server's. A facet's implements claim is a hash of one exact interface
// document, and the hub refuses a claim to a document it does not hold
// (core 10.3), so a host whose rookeryd predates an additive change to
// rookery.host@1 could not link, and so could not be told to update.
//
// The fix is the smallest that is sound: the generator keeps the earlier
// documents of the interfaces hosts implement (HostSide) in
// vectors/previous.cbor, each one a compatible predecessor of the current
// document (core 6.7), and Rookery puts them in the hub document's interfaces
// beside the current ones. A host claiming one links and serves what it
// has; a method it lacks fails the call as any unknown method does. A
// breaking change (a new major version, or -allow-breaking) drops the
// documents it is not compatible with.

//go:embed vectors/previous.cbor
var previousCBOR []byte

// HostSide are the interfaces rookeryd implements, whose earlier versions
// the hub keeps accepting.
func HostSide() []*Def { return []*Def{Host, Provisioner, Feature, Vcs} }

var previous struct {
	once   sync.Once
	list   []*schema.Interface
	hashes [][]byte
	err    error
}

// Previous returns the earlier interface documents of vectors/previous.cbor.
func Previous() ([]*schema.Interface, error) {
	previous.once.Do(func() {
		previous.list, previous.err = DecodeList(previousCBOR)
		for _, p := range previous.list {
			h, err := p.Hash()
			if err != nil && previous.err == nil {
				previous.err = err
			}
			previous.hashes = append(previous.hashes, h)
		}
	})
	return previous.list, previous.err
}

// PreviousCBOR is vectors/previous.cbor: a CBOR list of encoded interface
// documents, the form the generator keeps them in.
func PreviousCBOR() []byte { return bytes.Clone(previousCBOR) }

// DecodeList reads a CBOR list of encoded interface documents.
func DecodeList(b []byte) ([]*schema.Interface, error) {
	if len(b) == 0 {
		return nil, nil
	}
	d := cbor.NewDecoder(b)
	n, err := d.ArrayHead()
	if err != nil {
		return nil, fmt.Errorf("an interface list is a CBOR list: %w", err)
	}
	out := make([]*schema.Interface, 0, n)
	for i := 0; i < n; i++ {
		enc, err := d.Bytes()
		if err != nil {
			return nil, fmt.Errorf("interface %d: %w", i, err)
		}
		iface, err := schema.DecodeInterface(enc)
		if err == nil {
			err = iface.Validate()
		}
		if err != nil {
			return nil, fmt.Errorf("interface %d: %w", i, err)
		}
		out = append(out, iface)
	}
	return out, nil
}

// Claims reports whether a facet's implements hash is this interface's,
// or one of its earlier documents' that the hub still accepts.
func (d *Def) Claims(h []byte) bool {
	if bytes.Equal(h, d.Hash()) {
		return true
	}
	prev, _ := Previous()
	for i, p := range prev {
		if p.Name == d.Name && schema.Major(p.Version) == schema.Major(d.Version) && bytes.Equal(previous.hashes[i], h) {
			return true
		}
	}
	return false
}

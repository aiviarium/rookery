// Package enrol is how a host joins the hub without a mesh (spec:
// rookery.hosts.enrolment): the host invite, minting its one-time token
// through the hub's enrolment for Rookery's slice, and redeeming it from
// the machine with a key made there, for the host's link credential.
package enrol

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/keyauth"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/hubclient"
	"github.com/aiviarium/rookery/rookery/internal/bulk"
	"github.com/aiviarium/rookery/rookery/internal/tlspin"
)

// EnrollFacet is the hub's enrolment facet.
const EnrollFacet = "sparrow.hub.enroll"

// InvitePrefix starts every host invite, with the format's version.
const InvitePrefix = "rkhost1."

// Invite is a host invite: what a machine joins with. It is a secret
// until it is used.
type Invite struct {
	// Hub is the hub's edge URL, such as https://hub.example.com:7443.
	Hub string `json:"hub"`
	// Pin is the hex SHA-256 of the hub key's SubjectPublicKeyInfo.
	Pin string `json:"pin"`
	// Host is the host's id, 32 hex digits; its node is host.<Host>.
	Host string `json:"host"`
	// Name is the host's name in Rookery.
	Name string `json:"name,omitempty"`
	// Token is the hub's one-time enrolment token for the host's node.
	Token string `json:"token"`
}

// Local says the invite's hub listens on loopback, as a single machine's
// does: only the machine it is on joins with it.
func (i *Invite) Local() bool {
	u, err := url.Parse(i.Hub)
	if err != nil {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	return u.Hostname() == "localhost" || ip != nil && ip.IsLoopback()
}

// Node is the node the invite enrols.
func (i *Invite) Node() string { return "host." + i.Host }

// String is the invite as one word, for a command line or a seed.
func (i *Invite) String() string {
	b, _ := json.Marshal(i)
	return InvitePrefix + base64.RawURLEncoding.EncodeToString(b)
}

// ParseInvite reads a host invite.
func ParseInvite(s string) (*Invite, error) {
	s = strings.TrimSpace(s)
	rest, ok := strings.CutPrefix(s, InvitePrefix)
	if !ok {
		return nil, fmt.Errorf("this is not a Rookery host invite (one starts with %s)", InvitePrefix)
	}
	b, err := base64.RawURLEncoding.DecodeString(rest)
	if err != nil {
		return nil, errors.New("the host invite is damaged: copy it again")
	}
	var i Invite
	if err := json.Unmarshal(b, &i); err != nil {
		return nil, errors.New("the host invite is damaged: copy it again")
	}
	if u, err := url.Parse(i.Hub); err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, fmt.Errorf("the host invite's hub URL %q is not https://NAME:PORT", i.Hub)
	}
	if _, err := tlspin.Parse(i.Pin); err != nil {
		return nil, fmt.Errorf("the host invite's pin: %w", err)
	}
	if b, err := hex.DecodeString(i.Host); err != nil || len(b) != 16 {
		return nil, fmt.Errorf("the host invite's host id %q is not 32 hex digits", i.Host)
	}
	if i.Token == "" {
		return nil, errors.New("the host invite holds no token")
	}
	return &i, nil
}

// TokenRequest is a token for one host's node.
type TokenRequest struct {
	// Host is the host's id, 32 hex digits.
	Host string
	// Life is how long the token works.
	Life time.Duration
	// Slice is the slice the hub adds the node to: Rookery's.
	Slice string
}

// Mint makes the one-time token of a host invite through the hub's
// enrolment, for the slice Rookery controls and the host's node alone, on
// node rookery's own session (rookery.hosts.enrolment.invite_token).
func Mint(ctx context.Context, n *node.Node, r TokenRequest) (string, time.Time, error) {
	if n == nil || n.Session() == nil {
		return "", time.Time{}, errors.New("rookery serve is not linked to the hub")
	}
	if n.Session().PeerFacet(EnrollFacet) == nil {
		return "", time.Time{}, errors.New("the hub lists no sparrow.hub.enroll 1.1: it needs enrolment on (server.json hub.enroll) and a Sparrow with slice tokens")
	}
	secs := uint64(r.Life / time.Second)
	if secs == 0 {
		secs = 1
	}
	out, err := n.Call(ctx, EnrollFacet, "mintToken", value.Struct{0: "host." + r.Host, 2: uint64(1), 3: secs, 4: r.Slice})
	if err != nil {
		return "", time.Time{}, fmt.Errorf("the hub refused a token for host.%s: %w", r.Host, err)
	}
	s, _ := out.(value.Struct)
	tok, _ := s[0].(string)
	exp, _ := s[1].(uint64)
	if tok == "" {
		return "", time.Time{}, errors.New("the hub answered no token")
	}
	return tok, time.Unix(int64(exp), 0).UTC(), nil
}

// ErrRejected wraps the hub's refusal of an invite's token.
var ErrRejected = errors.New("the hub refused the invite")

// RedeemOptions tune Redeem.
type RedeemOptions struct {
	// Link tunes the dial, as a host link's.
	Link hubclient.LinkOptions
	// Description goes with the request, such as the machine's name.
	Description string
	// Timeout bounds the whole enrolment (default 90 s).
	Timeout time.Duration
}

// Redeem dials the hub's edge as a host link does, checks its pin, signs
// in with key and redeems the invite's token for the host's link
// credential with sparrow.hub.enroll request
// (rookery.hosts.enrolment.join_enrols).
func Redeem(ctx context.Context, inv *Invite, key *keyauth.Key, o RedeemOptions) (string, error) {
	if o.Timeout <= 0 {
		o.Timeout = 90 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, o.Timeout)
	defer cancel()
	pin, err := tlspin.Parse(inv.Pin)
	if err != nil {
		return "", err
	}
	l, err := hubclient.DialLink(ctx, inv.Hub, pin, o.Link)
	if err != nil {
		return "", err
	}
	n := node.New(node.Options{Auth: key.Auth(keyauth.Audience(inv.Hub), time.Now()), Session: bulk.Configure})
	if err := n.Connect(ctx, l.Conn, false); err != nil {
		_ = l.Conn.Close(status.Cancelled, "handshake failed")
		return "", fmt.Errorf("signing in at the hub with the host's key: %w", err)
	}
	defer n.Close()
	if n.Session().PeerFacet(EnrollFacet) == nil {
		return "", errors.New("the hub lists no sparrow.hub.enroll: is enrolment on at the server?")
	}
	in := value.Struct{0: inv.Node(), 2: inv.Token}
	if o.Description != "" {
		in[3] = o.Description
	}
	c, err := n.Open(ctx, EnrollFacet, "request", in, nil)
	if err != nil {
		return "", err
	}
	for {
		v, err := c.Recv(ctx)
		if err != nil {
			if session.Code(err) == status.PermissionDenied {
				return "", fmt.Errorf("%w: %v", ErrRejected, err)
			}
			return "", err
		}
		u, _ := v.(value.Struct)
		st, _ := u[0].(string)
		switch st {
		case "approved":
			cred, _ := u[2].(string)
			if cred == "" {
				return "", errors.New("the hub approved the host without a credential")
			}
			if id, _ := u[1].(string); id != inv.Node() {
				return "", fmt.Errorf("the hub enrolled node %q, not %q", id, inv.Node())
			}
			return cred, nil
		case "rejected":
			reason, _ := u[3].(string)
			return "", fmt.Errorf("%w: %s; ask for a new invite", ErrRejected, reason)
		case "pending":
			// A token approves at once; pending means it did not count.
			return "", fmt.Errorf("%w: the token did not approve the host at once", ErrRejected)
		}
	}
}

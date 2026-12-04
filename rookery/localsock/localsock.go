// Package localsock is the client side of `rookery serve`'s local socket:
// the pipe binding on a unix socket. The server lets in root and the
// rookery account by their peer credentials; the client checks in turn
// that the socket is served by one of them.
package localsock

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/user"
	"strconv"
	"syscall"
	"time"

	"github.com/aiviarium/sparrow/go/cbor"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/transport/pipe"

	"github.com/aiviarium/rookery/interfaces/conform/sval"
	"github.com/aiviarium/rookery/rookery/config"
)

// Timeout bounds the dial and the handshake.
const Timeout = 10 * time.Second

// AccountUID returns the uid of the rookery account, if there is one.
func AccountUID() (uint32, bool) {
	u, err := user.Lookup(config.Account)
	if err != nil {
		return 0, false
	}
	id, err := strconv.ParseUint(u.Uid, 10, 32)
	return uint32(id), err == nil
}

// Dial opens a session on the local socket.
func Dial(ctx context.Context, path string) (*node.Node, error) {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	conn, err := pipe.DialUnix(ctx, path, nil)
	if err != nil {
		switch {
		case errors.Is(err, os.ErrNotExist), errors.Is(err, syscall.ENOENT):
			return nil, fmt.Errorf("no local socket at %s; is rookery serve running? (systemctl status rookery-serve)", path)
		case errors.Is(err, os.ErrPermission), errors.Is(err, syscall.EACCES):
			return nil, fmt.Errorf("the local socket %s is for root and the rookery account; run this with sudo", path)
		case errors.Is(err, syscall.ECONNREFUSED):
			return nil, fmt.Errorf("nothing answers on %s; is rookery serve running? (systemctl status rookery-serve)", path)
		}
		return nil, fmt.Errorf("the local socket %s: %w", path, err)
	}
	if cred, ok := conn.Peer(); ok {
		uid, has := AccountUID()
		if cred.UID != 0 && (!has || cred.UID != uid) && cred.UID != uint32(os.Getuid()) {
			_ = conn.Close(status.PermissionDenied, "unexpected server")
			return nil, fmt.Errorf("the local socket %s is served by uid %d, not by root or the rookery account", path, cred.UID)
		}
	}
	n := node.New(node.Options{})
	if err := n.Connect(ctx, conn, false); err != nil {
		_ = conn.Close(status.Cancelled, "handshake failed")
		return nil, fmt.Errorf("the local socket %s ended the handshake (%v); only root and the rookery account may use it, so try sudo", path, err)
	}
	return n, nil
}

// Status is what rookery serve says about itself on the local socket.
type Status struct {
	Leader      bool       `json:"leader"`
	Linked      bool       `json:"linked"`
	Revision    uint64     `json:"revision"`
	Commits     uint64     `json:"commits"`
	Version     string     `json:"version"`
	LeaderSince *time.Time `json:"leaderSince,omitempty"`
	// Release is what the last release check found; nil when rookery
	// serve is older than rookery.server.
	Release *Release `json:"release,omitempty"`
}

// Release is rookery.server's ReleaseCheck.
type Release struct {
	Source      string     `json:"source"`
	Latest      string     `json:"latest,omitempty"`
	Newer       bool       `json:"newer"`
	CheckedAt   *time.Time `json:"checkedAt,omitempty"`
	Problem     string     `json:"problem,omitempty"`
	AutoUpgrade bool       `json:"autoUpgrade"`
}

// GetStatus asks rookery serve on the local socket for its status.
func GetStatus(ctx context.Context, path string) (*Status, error) {
	n, err := Dial(ctx, path)
	if err != nil {
		return nil, err
	}
	defer n.Close()
	f := n.Session().PeerFacet("rookery.local")
	if f == nil {
		return nil, fmt.Errorf("rookery serve on %s publishes no rookery.local", path)
	}
	t := sval.New(f)
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	out, err := n.Call(ctx, "rookery.local", "Local.status", nil)
	if err != nil {
		return nil, fmt.Errorf("rookery serve's status: %w", err)
	}
	m, err := t.Fields("Status", out)
	if err != nil {
		return nil, err
	}
	s := &Status{Version: sval.String(m, "version"), Revision: sval.Uint(m, "revision"), Commits: sval.Uint(m, "commits")}
	s.Leader, _ = m["leader"].(bool)
	s.Linked, _ = m["linked"].(bool)
	switch v := m["leaderSince"].(type) {
	case cbor.Time:
		at := v.Time()
		s.LeaderSince = &at
	case time.Time:
		s.LeaderSince = &v
	}
	s.Release = releaseOf(ctx, n)
	return s, nil
}

// Invite is an invite to the mesh, made on the local socket.
type Invite struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expiresAt"`
	Uses      uint64    `json:"uses"`
}

// MakeInvite asks rookery serve for an invite for a person's machine.
func MakeInvite(ctx context.Context, n *node.Node, name string, life time.Duration, uses int) (*Invite, error) {
	f := n.Session().PeerFacet("rookery.mesh")
	if f == nil {
		return nil, errors.New("rookery serve publishes no rookery.mesh; does server.json have a mesh?")
	}
	t := sval.New(f)
	in := map[string]any{"name": name}
	if life > 0 {
		in["expiresInMs"] = uint64(life.Milliseconds())
	}
	if uses > 0 {
		in["uses"] = uint64(uses)
	}
	v, err := t.Struct("PersonInvite", in)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	out, err := n.Call(ctx, "rookery.mesh", "Invites.invite", v)
	if err != nil {
		return nil, fmt.Errorf("make an invite: %w", err)
	}
	m, err := t.Fields("Invite", out)
	if err != nil {
		return nil, err
	}
	inv := &Invite{Token: sval.String(m, "token"), Uses: sval.Uint(m, "uses")}
	switch v := m["expiresAt"].(type) {
	case cbor.Time:
		inv.ExpiresAt = v.Time()
	case time.Time:
		inv.ExpiresAt = v
	}
	return inv, nil
}

// NewInvite makes an invite on the local socket at path.
func NewInvite(ctx context.Context, path, name string) (*Invite, error) {
	n, err := Dial(ctx, path)
	if err != nil {
		return nil, err
	}
	defer n.Close()
	return MakeInvite(ctx, n, name, 0, 0)
}

// releaseOf is what rookery.server says of the release check, or nil.
func releaseOf(ctx context.Context, n *node.Node) *Release {
	f := n.Session().PeerFacet("rookery.server")
	if f == nil {
		return nil
	}
	t := sval.New(f)
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	out, err := n.Call(ctx, "rookery.server", "Server.status", nil)
	if err != nil {
		return nil
	}
	info, err := t.Fields("ServerInfo", out)
	if err != nil {
		return nil
	}
	rf, err := t.Fields("ReleaseCheck", info["release"])
	if err != nil {
		return nil
	}
	r := &Release{Source: sval.String(rf, "source"), Latest: sval.String(rf, "latest"), Problem: sval.String(rf, "problem")}
	r.Newer, _ = rf["newer"].(bool)
	r.AutoUpgrade, _ = info["autoUpgrade"].(bool)
	switch v := rf["checkedAt"].(type) {
	case cbor.Time:
		at := v.Time()
		r.CheckedAt = &at
	case time.Time:
		r.CheckedAt = &v
	}
	return r
}

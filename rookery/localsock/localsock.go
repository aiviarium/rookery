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

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/transport/pipe"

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

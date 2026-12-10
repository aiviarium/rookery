//go:build linux

package hostd

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/aiviarium/sparrow/go/session"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
)

// setHub writes the hub address and its fallbacks to host.json and
// answers them. The connection that carried the call stays up: the next
// dial, after a drop, uses the new address.
func (d *Daemon) setHub(ctx context.Context, call *session.ServerCall, c *caller) (any, error) {
	m, err := d.input(call, "SetHub")
	if err != nil {
		return nil, err
	}
	primary := sval.String(m, "primary")
	var fallbacks []string
	for _, v := range sval.List(m, "fallbacks") {
		s, ok := v.(string)
		if !ok || s == "" {
			continue
		}
		if err := validHubURL(s); err != nil {
			return nil, fmt.Errorf("%w: fallback %s", errInvalid, err.Error())
		}
		fallbacks = append(fallbacks, s)
	}
	if err := validHubURL(primary); err != nil {
		return nil, fmt.Errorf("%w: %s", errInvalid, err.Error())
	}
	if err := d.writeIdentity(primary, fallbacks); err != nil {
		return nil, err
	}
	if li := d.linkNow(); li != nil && li.hub != primary {
		// Link again on the new address once this answer has left
		// (rookery.network.leaving_the_mesh.relink_in_place).
		d.mu.Lock()
		relink := d.relink
		d.mu.Unlock()
		if relink != nil {
			time.AfterFunc(relinkAfter, relink)
		}
	}
	out := make([]any, len(fallbacks))
	for i, f := range fallbacks {
		out[i] = f
	}
	return d.t.MustStruct("SetHub", map[string]any{"primary": primary, "fallbacks": out}), nil
}

// relinkAfter is how long set_hub waits before it ends a link on another
// address, so that its answer leaves first.
const relinkAfter = time.Second

// writeIdentity keeps the new hub address in memory for the next dial and
// in host.json atomically.
func (d *Daemon) writeIdentity(primary string, fallbacks []string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	id := *d.id
	id.Hub, id.HubFallbacks = primary, fallbacks
	if err := os.MkdirAll(filepath.Dir(d.layout.Identity), 0o755); err != nil {
		return fmt.Errorf("%w: writing %s: %v", errUnavailable, d.layout.Identity, err)
	}
	if err := config.Write(d.layout.Identity, &id, 0o644); err != nil {
		return fmt.Errorf("%w: writing %s: %v", errUnavailable, d.layout.Identity, err)
	}
	d.id = &id
	return nil
}

// Rehome points an enrolled host at another hub, as a hub's set_hub does:
// the new address becomes primary and the old one its fallback.
func Rehome(l Layout, hub string) (*Identity, error) {
	if err := validHubURL(hub); err != nil {
		return nil, err
	}
	id, err := LoadIdentity(l.Identity)
	if err != nil {
		return nil, err
	}
	if id.Hub != hub {
		id.HubFallbacks = []string{id.Hub}
	} else {
		id.HubFallbacks = nil
	}
	id.Hub = hub
	if err := config.Write(l.Identity, id, 0o644); err != nil {
		return nil, err
	}
	return id, nil
}

// validHubURL refuses an address that can never be dialed.
func validHubURL(s string) error {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return fmt.Errorf("%q is not a hub URL, such as https://hub.mesh.internal:7443", s)
	}
	return nil
}

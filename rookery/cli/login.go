package cli

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/aiviarium/rookery/rookery/config"
	"github.com/aiviarium/rookery/rookery/internal/tlspin"
)

func runLogin(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "login")
	hub := fs.String("hub", "", "the hub's address, https://HOST:PORT (default: the one configured, or this server's)")
	pin := fs.String("pin", "", "the hub certificate's pin, as `rookery server install` printed it")
	ca := fs.String("ca", "", "the CA file of the identity provider's certificate, when the system does not trust it")
	device := fs.Bool("device", false, "sign in on another device with a code, for SSH sessions and machines with no browser")
	noBrowser := fs.Bool("no-browser", false, "print the sign-in URL and do not open a browser")
	port := fs.Int("redirect-port", 0, fmt.Sprintf("the loopback port of the sign-in redirect (default %d)", config.DefaultRedirectPort))
	if err := parse(fs, args); err != nil {
		return err
	}
	var c config.Client
	if *hub != "" {
		if *pin == "" {
			return usagef("--hub needs --pin: the hub's certificate is self-signed, and its pin is how this machine knows it is the right hub")
		}
		if _, err := tlspin.Parse(*pin); err != nil {
			return usagef("--pin: %v", err)
		}
		c = config.Client{Hub: *hub, Pin: *pin, CAFile: *ca}
		if cur, err := loadClient(); err == nil {
			c.RedirectPort = cur.RedirectPort
			if cur.Mesh != "" && onMesh(c.Hub) {
				c.Mesh, c.SystemMesh = cur.Mesh, cur.SystemMesh
			} else if cur.Mesh != "" {
				dropPersonMesh(e, *cur)
			}
		}
		if c.CAFile != "" {
			abs, err := filepath.Abs(c.CAFile)
			if err != nil {
				return err
			}
			c.CAFile = abs
		}
	} else {
		cur, err := loadClient()
		if err != nil {
			return err
		}
		c = *cur
		if *ca != "" {
			c.CAFile = *ca
		}
	}
	if *port != 0 {
		c.RedirectPort = *port
	}
	if *hub != "" {
		if err := writeClient(c); err != nil {
			return err
		}
	}
	return login(ctx, e, c, *device, *noBrowser)
}

// who names the person an ID token is for, for the message only; the hub
// checks the access token itself.
func who(idToken string) string {
	parts := strings.Split(idToken, ".")
	if len(parts) == 3 {
		if b, err := base64.RawURLEncoding.DecodeString(parts[1]); err == nil {
			var c map[string]any
			if json.Unmarshal(b, &c) == nil {
				for _, k := range []string{"preferred_username", "email", "name", "sub"} {
					if s, ok := c[k].(string); ok && s != "" {
						return s
					}
				}
			}
		}
	}
	return "you"
}

func runLogout(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "logout")
	if err := parse(fs, args); err != nil {
		return err
	}
	c, err := loadClient()
	if err != nil {
		return err
	}
	h, _, done, err := openHub(e, *c)
	if err != nil {
		return err
	}
	defer done()
	if err := h.Logout(ctx); err != nil {
		return err
	}
	fmt.Fprintln(e.Stdout, "Signed out.")
	return nil
}

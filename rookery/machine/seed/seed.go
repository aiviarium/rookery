// Package seed makes cloud-init seeds for machines Rookery cannot reach
// through an engine, such as a cloud's VM or a bare VM: the user-data
// downloads the rookery binary, checks its SHA-256 and runs rookery host
// join with a one-time invite, which it keeps in a file only root reads
// and removes once it has joined.
package seed

import (
	"encoding/hex"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// Options are what a seed needs.
type Options struct {
	// BinaryURL is where the machine downloads rookery (https).
	BinaryURL string
	// SHA256 is the binary's, as hex.
	SHA256 string
	// Invite is the host invite. A secret: the seed holds it.
	Invite string
	// Name is the host's name, its hostname too.
	Name string
	// Agent is the account sessions act as; empty: agent.
	Agent string
}

var nameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,62}$`)

// UserData is a #cloud-config that makes the machine a host.
func UserData(o Options) (string, error) {
	u, err := url.Parse(o.BinaryURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return "", fmt.Errorf("the binary's URL is http or https: %q", o.BinaryURL)
	}
	if b, err := hex.DecodeString(o.SHA256); err != nil || len(b) != 32 {
		return "", fmt.Errorf("the binary's SHA-256 is 64 hex digits")
	}
	if !nameRE.MatchString(o.Name) {
		return "", fmt.Errorf("a host's name is 1 to 63 letters, digits and -")
	}
	if o.Invite == "" || strings.ContainsAny(o.Invite, "\n'\"\\ ") {
		return "", fmt.Errorf("the invite is one word")
	}
	if o.Agent != "" && !nameRE.MatchString(o.Agent) {
		return "", fmt.Errorf("the agent account's name is letters, digits and -")
	}
	join := "/usr/local/bin/rookery host join - --name " + o.Name
	if o.Agent != "" {
		join += " --agent " + o.Agent
	}
	var b strings.Builder
	fmt.Fprintf(&b, `#cloud-config
# Made by rookery machine seed. It holds a one-time invite: keep it
# private, and use it within the day.
hostname: %s
write_files:
  - path: /run/rookery/invite
    permissions: "0600"
    owner: root:root
    content: %s
runcmd:
  - [sh, -c, 'set -e; curl -fsSL --retry 5 -o /usr/local/bin/rookery.new %s; echo "%s  /usr/local/bin/rookery.new" | sha256sum -c -; chmod 0755 /usr/local/bin/rookery.new; mv /usr/local/bin/rookery.new /usr/local/bin/rookery']
  - [sh, -c, '%s < /run/rookery/invite; rm -f /run/rookery/invite']
`, o.Name, o.Invite, u.String(), strings.ToLower(o.SHA256), join)
	return b.String(), nil
}

// InstallScript is the installer a host's user-data runs.
const InstallScript = "https://forge.helight.dev/api/packages/aiviarium/generic/rookery/latest/install.sh"

// JoinScript is the line that joins any Linux machine as a host from its
// shell: the installer installs Rookery and joins with the invite.
func JoinScript(invite string) (string, error) {
	if err := checkInvite(invite); err != nil {
		return "", err
	}
	return fmt.Sprintf("curl -fsSL %s | sudo sh -s -- host %s", InstallScript, invite), nil
}

// HostUserData is a #cloud-config for a new VM at a cloud provider, or
// for any image that runs cloud-init on its first boot: it runs the
// installer, which installs Rookery and joins with the invite, as
// JoinScript does from a shell.
func HostUserData(name, invite string) (string, error) {
	if !nameRE.MatchString(name) {
		return "", fmt.Errorf("a host's name is 1 to 63 letters, digits and -")
	}
	if err := checkInvite(invite); err != nil {
		return "", err
	}
	return fmt.Sprintf(`#cloud-config
# Installs Rookery and joins as the host %s. The invite works once: keep this private.
hostname: %s
runcmd:
  - [sh, -c, 'curl -fsSL %s | sh -s -- host %s']
`, name, name, InstallScript, invite), nil
}

// checkInvite refuses an invite that would not stay one word in a shell
// line.
func checkInvite(invite string) error {
	if invite == "" || strings.ContainsAny(invite, "\n'\"\\ ;&|$`") {
		return fmt.Errorf("the invite is one word")
	}
	return nil
}

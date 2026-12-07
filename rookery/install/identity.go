package install

import (
	"path/filepath"

	"github.com/aiviarium/rookery/rookery/config"
)

// IdentityFiles are the files the install writes for Zitadel in a data
// directory's secrets folder: its master key, the first admin's password,
// the login pages' cookie secret, the setup key, and the keys and secrets
// Rookery's own client uses there.
func IdentityFiles(dataDir string) []string {
	names := []string{masterkeyFile, iamPasswordFile, cookieSecretFile, setupKeyFile, adminPasswordFile, hubSecretFile, usersKeyFile}
	out := make([]string, 0, len(names))
	for _, n := range names {
		out = append(out, filepath.Join(config.SecretsDir(dataDir), n))
	}
	return out
}

// PostgresPasswordFile is the superuser password of the install's
// Postgres: a file in the data directory's secrets folder.
func PostgresPasswordFile(dataDir string) string {
	return filepath.Join(config.SecretsDir(dataDir), postgresPassFile)
}

// HubURL is the hub's base URL that a server.json describes, which hosts
// are told when the server moves.
func HubURL(c *config.Server) string {
	if c == nil {
		return ""
	}
	if c.Install == nil || c.Install.Address == "" {
		if c.Hub.Edge != nil && c.Hub.Edge.Name != "" {
			return "https://" + c.Hub.Edge.Name
		}
	}
	a := FromSaved(c.Install)
	a.Defaults()
	return a.Network().HubWeb()
}

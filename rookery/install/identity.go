package install

import (
	"github.com/aiviarium/rookery/rookery/config"
)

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

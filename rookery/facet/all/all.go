// Package all registers every facet of node rookery. Add a facet's
// package here.
package all

import (
	_ "github.com/aiviarium/rookery/rookery/console"      // rookery.console
	_ "github.com/aiviarium/rookery/rookery/hosts"        // rookery.hosts
	_ "github.com/aiviarium/rookery/rookery/meshfacet"    // rookery.mesh
	_ "github.com/aiviarium/rookery/rookery/pluginsfacet" // rookery.plugins
	_ "github.com/aiviarium/rookery/rookery/profiles"     // rookery.profiles
	_ "github.com/aiviarium/rookery/rookery/provisioners" // rookery.provisioners
	_ "github.com/aiviarium/rookery/rookery/resources"    // rookery.resources
)

package cli

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/aiviarium/sparrow/go/compat"
	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"

	"github.com/aiviarium/rookery/interfaces"
	"github.com/aiviarium/rookery/rookery/release"
)

// calls are the interfaces of node rookery that the command line calls:
// its release manifest requires each as the caret of the version it was
// built with, and it checks them against the server it connects to.
var calls = []*interfaces.Def{
	interfaces.Hosts, interfaces.Feature, interfaces.Profiles, interfaces.Provisioners, interfaces.Machines,
	interfaces.Services, interfaces.Mesh, interfaces.Plugins, interfaces.Secrets, interfaces.Jobs,
	interfaces.Release, interfaces.Server, interfaces.Web, interfaces.Accounts,
}

// manifest is this program's release manifest.
func (e *Env) manifest() *compat.Manifest { return release.Manifest(e.Version, e.Commit, calls) }

func runVersion(_ context.Context, e *Env, args []string) error {
	fs := flags(e, "version")
	asJSON := fs.Bool("json", false, "print the release manifest, release.json: what this program provides and requires")
	if err := parse(fs, args); err != nil {
		return err
	}
	if !*asJSON {
		fmt.Fprintln(e.Stdout, "rookery", e.Version)
		return nil
	}
	b, err := json.MarshalIndent(e.manifest(), "", "  ")
	if err != nil {
		return err
	}
	fmt.Fprintln(e.Stdout, string(b))
	return nil
}

// serverProblems checks the interfaces the command line calls against
// the facets of a schema, by name and range. A facet that is not there
// is left to the command that needs it, which says why (facetTypes): the
// caller's role may not list it. Another major version is a problem only
// when no facet of the wanted one is there.
func serverProblems(s *schema.Schema) []compat.Problem {
	known := make([]compat.KnownDocument, 0, len(calls))
	for _, d := range calls {
		known = append(known, compat.KnownDocument{Hash: d.Hash(), Name: d.Name, Version: d.Version})
	}
	var out []compat.Problem
	for _, d := range calls {
		res, err := compat.FacetsImplementing(s, d.Name, "^"+d.Version, known)
		if err != nil {
			continue
		}
		for _, p := range res.Problems {
			if p.Kind == compat.Missing || len(res.Matches) > 0 && p.Kind != compat.OlderMinor {
				continue
			}
			out = append(out, p)
		}
	}
	return out
}

// errIncompatible fails a command after the problems were printed.
type errIncompatible struct{}

func (errIncompatible) Error() string {
	return "this command line and the server can't work together; see above"
}

// checkServer prints, for each interface the command line calls that the
// server serves at another version than it can use, the message and what
// to run, and fails only for an error: a warning leaves the command to go
// on.
func checkServer(e *Env, n *node.Node) error {
	sess := n.Session()
	if sess == nil {
		return nil
	}
	st := sess.PeerSchema()
	if st == nil {
		return nil
	}
	self := compat.Self{Name: release.Component, Version: release.ManifestVersion(e.Version)}
	failed := false
	for _, p := range serverProblems(st.Schema()) {
		fmt.Fprintln(e.Stderr, "rookery:", compat.Message(self, p, ""))
		if p.Kind == compat.NewerMajor {
			fmt.Fprintln(e.Stderr, "  Run `rookery update` to update this command line.")
		} else {
			fmt.Fprintln(e.Stderr, "  Run `rookery server upgrade` to upgrade the server.")
		}
		if p.Severity == compat.Error {
			failed = true
		}
	}
	if failed {
		return errIncompatible{}
	}
	return nil
}

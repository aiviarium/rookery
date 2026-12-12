package hostd

import (
	"context"
	"path/filepath"
	"slices"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/viewsiface"

	"github.com/aiviarium/rookery/rookery/interfaces/conform"
)

// The features that decide what of the host's workspace is shown, and the
// ids of what they decide: the navigation node of the Docker pages, and the
// desktop node and the link to it in the main view.
const (
	DesktopFeature = "workstation/desktop"

	hostNode    = "host"
	dockerNode  = "docker"
	desktopLink = "desktop-link"
	desktopNode = "desktop"
)

// viewed is what of its workspace a host's facet shows.
type viewed struct{ docker, desktop bool }

// shownNow reads from the features the last good apply left on the host what
// its facet shows: the Docker pages where docker/engine is applied, the link
// to the desktop where workstation/desktop is.
func (d *Daemon) shownNow() viewed {
	_, features := d.hostType()
	return viewed{docker: slices.Contains(features, DockerFeature), desktop: slices.Contains(features, DesktopFeature)}
}

// withoutElement drops from the authored views of def the elements with the
// id, wherever they stand. A facet whose views cannot be read is left as it
// is.
func withoutElement(def *schema.Facet, id string) {
	authored := viewsiface.Authored(def.Annotations)
	views := make(map[string]*viewsiface.View, len(authored))
	for name, raw := range authored {
		v, err := viewsiface.Decode(raw)
		if err != nil {
			return
		}
		views[name] = v
		conform.WithoutElements(v, func(e *viewsiface.Element) bool {
			c := e.Common()
			return c != nil && c.ID == id
		})
	}
	if b, err := viewsiface.AuthoredAnnotation(views); err == nil {
		def.Annotations[viewsiface.Annotation] = b
	}
}

// withoutNode drops the navigation node with the id from the facet's
// authored navigation, and the nodes in it. A facet whose navigation cannot
// be read is left as it is.
func withoutNode(def *schema.Facet, id string) {
	nodes := viewsiface.AuthoredNodes(def.Annotations)
	if len(nodes) == 0 {
		return
	}
	gone := map[string]bool{id: true}
	for changed := true; changed; {
		changed = false
		for _, n := range nodes {
			if n.In != nil && n.In.Facet == "" && gone[n.In.Node] && !gone[n.ID] {
				gone[n.ID], changed = true, true
			}
		}
	}
	nodes = slices.DeleteFunc(nodes, func(n viewsiface.NavNode) bool { return gone[n.ID] })
	if b, err := viewsiface.NavigationAnnotationOf(nodes); err == nil {
		def.Annotations[viewsiface.NavigationAnnotation] = b
	}
}

// text is a literal text a view writes.
func text(s string) *viewsiface.Source {
	return &viewsiface.Source{Tag: viewsiface.SourceValue, Value: viewsiface.Literal{Tag: viewsiface.LiteralText, Text: s}}
}

// FilesFacet is the facet that serves the files of the host whose node is
// node, by the absolute paths of the host.
func FilesFacet(node string) string { return node + ".files" }

// withFiles names the folder the host's workspace opens its files at: the
// agent's home through the host's files facet, or the root of the host's
// paths where the agent has no home.
func (d *Daemon) withFiles(def *schema.Facet) {
	home := d.filesHome()
	nodes := viewsiface.AuthoredNodes(def.Annotations)
	for i := range nodes {
		if nodes[i].ID == hostNode {
			nodes[i].Files = []viewsiface.FileRoot{{Facet: text(FilesFacet(d.Node())), Path: text(home), Label: "Home"}}
		}
	}
	if b, err := viewsiface.NavigationAnnotationOf(nodes); err == nil && len(nodes) > 0 {
		def.Annotations[viewsiface.NavigationAnnotation] = b
	}
}

func (d *Daemon) filesHome() string {
	home := "/"
	if a, err := d.resolve("agent"); err == nil && filepath.IsAbs(a.Home) {
		home = filepath.Clean(a.Home)
	}
	return home
}

// showViews gives the host's facet the views its features call for: the
// Docker pages only where docker/engine is applied, and the link to the
// desktop only where workstation/desktop is
// (rookery.clients.views.host_views_follow_features).
func (d *Daemon) showViews(def *schema.Facet) {
	d.withFiles(def)
	s := d.shownNow()
	if !s.docker {
		withoutNode(def, dockerNode)
	}
	if !s.desktop {
		withoutElement(def, desktopLink)
		withoutNode(def, desktopNode)
	}
}

// syncHostFacet publishes the host's facet again when the features applied
// changed what its views show.
func (d *Daemon) syncHostFacet(ctx context.Context, hub *node.Node) {
	now := d.shownNow()
	d.mu.Lock()
	same := d.viewed == now
	d.mu.Unlock()
	if same {
		return
	}
	f, err := d.facet(d.hubCaller)
	if err != nil {
		d.log.Warn("the host's facet cannot be built", "err", err)
		return
	}
	conform.Titled(&f.Def, d.hostName(), "")
	if _, err := hub.Add(ctx, f); err != nil {
		d.log.Warn("the host's facet cannot be published again", "err", err)
		return
	}
	d.mu.Lock()
	d.viewed = now
	d.mu.Unlock()
}

package hostd

import (
	"context"
	"slices"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"
	"github.com/aiviarium/sparrow/go/viewsiface"

	"github.com/aiviarium/rookery/rookery/interfaces/conform"
)

// dockerTab is the tab of rookery.host's main view that draws the Docker
// service, which a host without docker/engine has no use for.
const dockerTab = "Docker"

// dockerApplied says whether docker/engine is among the features the last
// good apply left on the host.
func (d *Daemon) dockerApplied() bool {
	_, features := d.hostType()
	return slices.Contains(features, DockerFeature)
}

// withoutTab drops the tab titled title from the tabs of the authored view
// of def, the main one when view is empty. A facet whose views cannot be read
// is left as it is.
func withoutTab(def *schema.Facet, view, title string) {
	authored := viewsiface.Authored(def.Annotations)
	if _, ok := authored[view]; !ok {
		return
	}
	views := make(map[string]*viewsiface.View, len(authored))
	for name, raw := range authored {
		v, err := viewsiface.Decode(raw)
		if err != nil {
			return
		}
		views[name] = v
	}
	for i := range views[view].Body {
		e := &views[view].Body[i]
		e.Tabs = slices.DeleteFunc(e.Tabs, func(s viewsiface.Section) bool { return s.Title == title })
	}
	if b, err := viewsiface.AuthoredAnnotation(views); err == nil {
		def.Annotations[viewsiface.Annotation] = b
	}
}

// showViews gives the host's facet the views its features call for: the
// Docker tab only where docker/engine is applied
// (rookery.clients.views.host_views_follow_features).
func (d *Daemon) showViews(def *schema.Facet) {
	if !d.dockerApplied() {
		withoutTab(def, "", dockerTab)
	}
}

// syncHostFacet publishes the host's facet again when the features applied
// changed what its views show.
func (d *Daemon) syncHostFacet(ctx context.Context, hub *node.Node) {
	docker := d.dockerApplied()
	d.mu.Lock()
	same := d.shownDocker == docker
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
	d.shownDocker = docker
	d.mu.Unlock()
}

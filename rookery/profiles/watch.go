package profiles

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/node"
	"github.com/aiviarium/sparrow/go/schema"

	"github.com/aiviarium/rookery/rookery/facet"
)

// WatchEvery is how often Watch looks at the plugins.
const WatchEvery = 5 * time.Second

// Watch keeps the facet rookery.featureconfig at the hub typed to the
// plugins' features: when a plugin is installed, upgraded, turned on or off
// or removed, the facet is built again and published in place of the one
// there, so that every client's forms follow
// (rookery.applying.profiles.typed_config). It stays in its major version
// while the hub takes the new facet for a compatible successor, and goes to
// the next one when it does not, which a feature that is gone is. It also
// publishes the facet again on a new link to the hub. It returns when ctx
// ends.
func Watch(ctx context.Context, d facet.Deps, every time.Duration) {
	if every <= 0 {
		every = WatchEvery
	}
	if d.Hub == nil {
		return
	}
	warn := func(msg string, err error) {
		if d.Log != nil {
			d.Log.Warn(msg, "err", err)
		}
	}
	var at *node.Node
	var published string
	major := 1
	for {
		if n := d.Hub(); n != nil {
			f, err := BuildConfig(ctx, d)
			content := ""
			if f != nil {
				content = Content(&f.Def)
			}
			switch {
			case err != nil:
				warn("the feature config facet cannot be built", err)
			case n == at && content == published:
			default:
				if f == nil {
					_ = n.Remove(ctx, ConfigName)
				} else if major, err = publish(ctx, n, f, major); err != nil {
					warn("the feature config facet cannot be published", err)
					break
				}
				at, published = n, content
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

// maxMajor bounds how far publish looks for a major version the hub takes.
const maxMajor = 1000

// publish publishes f in place of the one at the hub, where the major version
// held holds the facet now (0: none does). It stays in that version while the
// session and the hub take f for a compatible successor of what they have,
// and otherwise takes the facet away and publishes it in the next one, a new
// facet to them, until the hub takes it. It answers the version that holds
// the facet.
func publish(ctx context.Context, n *node.Node, f *node.Facet, held int) (int, error) {
	for major := max(held, 1); major < maxMajor; major++ {
		f.Def.Version = strconv.Itoa(major) + ".0.0"
		if held != 0 && major != held {
			_ = n.Remove(ctx, ConfigName)
			held = 0
		}
		_, err := n.Add(ctx, f)
		var refused *schema.Error
		if errors.As(err, &refused) && refused.Code == schema.CodeIncompatibleChange {
			continue // not a successor in its major version: the next one starts anew
		}
		if err != nil {
			return held, err
		}
		held = major
		reason := n.Quarantined()[ConfigName]
		if reason == "" {
			return held, nil
		}
		if !strings.Contains(reason, "not a compatible successor") {
			return held, errors.New("the hub quarantined it: " + reason)
		}
	}
	return held, errors.New("no major version of it is left")
}

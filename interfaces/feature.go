package interfaces

import . "github.com/aiviarium/rookery/interfaces/idl"

// rookery.feature@1: what every applied plugin feature's facet,
// host.<id>.f2.<plugin>.<feature>, implements besides its own actions.
// rookeryd publishes the facet once an apply that lists the feature
// succeeds. The facet's definition is the same on every host that applied
// the same version of the feature: the interface's types and the
// actions (and their reachable types and sigils) in service Actions,
// from the plugin's definition (Config stays in the plugin definition).
// Who the host is shows only in the facet's name.
func featureDef(b *Builder) {
	lastApply := b.Struct(128, "FeatureApply", "The apply that last applied the feature.",
		F("revision", Uint, "The profile revision it applied."),
		F("at", Time, "When it ended."))
	b.Struct(129, "FeatureState", "What the host's last apply that succeeded made of the feature.",
		F("plugin", String, "The plugin's id."),
		F("feature", String, "The feature's id within the plugin."),
		F("version", String, "The plugin's version."),
		F("config", ValueMap, "The config it was applied with, by field, with every default filled in. Fields marked rookery.ui.secret are left out."),
		F("units", List(String), "The systemd units it runs."),
		F("applied", lastApply, "The apply."))
	b.Service(0, "Feature", "The feature as applied.").
		Method(0, "state", Unit, Named(129), "What the host's last apply made of the feature.", idem)
}

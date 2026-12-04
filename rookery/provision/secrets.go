package provision

import (
	"fmt"
	"slices"
	"sort"

	"github.com/aiviarium/rookery/platform/api/plugindef"
)

// withSecrets is a feature's config with the secret fields that have a
// value present, so that a check sees the profile as an apply will.
func withSecrets(u FeatureUse) map[string]any {
	if len(u.Secrets) == 0 {
		return u.Config
	}
	out := make(map[string]any, len(u.Config)+len(u.Secrets))
	for k, v := range u.Config {
		out[k] = v
	}
	for _, k := range u.Secrets {
		if _, ok := out[k]; !ok {
			out[k] = ""
		}
	}
	return out
}

// SecretFields are the fields of a feature's Config that rookery.ui.secret
// marks, by name.
func (c Catalogue) SecretFields(feature string) map[string]bool {
	f, ok := c.Feature(feature)
	if !ok || f.Facet == nil {
		return nil
	}
	td := plugindef.ConfigType(f.Facet)
	if td == nil {
		return nil
	}
	out := map[string]bool{}
	for _, fd := range td.Fields {
		if fd.Removed() {
			continue
		}
		if b, _ := plugindef.Annotation(fd.Annotations, "rookery.ui.secret"); b == true {
			out[fd.Name] = true
		}
	}
	return out
}

// SecretChange is a secret a write sets or clears.
type SecretChange struct {
	Feature, Field string
	// Value is the new text. Clear forgets the secret instead.
	Value string
	Clear bool
}

// SplitSecrets takes the values of secret fields out of a profile's
// configs, so that the profile can be stored and read back without them.
// What the profile says of each secret field is what the caller means: a
// value sets it, an empty value clears it, and a field left out keeps the
// secret prev has (prev is the stored profile, or the zero Profile). It
// returns the profile with the values out and each feature's Secrets
// naming the fields that have a value afterwards, and the changes to make.
func SplitSecrets(p, prev Profile, c Catalogue) (Profile, []SecretChange, error) {
	out := p
	out.Features = make([]FeatureUse, len(p.Features))
	var changes []SecretChange
	for i, u := range p.Features {
		secret := c.SecretFields(u.Feature)
		set := map[string]bool{}
		for _, old := range prev.Features {
			if old.Feature == u.Feature {
				for _, k := range old.Secrets {
					if secret[k] {
						set[k] = true
					}
				}
			}
		}
		cfg := map[string]any{}
		for k, v := range u.Config {
			if !secret[k] {
				cfg[k] = v
				continue
			}
			s, ok := v.(string)
			if !ok && v != nil {
				return out, nil, fmt.Errorf("%s: %s is a secret, which is text", u.Feature, k)
			}
			if s == "" {
				if set[k] {
					changes = append(changes, SecretChange{Feature: u.Feature, Field: k, Clear: true})
				}
				delete(set, k)
				continue
			}
			set[k] = true
			changes = append(changes, SecretChange{Feature: u.Feature, Field: k, Value: s})
		}
		names := make([]string, 0, len(set))
		for k := range set {
			names = append(names, k)
		}
		sort.Strings(names)
		out.Features[i] = FeatureUse{Feature: u.Feature, Config: cfg, Secrets: names}
	}
	// A secret of a feature the profile no longer lists, or of a field it no
	// longer sets, is forgotten with it.
	for _, old := range prev.Features {
		for _, k := range old.Secrets {
			if !slices.ContainsFunc(out.Features, func(u FeatureUse) bool {
				return u.Feature == old.Feature && slices.Contains(u.Secrets, k)
			}) && !slices.ContainsFunc(changes, func(ch SecretChange) bool { return ch.Feature == old.Feature && ch.Field == k }) {
				changes = append(changes, SecretChange{Feature: old.Feature, Field: k, Clear: true})
			}
		}
	}
	return out, changes, nil
}

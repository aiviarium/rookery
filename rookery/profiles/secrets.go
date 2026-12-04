package profiles

import (
	"context"
	"errors"
	"fmt"

	"github.com/aiviarium/rookery/platform/api"
	"github.com/aiviarium/rookery/rookery/provision"
)

// A secret feature field is kept apart from the profile: sealed at rest
// by the platform's secrets, in Rookery's own namespace that no facet
// serves, one value for each field of each host's feature. A revision of
// the profile names the fields that had a value (FeatureUse.Secrets), and
// never holds a value, so no read of a profile returns one.

func secretKey(host [16]byte, feature, field string) api.SecretKey {
	return api.SecretKey{Namespace: api.RookeryNamespace, Name: fmt.Sprintf("profile/%x/%s/%s", host, feature, field)}
}

// applySecrets sets and clears the secrets of a write.
func (s Store) applySecrets(ctx context.Context, h api.Host, by string, changes []provision.SecretChange) error {
	for _, c := range changes {
		k := secretKey(h.ID, c.Feature, c.Field)
		if c.Clear {
			if _, err := s.P.Secrets().Delete(ctx, k); err != nil {
				return fmt.Errorf("forgetting %s of %s: %w", c.Field, c.Feature, err)
			}
			continue
		}
		if err := s.P.Secrets().Set(ctx, k, []byte(c.Value), by); err != nil {
			return fmt.Errorf("keeping %s of %s: %w", c.Field, c.Feature, err)
		}
	}
	return nil
}

// Unseal is a profile with its secret fields' values put back into the
// features' configs, for an apply to carry to the host. The result is not
// stored, logged or shown: it lives as long as the apply's request.
func (s Store) Unseal(ctx context.Context, h api.Host, p provision.Profile) (provision.Profile, error) {
	out := p
	out.Features = make([]provision.FeatureUse, len(p.Features))
	for i, u := range p.Features {
		cfg := make(map[string]any, len(u.Config)+len(u.Secrets))
		for k, v := range u.Config {
			cfg[k] = v
		}
		for _, field := range u.Secrets {
			v, err := s.P.Secrets().Get(ctx, secretKey(h.ID, u.Feature, field))
			if errors.Is(err, api.ErrNotFound) {
				return out, fmt.Errorf("%s of %s is set in %s's profile, but its value is gone: set it again", field, u.Feature, h.Name)
			}
			if err != nil {
				return out, err
			}
			cfg[field] = string(v)
		}
		out.Features[i] = provision.FeatureUse{Feature: u.Feature, Config: cfg, Secrets: u.Secrets}
	}
	return out, nil
}

// forgetSecrets removes the secrets a host's current profile names.
func (s Store) forgetSecrets(ctx context.Context, h api.Host, cur Record) error {
	for _, u := range cur.Profile.Features {
		for _, field := range u.Secrets {
			if _, err := s.P.Secrets().Delete(ctx, secretKey(h.ID, u.Feature, field)); err != nil {
				return err
			}
		}
	}
	return nil
}

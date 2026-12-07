package profiles

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/aiviarium/rookery/rookery/provision"
	"github.com/aiviarium/rookery/rookery/rk"
)

// A feature's declared secrets are kept apart from the profile: sealed at
// rest by the platform's secrets, in Rookery's own namespace that no facet
// serves, one value for each secret of each host's feature. A revision of
// the profile never holds a value, so no read of a profile returns one.

func secretKey(host [16]byte, feature, name string) rk.SecretKey {
	return rk.SecretKey{Namespace: rk.RookeryNamespace, Name: fmt.Sprintf("profile/%x/%s/%s", host, feature, name)}
}

func secretPrefix(host [16]byte, feature string) string {
	return fmt.Sprintf("profile/%x/%s/", host, feature)
}

// SecretNames are the feature's declared secrets that have a value, by
// name, sorted.
func (s Store) SecretNames(ctx context.Context, h rk.Host, feature string) ([]string, error) {
	infos, err := s.P.Secrets().List(ctx, rk.SecretQuery{Namespace: rk.RookeryNamespace, Owners: []string{""}})
	if err != nil {
		return nil, err
	}
	prefix := secretPrefix(h.ID, feature)
	out := []string{}
	for _, info := range infos {
		if name, ok := strings.CutPrefix(info.Key.Name, prefix); ok {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out, nil
}

// SetSecret seals a value of a secret the feature declares, on a feature
// the host's profile lists.
func (s Store) SetSecret(ctx context.Context, h rk.Host, feature, name, value, by string, declared []string) error {
	if err := s.checkSecret(ctx, h, feature, name, declared); err != nil {
		return err
	}
	if err := s.P.Secrets().Set(ctx, secretKey(h.ID, feature, name), []byte(value), by); err != nil {
		return fmt.Errorf("keeping %s of %s: %w", name, feature, err)
	}
	return nil
}

// ClearSecret forgets a value of a secret the feature declares, on a
// feature the host's profile lists.
func (s Store) ClearSecret(ctx context.Context, h rk.Host, feature, name string, declared []string) error {
	if err := s.checkSecret(ctx, h, feature, name, declared); err != nil {
		return err
	}
	if _, err := s.P.Secrets().Delete(ctx, secretKey(h.ID, feature, name)); err != nil {
		return fmt.Errorf("forgetting %s of %s: %w", name, feature, err)
	}
	return nil
}

func (s Store) checkSecret(ctx context.Context, h rk.Host, feature, name string, declared []string) error {
	if !slices.Contains(declared, name) {
		return fmt.Errorf("%w: %s does not declare the secret %s", rk.ErrInvalid, feature, name)
	}
	cur, err := s.Current(ctx, h)
	if err != nil {
		return err
	}
	for _, u := range cur.Profile.Features {
		if u.Feature == feature {
			return nil
		}
	}
	return fmt.Errorf("%w: %s is not in %s's profile", rk.ErrPrecondition, feature, h.Name)
}

// Unseal is a profile with its declared secrets' values put back, for an
// apply to carry to the host. The result is not stored, logged or shown: it
// lives as long as the apply's request.
func (s Store) Unseal(ctx context.Context, h rk.Host, p provision.Profile) (provision.Profile, error) {
	out := p
	out.Features = make([]provision.FeatureUse, len(p.Features))
	for i, u := range p.Features {
		names, err := s.SecretNames(ctx, h, u.Feature)
		if err != nil {
			return out, err
		}
		cfg := make(map[string]any, len(u.Config))
		for k, v := range u.Config {
			cfg[k] = v
		}
		values := make(map[string]string, len(names))
		for _, name := range names {
			v, err := s.P.Secrets().Get(ctx, secretKey(h.ID, u.Feature, name))
			if errors.Is(err, rk.ErrNotFound) {
				return out, fmt.Errorf("%s of %s is set in %s's profile, but its value is gone: set it again", name, u.Feature, h.Name)
			}
			if err != nil {
				return out, err
			}
			values[name] = string(v)
		}
		out.Features[i] = provision.FeatureUse{Feature: u.Feature, Config: cfg, Secrets: names, SecretValues: values}
	}
	return out, nil
}

// forgetSecrets removes the secrets of every feature the profile lists.
func (s Store) forgetSecrets(ctx context.Context, h rk.Host, cur Record) error {
	for _, u := range cur.Profile.Features {
		names, err := s.SecretNames(ctx, h, u.Feature)
		if err != nil {
			return err
		}
		for _, name := range names {
			if _, err := s.P.Secrets().Delete(ctx, secretKey(h.ID, u.Feature, name)); err != nil {
				return err
			}
		}
	}
	return nil
}

// forgetDroppedSecrets removes the secrets of the features cur lists and
// next does not, as a write that drops a feature forgets them.
func (s Store) forgetDroppedSecrets(ctx context.Context, h rk.Host, cur, next provision.Profile) error {
	for _, u := range cur.Features {
		kept := false
		for _, n := range next.Features {
			if n.Feature == u.Feature {
				kept = true
				break
			}
		}
		if kept {
			continue
		}
		names, err := s.SecretNames(ctx, h, u.Feature)
		if err != nil {
			return err
		}
		for _, name := range names {
			if _, err := s.P.Secrets().Delete(ctx, secretKey(h.ID, u.Feature, name)); err != nil {
				return err
			}
		}
	}
	return nil
}

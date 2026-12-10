// Package names checks the names the platform keeps, so the store and its
// fake refuse the same ones.
package names

import (
	"fmt"
	"strings"

	"github.com/aiviarium/rookery/rookery/platform/api"
)

// Rune reports whether r is a lowercase letter, a digit, or one of extra.
func Rune(r rune, extra string) bool {
	return r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || strings.ContainsRune(extra, r)
}

// Group checks a group's name: lowercase letters, digits, - and _, up to
// 63.
func Group(name string) error {
	if name == "" || len(name) > 63 {
		return fmt.Errorf("a group's name is 1 to 63 characters: %w", api.ErrInvalid)
	}
	for _, r := range name {
		if !Rune(r, "-_") {
			return fmt.Errorf("group name %q: use lowercase letters, digits, - and _: %w", name, api.ErrInvalid)
		}
	}
	return nil
}

// Kind is what a principal is as a member of a group.
type Kind int

// The kinds of member a group holds.
const (
	// Person is user:<sub>.
	Person Kind = iota + 1
	// Guest is peer:<hub>/user:<sub>.
	Guest
	// Rookery is group:<name>, a group Rookery keeps.
	Rookery
	// Forwarded is group:<name>@<issuer>, a group the identity provider
	// holds and the hub forwards with a call.
	Forwarded
)

// Member tells what principal p is as a member of a group, or refuses it
// as invalid when it is none of the four kinds.
func Member(p string) (Kind, error) {
	if _, _, ok := api.GuestOf(p); ok {
		return Guest, nil
	}
	switch kind, id, _ := strings.Cut(p, ":"); kind {
	case "user":
		if id != "" {
			return Person, nil
		}
	case "group":
		if api.IsForwardedGroup(p) {
			return Forwarded, nil
		}
		if Group(id) == nil {
			return Rookery, nil
		}
	}
	return 0, fmt.Errorf("%q is not a member a group holds: user:<sub>, peer:<hub>/user:<sub>, group:<name> or group:<name>@<issuer>: %w", p, api.ErrInvalid)
}

// GroupName is the name of a group Rookery keeps, from its principal.
func GroupName(principal string) string { return strings.TrimPrefix(principal, "group:") }

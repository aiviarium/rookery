package api

import (
	"net/url"
	"slices"
	"sort"
	"strings"

	"github.com/aiviarium/sparrow/go/names"
)

// AdminGroup is the group of administrators the identity provider with
// the issuer ID names, which the hub forwards with a call (Actor.Groups).
func AdminGroup(issuerID string) string { return names.IssuerGroup(issuerID, "admin") }

// InAdminGroup reports whether groups, forwarded with a call for the
// principal, hold the admin group of the principal's issuer. A principal
// with no issuer (a node, a static credential) has none.
func InAdminGroup(principal string, groups []string) bool {
	issuer, ok := names.IssuerOf(principal)
	if !ok {
		return false
	}
	g := AdminGroup(issuer)
	for _, x := range groups {
		if x == g {
			return true
		}
	}
	return false
}

// PersonSubject is the subject of a person's principal, as the identity
// provider names it: the part of user:<subject>@<issuer ID> before the
// issuer, decoded. A principal with no issuer (a static credential) is
// taken as the subject itself.
func PersonSubject(principal string) (string, bool) {
	id, ok := strings.CutPrefix(principal, "user:")
	if !ok || id == "" {
		return "", false
	}
	if _, has := names.IssuerOf(principal); has {
		id, _, _ = strings.Cut(id, "@")
	}
	if sub, err := url.PathUnescape(id); err == nil {
		id = sub
	}
	return id, id != ""
}

// UserNamespace is the prefix of the names that belong to a person,
// user.<id>, from their principal: the @ before the issuer and any %
// escape are mapped to - so that it is a name.
func UserNamespace(principal string) string {
	id := strings.TrimPrefix(principal, "user:")
	return "user." + strings.NewReplacer("@", "-at-", "%", "-").Replace(id)
}

// NodeApp is the app namespace a node principal owns: its id with each
// "." written "-" (node:host.0a1b declares host-0a1b). ok is false for a
// principal that is no node.
func NodeApp(principal string) (app string, ok bool) {
	id, ok := strings.CutPrefix(principal, "node:")
	if !ok || id == "" {
		return "", false
	}
	return strings.ReplaceAll(id, ".", "-"), true
}

// IsNodeOf reports whether principal is the node that owns app.
func IsNodeOf(principal, app string) bool {
	owner, ok := NodeApp(principal)
	return ok && owner == app
}

// IsForwardedGroup reports whether p is a group the identity provider
// holds, which the hub forwards with a call: group:<name>@<issuer>.
func IsForwardedGroup(p string) bool {
	_, ok := names.IssuerOf(p)
	return ok && strings.HasPrefix(p, "group:")
}

// ForwardedGroups are those of groups that the identity provider holds. A
// call's other groups are no group of its issuer's, and mean nothing.
func ForwardedGroups(groups []string) []string {
	return slices.DeleteFunc(slices.Clone(groups), func(g string) bool { return !IsForwardedGroup(g) })
}

// PrincipalSet is a call's principal set: the principal, then each of
// found (the groups that hold it, and the forwarded groups) and * for a
// person or a node, sorted and each once.
func PrincipalSet(principal string, found []string) []string {
	rest := slices.DeleteFunc(slices.Clone(found), func(p string) bool { return p == principal })
	if strings.HasPrefix(principal, "user:") || strings.HasPrefix(principal, "node:") {
		rest = append(rest, "*")
	}
	sort.Strings(rest)
	return append([]string{principal}, slices.Compact(rest)...)
}

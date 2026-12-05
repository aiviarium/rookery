package release

import "strings"

// Base is the address of a release's files, with a / at its end.
func (s Source) Base(tag string) string { return s.file(tag, "") }

// GitHubRepo is OWNER/NAME of a repository's address on GitHub, such as
// https://github.com/aiviarium/rookery or the same with .git, or "" for
// any other address.
func GitHubRepo(location string) string {
	rest, ok := strings.CutPrefix(location, "https://github.com/")
	if !ok {
		return ""
	}
	rest = strings.TrimSuffix(strings.TrimSuffix(rest, "/"), ".git")
	owner, name, ok := strings.Cut(rest, "/")
	if !ok || owner == "" || name == "" || strings.ContainsAny(name, "/?#") || strings.ContainsAny(owner, "?#") {
		return ""
	}
	return owner + "/" + name
}

// PreRelease reports whether a tag is a pre-release, such as v0.8.0-rc.1.
func PreRelease(tag string) bool {
	_, pre, ok := parseVersion(tag)
	return ok && pre != ""
}

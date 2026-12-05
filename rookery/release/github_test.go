package release_test

import (
	"testing"

	"github.com/aiviarium/rookery/rookery/release"
)

func TestGitHubRepo(t *testing.T) {
	for in, want := range map[string]string{
		"https://github.com/acme/tools":      "acme/tools",
		"https://github.com/acme/tools.git":  "acme/tools",
		"https://github.com/acme/tools/":     "acme/tools",
		"https://github.com/acme":            "",
		"https://github.com/acme/tools/tree": "",
		"https://git.example/acme/tools":     "",
		"file:///srv/tools":                  "",
	} {
		if got := release.GitHubRepo(in); got != want {
			t.Errorf("GitHubRepo(%s) = %q, want %q", in, got, want)
		}
	}
}

func TestPreRelease(t *testing.T) {
	for tag, want := range map[string]bool{"v1.2.0": false, "1.2.0": false, "v1.2.0-rc.1": true, "nonsense": false} {
		if got := release.PreRelease(tag); got != want {
			t.Errorf("PreRelease(%s) = %v", tag, got)
		}
	}
}

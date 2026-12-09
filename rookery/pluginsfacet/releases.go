package pluginsfacet

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/aiviarium/rookery/rookery/release"
	"github.com/aiviarium/rookery/rookery/rk"
	"github.com/aiviarium/rookery/rookery/webbuild"
)

// BundleFile is the release file that holds a release source's plugins: a
// gzipped tar archive of their folders.
const BundleFile = "rookery-plugin.tar.gz"

// A git source that follows releases takes the commit of the newest
// published release, not of a ref: GitHub's latest release of its
// repository, or a mirror's latest file. A release source has no
// repository: its plugins are the release's BundleFile, and its commit is
// their content's. What the release is (its
// version, where its files are and their SHA-256) is kept by commit, so a
// plugin installed from that commit gives its tasks the release's files
// to fetch, checked, and profile config never names a version.

// ReleaseInfo is the release a commit of a source that follows releases
// is, as the source was when it was checked.
type ReleaseInfo struct {
	Tag     string `json:"tag"`
	Version string `json:"version"`
	// Base is the address of the release's files, with a / at its end.
	Base string `json:"base"`
	// SHA256 is each file's SHA-256 in hex, by name, from SHA256SUMS.
	SHA256 map[string]string `json:"sha256"`
}

// githubAPI and githubDownloads replace GitHub's addresses, and gitEnv
// adds to git's environment (tests).
var (
	githubAPI, githubDownloads string
	gitEnv                     []string
)

// releaseSource is where a source's releases come from: its release
// address when it has one, else GitHub's releases of its repository.
func releaseSource(src Source) (release.Source, error) {
	if src.Kind == KindRelease {
		return release.Source{URL: src.Location}, nil
	}
	if src.ReleaseURL != "" {
		return release.Source{URL: src.ReleaseURL}, nil
	}
	repo := release.GitHubRepo(src.Location)
	if repo == "" {
		return release.Source{}, errNoReleases
	}
	return release.Source{Repo: repo, API: githubAPI, Downloads: githubDownloads}, nil
}

var errNoReleases = fmt.Errorf("%w: a source that follows releases needs a GitHub repository or a release address", rk.ErrInvalid)

func releaseKey(src [16]byte, commit string) string { return "release/" + hexID(src) + "/" + commit }

// PutRelease records the release a commit of a source is.
func (s Store) PutRelease(ctx context.Context, src [16]byte, commit string, r ReleaseInfo) error {
	return s.records().Put(ctx, releaseKey(src, commit), r, nil)
}

// Release is the release a commit of a source is; nil when none was
// recorded.
func (s Store) Release(ctx context.Context, src [16]byte, commit string) (*ReleaseInfo, error) {
	var r ReleaseInfo
	ok, err := s.get(ctx, releaseKey(src, commit), &r)
	if err != nil || !ok {
		return nil, err
	}
	return &r, nil
}

// resolveRelease finds the newest published release of a source: its
// tag's commit (the commit a peeled annotated tag points at, when it is
// one) and what the release is, its SHA256SUMS included. For a release
// source it also answers the plugins, read from the release's BundleFile,
// whose content is the commit.
func resolveRelease(ctx context.Context, src Source) (string, ReleaseInfo, Snapshot, error) {
	rs, err := releaseSource(src)
	if err != nil {
		return "", ReleaseInfo{}, nil, err
	}
	tag, _, err := rs.Latest(ctx)
	if err != nil {
		return "", ReleaseInfo{}, nil, fmt.Errorf("the newest release from %s: %w", rs.Name(), err)
	}
	if release.PreRelease(tag) {
		return "", ReleaseInfo{}, nil, fmt.Errorf("the newest release from %s, %s, is a pre-release, which a source that follows releases passes over", rs.Name(), tag)
	}
	if src.Kind == KindRelease {
		sums, err := rs.Sums(ctx, tag)
		if err != nil {
			return "", ReleaseInfo{}, nil, fmt.Errorf("release %s has no SHA256SUMS yet (%v); the source stays where it is", tag, err)
		}
		sn, err := readBundle(ctx, rs, tag, sums[BundleFile])
		if err != nil {
			return "", ReleaseInfo{}, nil, err
		}
		return snapshotCommit(sn), releaseInfo(rs, tag, sums), sn, nil
	}
	out, err := git(ctx, "", "ls-remote", src.Location, "refs/tags/"+tag, "refs/tags/"+tag+"^{}")
	if err != nil {
		return "", ReleaseInfo{}, nil, err
	}
	var commit string
	for _, line := range strings.Split(out, "\n") {
		c, ref, _ := strings.Cut(line, "\t")
		if len(c) < 40 {
			continue
		}
		if strings.HasSuffix(ref, "^{}") || commit == "" {
			commit = c
		}
	}
	if commit == "" {
		return "", ReleaseInfo{}, nil, fmt.Errorf("%s has no tag %s, which the release %s names", src.Location, tag, tag)
	}
	sums, err := rs.Sums(ctx, tag)
	if err != nil {
		return "", ReleaseInfo{}, nil, fmt.Errorf("release %s has no SHA256SUMS yet (%v); the source stays where it is", tag, err)
	}
	return commit, releaseInfo(rs, tag, sums), nil, nil
}

func releaseInfo(rs release.Source, tag string, sums map[string][]byte) ReleaseInfo {
	info := ReleaseInfo{Tag: tag, Version: strings.TrimPrefix(tag, "v"), Base: rs.Base(tag), SHA256: map[string]string{}}
	for n, sum := range sums {
		info.SHA256[n] = hex.EncodeToString(sum)
	}
	return info
}

// readBundle reads the plugins of a release's BundleFile, checked against
// its SHA-256 in the release's SHA256SUMS.
func readBundle(ctx context.Context, rs release.Source, tag string, sum []byte) (Snapshot, error) {
	if sum == nil {
		return nil, fmt.Errorf("%w: release %s from %s has no %s in its SHA256SUMS", rk.ErrInvalid, tag, rs.Name(), BundleFile)
	}
	dir, err := os.MkdirTemp("", "rookery-source-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	archive, err := rs.Download(ctx, tag, BundleFile, dir, sum)
	if err != nil {
		return nil, err
	}
	content := filepath.Join(dir, "content")
	if err := os.MkdirAll(content, 0o755); err != nil {
		return nil, err
	}
	if _, _, err := webbuild.UnpackAny(archive, content, UploadLimits()); err != nil {
		return nil, fmt.Errorf("%w: %s of release %s: %v", rk.ErrInvalid, BundleFile, tag, err)
	}
	return readTree(content)
}

// checkVersions refuses a commit whose plugins aren't the release's
// version, so the plugins' files and the release's binaries are one
// version.
func checkVersions(ctx context.Context, sn Snapshot, info ReleaseInfo) error {
	ms, err := sn.Manifests(ctx)
	if err != nil {
		return err
	}
	var bad []string
	for id, m := range ms {
		switch {
		case m.Version == "":
			bad = append(bad, id+" doesn't read")
		case m.Version != info.Version:
			bad = append(bad, fmt.Sprintf("%s says %s", id, m.Version))
		}
	}
	if len(bad) > 0 {
		sort.Strings(bad)
		return fmt.Errorf("%w: the plugins at the release %s are not its version %s: %s", rk.ErrPrecondition, info.Tag, info.Version, strings.Join(bad, ", "))
	}
	return nil
}

// readRelease reads a source that follows releases: a new one is pinned
// to the newest release, a pinned one only learns of a newer one, whose
// snapshot and release are kept for review and accept.
func (f *pluginsFacet) readRelease(ctx context.Context, src *Source) error {
	commit, info, sn, err := resolveRelease(ctx, *src)
	if err != nil {
		return err
	}
	if src.Commit != "" && src.Version != "" && (commit == src.Commit || !release.Newer(info.Tag, src.Version)) {
		src.Latest, src.LatestVersion = "", ""
		return nil
	}
	if sn == nil {
		var got string
		if got, sn, err = fetch(ctx, *src, commit); err != nil {
			return err
		}
		if got != commit {
			return fmt.Errorf("the source gave %s for %s", got, commit)
		}
	}
	if err := checkVersions(ctx, sn, info); err != nil {
		return err
	}
	if err := f.s.PutRelease(ctx, src.ID, commit, info); err != nil {
		return err
	}
	// A new source is pinned to the release. One switched to releases in
	// place whose commit already is the release only learns which it is.
	if src.Commit == "" || commit == src.Commit {
		if src.Commit == "" {
			if err := f.pin(ctx, src, commit, sn); err != nil {
				return err
			}
		}
		src.Version, src.Latest, src.LatestVersion = info.Version, "", ""
		return nil
	}
	src.Latest, src.LatestVersion = commit, info.Version
	return f.s.PutSnapshot(ctx, src.ID, commit, sn)
}

// acceptedRelease is the release of a commit a source that follows
// releases moves to, which its check recorded.
func (f *pluginsFacet) acceptedRelease(ctx context.Context, src Source, commit string, sn Snapshot) (*ReleaseInfo, error) {
	if !src.Releases {
		return nil, nil
	}
	info, err := f.s.Release(ctx, src.ID, commit)
	if err != nil {
		return nil, err
	}
	if info == nil {
		return nil, rk.Fail(9, "plugins.no_release", fmt.Sprintf("no release of %s is recorded for %s; check the source again", src.Location, commit))
	}
	if err := checkVersions(ctx, sn, *info); err != nil {
		if errors.Is(err, rk.ErrPrecondition) {
			return nil, rk.Fail(9, "plugins.release_version", err.Error())
		}
		return nil, err
	}
	return info, nil
}

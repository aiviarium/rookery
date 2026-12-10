package forges

import (
	"context"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"

	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
)

const (
	// cloneTimeout bounds one clone, a large repository included.
	cloneTimeout = 30 * time.Minute
	// progressGap is the least time between two progress lines; git draws
	// faster than anyone reads.
	progressGap = 200 * time.Millisecond
	// cleanupTimeout bounds removing a folder this call made.
	cleanupTimeout = time.Minute
)

// scpLike is a git address of the form user@host:path.
var scpLike = regexp.MustCompile(`^[A-Za-z0-9._-]+@[A-Za-z0-9.-]+:[^-][^\s]*$`)

// gitEnv is what every git the facet runs gets: no prompts for credentials,
// and no colour in progress.
var gitEnv = map[string]string{"GIT_TERMINAL_PROMPT": "0", "NO_COLOR": "1"}

// clone clones a repository into a new or empty folder inside the agent's
// file roots, streaming git's progress and then the path.
func (p *provider) clone(ctx context.Context, call *session.ServerCall, in map[string]any) (any, error) {
	rawURL, path := sval.String(in, "url"), sval.String(in, "path")
	branch := sval.String(in, "branch")
	if !cloneURL(rawURL) {
		return nil, session.Errorf(status.InvalidArgument, "%q is not an https, ssh or scp-style address", rawURL)
	}
	if branch != "" && (strings.HasPrefix(branch, "-") || strings.TrimSpace(branch) != branch) {
		return nil, session.Errorf(status.InvalidArgument, "%q is not a branch name", branch)
	}
	dir, err := p.o.Host.Locate(path)
	if err != nil {
		return nil, session.Errorf(status.NotFound, "%v", err)
	}
	if dir == "/" {
		return nil, session.Errorf(status.InvalidArgument, "%q is not a folder to clone into", path)
	}
	// A folder that is there has to be empty; one that isn't is made by
	// git, so check before it does.
	out, err := p.o.Host.Run(ctx, []string{"ls", "-A", dir}, nil)
	created := false
	if err != nil {
		// Only a folder that isn't there may be made. Anything else, such
		// as one the agent cannot read, is refused rather than emptied.
		if !strings.Contains(strings.ToLower(err.Error()), "no such file") {
			return nil, session.Errorf(status.FailedPrecondition, "the folder cannot be read: %v", err)
		}
		created = true
	} else if strings.TrimSpace(string(out)) != "" {
		return nil, session.Errorf(status.FailedPrecondition, "%s is not empty", dir)
	}
	ctx, cancel := context.WithTimeout(ctx, cloneTimeout)
	defer cancel()
	if created {
		if parent := filepath.Dir(dir); parent != "/" && parent != "." {
			if _, err := p.o.Host.Run(ctx, []string{"mkdir", "-p", parent}, nil); err != nil {
				return nil, session.Errorf(status.NotFound, "the folder's parent cannot be made: %v", err)
			}
		}
	}
	if branch != "" {
		if _, err := p.o.Host.Run(ctx, []string{"git", "check-ref-format", "--branch", branch}, gitEnv); err != nil {
			return nil, session.Errorf(status.InvalidArgument, "%q is not a branch name", branch)
		}
	}
	argv := []string{"git", "clone", "--progress"}
	if branch != "" {
		argv = append(argv, "--branch", branch)
	}
	argv = append(argv, "--", rawURL, dir)
	var sendErr error
	send := func(v any) error {
		if sendErr != nil {
			return sendErr
		}
		sendErr = call.Send(ctx, v)
		return sendErr
	}
	var last time.Time
	line := func(s string) {
		if sendErr != nil {
			return
		}
		for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == '\r' || r == '\n' }) {
			if part == "" {
				continue
			}
			if now := p.now(); !last.IsZero() && now.Sub(last) < progressGap {
				continue
			} else {
				last = now
			}
			_ = send(p.t.MustStruct("CloneEvent", map[string]any{"line": part}))
		}
	}
	err = p.o.Host.Stream(ctx, argv, gitEnv, line)
	if err != nil {
		if created {
			cctx, ccancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
			_, _ = p.o.Host.Run(cctx, []string{"rm", "-rf", "--", dir}, nil)
			ccancel()
		}
		return nil, err
	}
	if sendErr != nil {
		return nil, sendErr
	}
	return nil, send(p.t.MustStruct("CloneEvent", map[string]any{"path": dir}))
}

// cloneURL reports whether git may clone from an address: https or ssh with
// a host, or scp-style. Anything else, such as file://, ext::, a local path
// or a leading dash, is refused.
func cloneURL(s string) bool {
	if s == "" || strings.HasPrefix(s, "-") || strings.ContainsAny(s, "\x00\r\n\t ") {
		return false
	}
	if rest, ok := strings.CutPrefix(s, "https://"); ok {
		host, _, _ := strings.Cut(rest, "/")
		return host != "" && !strings.HasPrefix(host, "-")
	}
	if rest, ok := strings.CutPrefix(s, "ssh://"); ok {
		if strings.HasPrefix(rest, "-") {
			return false
		}
		host := rest
		if i := strings.IndexAny(host, "/"); i >= 0 {
			host = host[:i]
		}
		if at := strings.LastIndex(host, "@"); at >= 0 {
			host = host[at+1:]
		}
		// A port is part of the host.
		host, _, _ = strings.Cut(host, ":")
		return host != ""
	}
	return scpLike.MatchString(s)
}

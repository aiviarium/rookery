package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/aiviarium/sparrow/go/session"
	"github.com/aiviarium/sparrow/go/status"
	"github.com/aiviarium/sparrow/go/value"

	"github.com/aiviarium/rookery/rookery/interfaces/conform/sval"
)

// The web build the hub serves in a browser: rookery.web.

const webFacet = "rookery.web"

// webCall makes one call of rookery.web and prints what it answers.
func webCall(ctx context.Context, e *Env, asJSON bool, what, method string, in func(t *sval.Types) (any, error)) error {
	n, err := connect(ctx, e, false)
	if err != nil {
		return err
	}
	defer n.Close()
	t, err := facetTypes(n, webFacet, false)
	if err != nil {
		return err
	}
	var v any
	if in != nil {
		if v, err = in(t); err != nil {
			return err
		}
	}
	cctx, cancel := context.WithTimeout(ctx, FetchWait)
	defer cancel()
	res, err := n.Call(cctx, webFacet, method, v)
	if err != nil {
		return webError(what, err)
	}
	return printWeb(e, t, res, asJSON)
}

// FetchWait is how long a call that fetches or unpacks a build may take.
const FetchWait = 10 * time.Minute

func webError(what string, err error) error {
	switch session.Code(err) {
	case status.FailedPrecondition, status.NotFound, status.InvalidArgument, status.DataLoss, status.ResourceExhausted:
		return fmt.Errorf("cannot %s: %v", what, err)
	}
	return callError(what, err)
}

func printWeb(e *Env, t *sval.Types, res any, asJSON bool) error {
	info, err := t.Fields("WebInfo", res)
	if err != nil {
		return err
	}
	if asJSON {
		m := plainOf(t, "WebInfo", res)
		return printJSON(e.Stdout, m)
	}
	vs, _ := info["versions"].([]any)
	cur := sval.String(info, "current")
	if dir := sval.String(info, "webDir"); dir != "" {
		fmt.Fprintf(e.Stdout, "the hub serves %s, which hub.webDir in server.json names; the versions below are kept, not served\n", dir)
	} else if cur == "" {
		fmt.Fprintln(e.Stdout, "the hub serves no web build yet")
	} else {
		fmt.Fprintf(e.Stdout, "the hub serves version %s\n", cur)
	}
	if s, ok := info["source"]; ok {
		f, _ := t.Fields("WebSource", s)
		fmt.Fprintf(e.Stdout, "source: %s\n", sval.String(f, "url"))
		switch {
		case sval.String(f, "sha256") != "":
			fmt.Fprintf(e.Stdout, "  checksum: %s\n", sval.String(f, "sha256"))
		case sval.String(f, "sha256Url") != "":
			fmt.Fprintf(e.Stdout, "  checksum from: %s\n", sval.String(f, "sha256Url"))
		default:
			fmt.Fprintln(e.Stdout, "  checksum: the file beside the archive with .sha256 added, if there is one")
		}
	} else {
		fmt.Fprintln(e.Stdout, "source: none (`rookery web source set URL` sets one, `rookery web upload FILE` needs none)")
	}
	if c, ok := info["candidate"]; ok {
		f, _ := t.Fields("WebCandidate", c)
		how := "NOT verified: it matched no checksum"
		if b, _ := f["verified"].(bool); b {
			how = "matches the source's checksum"
		}
		if b, _ := f["current"].(bool); b {
			how += "; it is the build the hub serves"
		}
		fmt.Fprintf(e.Stdout, "candidate: %s (%s, fetched %s)\n  %s\n  `rookery web accept %s` serves it\n", sval.String(f, "digest"), size(sval.Uint(f, "size")), whenOf(f["checkedAt"]), how, sval.String(f, "digest"))
	}
	if len(vs) > 0 {
		tw := tabwriter.NewWriter(e.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "VERSION\tFILES\tSIZE\tAT\tBY\tFROM")
		for _, v := range vs {
			f, _ := t.Fields("WebVersion", v)
			id := sval.String(f, "id")
			if id == cur {
				id += " *"
			}
			fmt.Fprintf(tw, "%s\t%d\t%s\t%s\t%s\t%s\n", id, sval.Uint(f, "files"), size(sval.Uint(f, "bytes")), whenOf(f["at"]), orEmpty(f["by"]), orEmpty(f["origin"]))
		}
		return tw.Flush()
	}
	return nil
}

func runWebStatus(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "web status")
	asJSON := fs.Bool("json", false, "print JSON")
	if err := parse(fs, args); err != nil {
		return err
	}
	return webCall(ctx, e, *asJSON, "read the web build's status", "Web.status", nil)
}

func runWebSourceSet(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "web source set")
	sum := fs.String("sha256", "", "the archive's SHA-256 in hex: a fetch that does not match is refused")
	sumURL := fs.String("sha256-url", "", "the address of a file with the SHA-256 (default: the archive's address with .sha256 added, when that exists)")
	pos, err := leading(fs, args, 1, "web source set URL [--sha256 HEX] [--sha256-url URL]")
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usagef("usage: rookery web source set URL [--sha256 HEX] [--sha256-url URL]")
	}
	return webCall(ctx, e, false, "set the web source", "Web.setSource", func(t *sval.Types) (any, error) {
		m := map[string]any{"url": pos[0]}
		if *sum != "" {
			m["sha256"] = strings.ToLower(*sum)
		}
		if *sumURL != "" {
			m["sha256Url"] = *sumURL
		}
		return t.Struct("WebSource", m)
	})
}

func runWebSourceRemove(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "web source remove")
	if err := parse(fs, args); err != nil {
		return err
	}
	return webCall(ctx, e, false, "remove the web source", "Web.removeSource", nil)
}

func runWebCheck(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "web check")
	asJSON := fs.Bool("json", false, "print JSON")
	if err := parse(fs, args); err != nil {
		return err
	}
	return webCall(ctx, e, *asJSON, "check the web source", "Web.check", nil)
}

func runWebAccept(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "web accept")
	yes := fs.Bool("yes", false, "accept the candidate the last check fetched, without naming its digest")
	pos, err := leading(fs, args, 0, "web accept DIGEST | --yes")
	if err != nil {
		return err
	}
	if len(pos) > 1 || len(pos) == 0 && !*yes {
		return usagef("usage: rookery web accept DIGEST (from `rookery web check`), or --yes for the candidate there is")
	}
	digest := ""
	if len(pos) == 1 {
		digest = strings.ToLower(pos[0])
	}
	if digest == "" {
		// --yes: the candidate as it is now.
		n, err := connect(ctx, e, false)
		if err != nil {
			return err
		}
		t, err := facetTypes(n, webFacet, false)
		if err != nil {
			n.Close()
			return err
		}
		cctx, cancel := context.WithTimeout(ctx, CallTimeout)
		res, err := n.Call(cctx, webFacet, "Web.status", nil)
		cancel()
		n.Close()
		if err != nil {
			return webError("read the web build's status", err)
		}
		info, err := t.Fields("WebInfo", res)
		if err != nil {
			return err
		}
		c, ok := info["candidate"]
		if !ok {
			return fmt.Errorf("nothing is waiting to be accepted: `rookery web check` fetches the source first")
		}
		f, _ := t.Fields("WebCandidate", c)
		digest = sval.String(f, "digest")
	}
	return webCall(ctx, e, false, "accept the web build", "Web.accept", func(t *sval.Types) (any, error) {
		return t.Struct("WebAccept", map[string]any{"digest": digest})
	})
}

func runWebUse(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "web use")
	pos, err := leading(fs, args, 1, "web use VERSION")
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usagef("usage: rookery web use VERSION (from `rookery web status`)")
	}
	return webCall(ctx, e, false, "switch the web build", "Web.use", func(t *sval.Types) (any, error) {
		return t.Struct("WebUse", map[string]any{"id": strings.TrimSuffix(pos[0], " *")})
	})
}

func runWebUpload(ctx context.Context, e *Env, args []string) error {
	fs := flags(e, "web upload")
	sum := fs.String("sha256", "", "the archive's SHA-256 in hex, checked when it has arrived")
	pos, err := leading(fs, args, 1, "web upload FILE|- [--sha256 HEX]")
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usagef("usage: rookery web upload FILE|- [--sha256 HEX]")
	}
	r := e.Stdin
	var sz uint64
	if pos[0] != "-" {
		f, err := os.Open(pos[0])
		if err != nil {
			return err
		}
		defer f.Close()
		if st, err := f.Stat(); err == nil {
			sz = uint64(st.Size())
		}
		r = f
	}
	n, err := connect(ctx, e, false)
	if err != nil {
		return err
	}
	defer n.Close()
	t, err := facetTypes(n, webFacet, false)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, FetchWait)
	defer cancel()
	m := map[string]any{"data": value.Token(1)}
	if *sum != "" {
		m["sha256"] = strings.ToLower(*sum)
	}
	if sz > 0 {
		m["size"] = sz
	}
	in, err := t.Struct("WebUpload", m)
	if err != nil {
		return err
	}
	cc, err := n.Open(ctx, webFacet, "Web.upload", in, nil)
	if err != nil {
		return webError("upload the web build", err)
	}
	w := cc.Writer(ctx, 1)
	if _, err := io.Copy(w, r); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	res, err := cc.Response(ctx)
	if err != nil {
		return webError("upload the web build", err)
	}
	return printWeb(e, t, res, false)
}

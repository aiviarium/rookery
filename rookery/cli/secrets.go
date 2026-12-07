package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

// A feature's declared secrets are never on a command line, where the shell
// history and the process list would keep them. A value is read from
// standard input, one line for each --secret, or asked for without echo when
// standard input is a terminal.

// secretRef is feature:name of a --secret or --clear-secret.
type secretRef struct{ feature, field string }

func parseSecretRef(s string) (secretRef, error) {
	if strings.Contains(s, "=") {
		return secretRef{}, usagef("a secret's value is never on the command line; name it as plugin/feature:name and give the value on standard input or at the prompt")
	}
	f, field, ok := strings.Cut(s, ":")
	if !ok || !strings.Contains(f, "/") || field == "" {
		return secretRef{}, usagef("%q is not plugin/feature:name", s)
	}
	return secretRef{f, field}, nil
}

// checkSecretRef is an error unless the feature declares such a secret.
func checkSecretRef(c *catalogue, r secretRef) error {
	if _, ok := c.features[r.feature]; !ok {
		return usagef("there is no feature %s; `rookery profile features` lists them", r.feature)
	}
	if !c.secrets[r.feature][r.field] {
		return usagef("%s has no secret %s", r.feature, r.field)
	}
	return nil
}

// readSecrets reads a value for each ref, in order. From a terminal each is
// asked for without echo; otherwise each is a line of standard input.
func readSecrets(e *Env, refs []secretRef) ([]string, error) {
	out := make([]string, 0, len(refs))
	var in *bufio.Reader
	for _, r := range refs {
		var v string
		if f, ok := e.Stdin.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
			fmt.Fprintf(e.Stderr, "%s %s: ", r.feature, r.field)
			b, err := term.ReadPassword(int(f.Fd()))
			fmt.Fprintln(e.Stderr)
			if err != nil {
				return nil, err
			}
			v = string(b)
		} else {
			if in == nil {
				in = bufio.NewReader(io.LimitReader(e.Stdin, 64<<10))
			}
			line, err := in.ReadString('\n')
			if err != nil && (!errors.Is(err, io.EOF) || line == "") {
				return nil, usagef("standard input has no value for %s %s; give one line for each --secret", r.feature, r.field)
			}
			v = strings.TrimRight(line, "\r\n")
		}
		if v == "" {
			return nil, usagef("the value of %s %s is empty; --clear-secret removes it", r.feature, r.field)
		}
		out = append(out, v)
	}
	return out, nil
}

package media

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// EnrolOptions configure Enrol.
type EnrolOptions struct {
	// Dir is StateDir.
	Dir string
	// Join enrols this machine with an invite: `rookery host join`.
	Join func(ctx context.Context, invite string, en Enrolment) error
	// Enrolled says whether the machine is enrolled already.
	Enrolled func() bool
	// In and Out are the console.
	In  io.Reader
	Out io.Writer
	// Tries and Pause pace the attempts with a baked invite, which fail
	// while the network is still coming up; Attempt bounds each one.
	Tries   int
	Pause   time.Duration
	Attempt time.Duration
}

// ErrNoInvite is returned when the console closed before an invite came.
var ErrNoInvite = errors.New("no invite was given")

// Enrol runs on the first boot of a machine installed from the media. It
// joins with the invite the media carried; failing that, or without one,
// it asks for an invite on the console until one works or the person
// skips with an empty line. The invite file is removed once used.
func Enrol(ctx context.Context, o EnrolOptions) error {
	if o.Out == nil {
		o.Out = io.Discard
	}
	if o.Tries <= 0 {
		o.Tries = 8
	}
	if o.Pause <= 0 {
		o.Pause = 15 * time.Second
	}
	if o.Attempt <= 0 {
		o.Attempt = 2 * time.Minute
	}
	if o.Enrolled != nil && o.Enrolled() {
		fmt.Fprintln(o.Out, "rookery: this machine is enrolled already")
		return nil
	}
	var en Enrolment
	if b, err := os.ReadFile(filepath.Join(o.Dir, "enrol.json")); err == nil {
		if err := json.Unmarshal(b, &en); err != nil {
			return fmt.Errorf("%s/enrol.json: %w", o.Dir, err)
		}
	}
	file := filepath.Join(o.Dir, "invite")
	done := func() error {
		_ = os.Remove(file)
		fmt.Fprintln(o.Out, "rookery: enrolled; this machine is managed by Rookery now")
		return nil
	}
	try := func(invite string, tries int) error {
		var err error
		for i := 1; i <= tries; i++ {
			actx, cancel := context.WithTimeout(ctx, o.Attempt)
			err = o.Join(actx, invite, en)
			cancel()
			if err == nil {
				return nil
			}
			fmt.Fprintf(o.Out, "rookery: joining failed (try %d of %d): %v\n", i, tries, err)
			if i < tries {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(o.Pause):
				}
			}
		}
		return err
	}
	if b, err := os.ReadFile(file); err == nil && strings.TrimSpace(string(b)) != "" {
		fmt.Fprintln(o.Out, "rookery: joining with the invite from the installer media")
		if err := try(strings.TrimSpace(string(b)), o.Tries); err == nil {
			return done()
		}
		fmt.Fprintln(o.Out, "rookery: the media's invite did not work; it may have expired or been used")
	}
	if o.In == nil {
		return ErrNoInvite
	}
	r := bufio.NewReader(o.In)
	for {
		fmt.Fprint(o.Out, "\nThis machine was installed from Rookery's media and is not enrolled yet.\n"+
			"Make an invite with `rookery host invite NAME`, paste it here and press Enter.\n"+
			"An empty line skips this; enrol later with `sudo rookery host join INVITE`.\n"+
			"Invite: ")
		line, err := r.ReadString('\n')
		line = strings.TrimSpace(line)
		if line == "" {
			if err != nil {
				return ErrNoInvite
			}
			fmt.Fprintln(o.Out, "rookery: skipped; this asks again on the next boot")
			return nil
		}
		if jerr := try(line, 3); jerr == nil {
			return done()
		}
		if err != nil {
			return ErrNoInvite
		}
	}
}

//go:build !linux

package cli

import (
	"context"
	"errors"
)

var errHostSide = errors.New("this command runs on a Linux host; rookeryd and box are Linux only")

func openBox(context.Context) (*hostConn, error) { return nil, errHostSide }

func runHostJoin(context.Context, *Env, []string) error { return errHostSide }

func runHostRehome(context.Context, *Env, []string) error { return errHostSide }

func runHostStart(context.Context, *Env, []string) error { return errHostSide }

func runHostd(context.Context, *Env, []string) error { return errHostSide }

func runTerminalsHolder(context.Context, *Env, []string) error { return errHostSide }

func runBoxOpen(context.Context, *Env, []string) error { return errHostSide }

func runBoxRun(context.Context, *Env, []string) error { return errHostSide }

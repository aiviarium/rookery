package boxdesktop

import (
	"context"
	"io"
	"os/exec"
)

// startProcess starts a program that keeps running, such as a recording,
// and answers its pid. Its output is dropped: a recording writes its file.
func startProcess(_ context.Context, argv []string) (int, error) {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	// Reap it when it ends, so it leaves no zombie while this program lives.
	go func() { _ = cmd.Wait() }()
	return cmd.Process.Pid, nil
}

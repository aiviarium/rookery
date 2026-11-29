// Command rookery is a stand-in for the real binary in the pre-built image:
// it only answers the commands the timing script calls.
package main

import (
	"fmt"
	"os"
)

func main() {
	args := os.Args[1:]
	switch {
	case len(args) == 1 && args[0] == "version":
		fmt.Println("rookery stub 0.0.0")
	case len(args) >= 2 && args[0] == "host" && args[1] == "join":
		// The real command installs Nebula and rookeryd. The stub writes a marker.
		if err := os.WriteFile("/var/lib/rookery-joined", []byte("ok\n"), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("joined")
	default:
		fmt.Fprintln(os.Stderr, "usage: rookery version | rookery host join INVITE")
		os.Exit(2)
	}
}

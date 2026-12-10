// Command conformance checks the storage contract's named checks.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/aiviarium/rookery/rookery/platform/internal/conformance"
)

func main() {
	spec := flag.String("specs", "", "the rookery spec directory, which holds storage/")
	root := flag.String("root", ".", "the Go tree to search")
	flag.Parse()
	if *spec == "" {
		fmt.Fprintln(os.Stderr, "conformance: -specs is required")
		os.Exit(2)
	}
	if err := conformance.Report(*spec, *root); err != nil {
		fmt.Fprintln(os.Stderr, "conformance:", err)
		os.Exit(1)
	}
}

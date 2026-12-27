//go:build !personalsetup

// EasyTier installer accepts only fixed installation actions, never executable paths.
package main

import (
	"errors"
	"fmt"
	"os"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		if errors.Is(err, errRebootRequired) {
			os.Exit(3010)
		}
		os.Exit(1)
	}
}

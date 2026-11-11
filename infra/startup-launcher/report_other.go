//go:build !windows

package main

import (
	"fmt"
	"os"
)

func reportStartupError(err error) {
	fmt.Fprintf(os.Stderr, "[seelex-startup] %v\n", err)
}

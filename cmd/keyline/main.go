// Keyline is a native, Redis-only desktop client. This entry point owns
// nothing: package app builds the services, package ui holds the views.
package main

import (
	"fmt"
	"os"

	"github.com/barats/keyline/internal/app"
)

func main() {
	a, err := app.New()
	if err != nil {
		fmt.Fprintln(os.Stderr, "keyline:", err)
		os.Exit(1)
	}
	if err := a.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "keyline:", err)
		os.Exit(1)
	}
	a.Shutdown()
}

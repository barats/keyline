//go:build e2e

// The automation plugin behind a build tag: with -tags e2e and
// MYGO_AUTOMATION=<socket>, another process can drive the prototype and
// capture its window. Release builds leave this out.
package main

import _ "github.com/egoist/mygo/plugins/automation"

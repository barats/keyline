package app

import "errors"

// ErrAnotherInstance reports that Keyline already runs and has been
// asked to focus; the second launch exits quietly.
var ErrAnotherInstance = errors.New("keyline is already running")

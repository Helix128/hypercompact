package session

import "errors"

var ErrDiverged = errors.New("session replay differs; start a new session")

// ErrAmbiguousRef reports a recovery-ID prefix that matches more than one stored original.
var ErrAmbiguousRef = errors.New("ambiguous reference prefix; pass more hex digits or --session")

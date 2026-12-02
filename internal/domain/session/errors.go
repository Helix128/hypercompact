package session

import "errors"

var ErrDiverged = errors.New("session replay differs; start a new session")

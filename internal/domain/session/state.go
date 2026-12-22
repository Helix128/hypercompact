package session

import "time"

type Decision struct {
	Hash     string `json:"hash"`
	Kind     string `json:"kind,omitempty"`
	View     string `json:"view,omitempty"`
	Original string `json:"original,omitempty"`
	ID       string `json:"id,omitempty"`
	// Seq is the recording order of a transformed decision (0 for legacy state).
	Seq uint64 `json:"seq,omitempty"`
}
type State struct {
	Stats      Stats               `json:"stats"`
	History    History             `json:"history,omitempty"`
	Version    int                 `json:"version"`
	Generation string              `json:"generation,omitempty"`
	Workspace  string              `json:"workspace"`
	Writer     string              `json:"writer"`
	RecoverCmd string              `json:"recover_cmd,omitempty"`
	Expires    time.Time           `json:"expires"`
	Calls      map[string]string   `json:"calls"`
	Decisions  map[string]Decision `json:"decisions"`
	Failures   []Failure           `json:"failures,omitempty"`
	// Shells lists the agents that have run a shell command ("" is the main conversation).
	Shells []string `json:"shells,omitempty"`
}

// Failure records one non-zero shell exit so it can be restated after native compaction.
type Failure struct {
	Command string `json:"command"`
	Exit    int    `json:"exit"`
}

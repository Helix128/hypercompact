package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"hypercompact/internal/adapters/storage/fs"
	"hypercompact/internal/domain/compact"
)

func persistCandidates() error {
	in, out := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	var request struct {
		Original string
		Trials   int
	}
	if err := in.Decode(&request); err != nil {
		return err
	}
	if request.Trials < 1 || request.Trials > 32 {
		return errors.New("require 1..32 trials")
	}
	workspace, err := os.MkdirTemp("", "hc-router-probe-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(workspace)
	root := filepath.Join(workspace, "state")
	const writer = "router-probe"
	store, session, err := fs.Create(root, workspace, writer)
	if err != nil {
		return err
	}
	defer store.Close()
	views := make([]string, 0, request.Trials)
	for n := range request.Trials {
		var protocolErr error
		view, err := store.ProjectRouted(fmt.Sprintf("trial-%d", n), "auto", request.Original, 1, func(c compact.Candidate) (compact.Costs, bool) {
			var cost compact.Costs
			if protocolErr == nil {
				protocolErr = out.Encode(struct {
					Trial     int
					Candidate compact.Candidate
				}{n, c})
			}
			if protocolErr == nil {
				protocolErr = in.Decode(&cost)
			}
			return cost, protocolErr == nil
		})
		if err := errors.Join(err, protocolErr); err != nil {
			return err
		}
		views = append(views, view)
	}
	refs, err := store.RecentRefs(0)
	if err != nil {
		return err
	}
	if err := store.Close(); err != nil {
		return err
	}
	reopened, err := fs.Open(root, workspace, session, writer)
	if err != nil {
		return err
	}
	defer reopened.Close()
	recovered := make(map[string]string, len(refs))
	for _, ref := range refs {
		recovered[ref], err = reopened.Show(ref)
		if err != nil {
			return err
		}
	}
	return out.Encode(struct {
		Views     []string
		Recovered map[string]string
	}{views, recovered})
}

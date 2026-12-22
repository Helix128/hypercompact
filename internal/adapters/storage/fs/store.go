// Package session persists private, replay-stable projections of tool output.
package fs

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"hypercompact/internal/adapters/filelock"
	"hypercompact/internal/domain/compact"
	domain "hypercompact/internal/domain/session"
)

const maxStore = 64 << 20
const maxMetadata = 1 << 20
const lifetime = 24 * time.Hour
const defaultRecoverCmd = "hypercomp show"
const stateVersion = 2
const metadataVersion = 1

var identifier = regexp.MustCompile(`^[0-9a-f]{32}$`)

// refPattern accepts a full recovery ID or a unique prefix of at least 8 hex digits.
var refPattern = regexp.MustCompile(`^[0-9a-f]{8,32}$`)

// ShortRefLen is the recovery-ID length minted for hook sessions.
const ShortRefLen = 12

const maxFailures = 8
const maxFailureCommand = 160

// The shell-agent set is bounded; a dropped or oversized agent keeps whole results.
const maxShells = 256
const maxAgentID = 128

var recoverPattern = regexp.MustCompile(`^[a-z0-9._-]+ [a-z0-9._-]+$`)
var errCorruptMeta = errors.New("invalid session metadata")
var errCorruptState = errors.New("invalid session state")
var errInvalidFile = errors.New("invalid session file")
var errQuota = errors.New("session quota exceeded")
var ErrDiverged = domain.ErrDiverged

type decision = domain.Decision
type state = domain.State

type metadata struct {
	Version    int       `json:"version"`
	Generation string    `json:"generation"`
	Stats      Stats     `json:"stats"`
	Expires    time.Time `json:"expires"`
}

type statePayload struct {
	Version    int                 `json:"version"`
	Generation string              `json:"generation"`
	Workspace  string              `json:"workspace"`
	Writer     string              `json:"writer"`
	RecoverCmd string              `json:"recover_cmd,omitempty"`
	Calls      map[string]string   `json:"calls"`
	Decisions  map[string]decision `json:"decisions"`
	History    domain.History      `json:"history,omitempty"`
	Failures   []domain.Failure    `json:"failures,omitempty"`
	Shells     []string            `json:"shells,omitempty"`
}

func payload(d state) statePayload {
	return statePayload{stateVersion, d.Generation, d.Workspace, d.Writer, d.RecoverCmd, d.Calls, d.Decisions, d.History, d.Failures, d.Shells}
}

type storedState struct {
	data   state
	legacy bool
}

type Store struct {
	mu       sync.Mutex
	dir      string
	lock     *os.File
	readOnly bool
	data     state
	// shortRefs mints ShortRefLen-hex recovery IDs instead of 32 hex.
	shortRefs bool
}

func randomID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func shortID() (string, error) {
	b := make([]byte, ShortRefLen/2)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// UseShortRefs makes this handle mint ShortRefLen-hex recovery IDs. Existing
// decisions keep their stored IDs, so older 32-hex references still verify.
func (s *Store) UseShortRefs() { s.mu.Lock(); s.shortRefs = true; s.mu.Unlock() }

func canonical(path string) (string, error) {
	p, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(p)
}

// WorkspaceKey canonicalizes dir and normalizes git worktrees and repository
// subdirectories to the canonical main repository root. Non-git directories,
// bare repositories, and environments without git return the canonical dir.
func WorkspaceKey(dir string) (string, error) {
	return workspaceKey(dir)
}

// gitTimeout bounds the git probe so a hung git never blocks a hook.
var gitTimeout = 2 * time.Second

func workspaceKey(dir string) (string, error) {
	canon, err := canonical(dir)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", canon, "rev-parse", "--path-format=absolute", "--git-common-dir")
	cmd.Env = cleanGitEnv()
	out, err := cmd.Output()
	if err != nil {
		return canon, nil
	}
	commonDir := strings.TrimRight(string(out), "\r\n")
	if commonDir == "" {
		return canon, nil
	}
	if !filepath.IsAbs(commonDir) {
		commonDir = filepath.Join(canon, commonDir)
	}
	commonDir = filepath.Clean(commonDir)
	if filepath.Base(commonDir) != ".git" {
		return canon, nil
	}
	repoRoot := filepath.Dir(commonDir)
	fi, err := os.Stat(repoRoot)
	if err != nil || !fi.IsDir() {
		return canon, nil
	}
	canonRoot, err := canonical(repoRoot)
	if err != nil {
		return canon, nil
	}
	return canonRoot, nil
}

func cleanGitEnv() []string {
	env := os.Environ()
	clean := make([]string, 0, len(env))
	for _, kv := range env {
		k, _, ok := strings.Cut(kv, "=")
		if !ok || strings.HasPrefix(k, "GIT_") {
			continue
		}
		clean = append(clean, kv)
	}
	return clean
}
func checkRoot(root string) (string, error) {
	p, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	if err = makePrivateRoot(p); err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", err
	}
	if !samePath(resolved, p) {
		return "", fmt.Errorf("symlink in session root: %q resolved to %q", p, resolved)
	}
	if err = privateDir(p); err != nil {
		return "", err
	}
	return p, nil
}

// lockWait bounds how long a session opener retries a busy lock, so parallel
// hook calls serialize instead of failing. cleanup never waits.

func acquire(dir string, wait time.Duration) (*os.File, error) {
	path := filepath.Join(dir, "lock")
	f, err := filelock.Open(path)
	if err != nil {
		return nil, err
	}
	if err = checkPrivateFile(f); err != nil {
		f.Close()
		return nil, err
	}
	deadline := time.Now().Add(wait)
	for {
		if err = filelock.Try(f); !filelock.Busy(err) || !time.Now().Before(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil {
		f.Close()
		return nil, errors.New("session already in use")
	}
	if _, err := os.Lstat(filepath.Join(dir, ".retired")); err == nil || !errors.Is(err, os.ErrNotExist) {
		f.Close()
		return nil, errors.New("session retired")
	}
	// A waiter may still hold the old lock handle after expiry cleanup has
	// retired that session directory. It must not modify a new session.
	locked, lockErr := f.Stat()
	current, pathErr := os.Lstat(path)
	if lockErr != nil || pathErr != nil || !os.SameFile(locked, current) {
		f.Close()
		return nil, errors.New("session retired while waiting for its lock")
	}
	return f, nil
}

func openPrivateFile(dir, name string) (*os.File, os.FileInfo, error) {
	f, err := openStateFile(filepath.Join(dir, name))
	if err != nil {
		return nil, nil, err
	}
	if err = checkPrivateFile(f); err != nil {
		f.Close()
		return nil, nil, err
	}
	fi, err := f.Stat()
	maxSize := int64(maxStore)
	if name == "meta.json" {
		maxSize = maxMetadata
	}
	if err != nil || fi.Size() > maxSize {
		f.Close()
		return nil, nil, errInvalidFile
	}
	return f, fi, nil
}

// readMetadata decodes meta.json only. Missing file returns os.ErrNotExist;
// invalid content or an invalid file returns errCorruptMeta; other I/O errors
// are returned unchanged.
func readMetadata(dir string) (metadata, error) {
	mf, _, err := openPrivateFile(dir, "meta.json")
	if errors.Is(err, os.ErrNotExist) {
		return metadata{}, err
	}
	if errors.Is(err, errInvalidFile) {
		return metadata{}, errCorruptMeta
	}
	if err != nil {
		return metadata{}, err // transient (EMFILE, EIO, EACCES): never treated as corrupt
	}
	defer mf.Close()
	var m metadata
	if err = json.NewDecoder(mf).Decode(&m); err != nil || m.Version != metadataVersion || m.Expires.IsZero() {
		return metadata{}, errCorruptMeta
	}
	return m, nil
}

func loadStored(dir string) (storedState, error) {
	f, _, err := openPrivateFile(dir, "state.json")
	if errors.Is(err, errInvalidFile) {
		return storedState{}, errCorruptState
	}
	if err != nil {
		return storedState{}, err
	}
	defer f.Close()
	var d state
	dec := json.NewDecoder(f)
	err = dec.Decode(&d)
	if err == nil {
		// Trailing data after the JSON value means a torn or tampered file.
		if _, e := dec.Token(); e != io.EOF {
			err = errCorruptState
		}
	}
	if err != nil || (d.Version != 1 && d.Version != stateVersion) || d.Calls == nil || d.Decisions == nil {
		return storedState{}, errCorruptState
	}

	if d.Version == 1 {
		if d.Expires.IsZero() {
			return storedState{}, errCorruptState
		}
	} else {
		if !identifier.MatchString(d.Generation) {
			return storedState{}, errCorruptState
		}
		m, metaErr := readMetadata(dir)
		if errors.Is(metaErr, os.ErrNotExist) {
			return storedState{}, errCorruptMeta
		}
		if metaErr != nil {
			return storedState{}, metaErr
		}
		if m.Generation != d.Generation {
			return storedState{}, errCorruptMeta
		}
		d.Stats, d.Expires = m.Stats, m.Expires
	}
	stampSeq(d.Decisions) // legacy decisions get a stable order before anything newer is recorded
	return storedState{data: d, legacy: d.Version == 1}, nil
}

func removeMetadata(dir string) error {
	err := os.Remove(filepath.Join(dir, "meta.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return syncDir(dir)
}

func removeState(dir string) error {
	err := os.Remove(filepath.Join(dir, "state.json"))
	if err != nil {
		return err
	}
	return syncDir(dir)
}

func quarantineState(dir string) error {
	err := replaceState(filepath.Join(dir, "state.json"), filepath.Join(dir, "state.json.corrupt"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return syncDir(dir)
}

func validWriter(w string) bool { return len(w) > 0 && len(w) <= 128 }
func validRecoverCmd(cmd string) bool {
	return cmd == "" || cmd == "hypercomp codex show" || (len(cmd) <= 64 && recoverPattern.MatchString(cmd))
}
func Create(root, workspace, writer string) (*Store, string, error) {
	return CreateWithRecover(root, workspace, writer, "")
}
func CreateWithRecover(root, workspace, writer, recoverCmd string) (*Store, string, error) {
	if !validWriter(writer) {
		return nil, "", errors.New("invalid writer")
	}
	if !validRecoverCmd(recoverCmd) {
		return nil, "", errors.New("invalid recover command")
	}
	root, err := checkRoot(root)
	if err != nil {
		return nil, "", err
	}
	workspace, err = workspaceKey(workspace)
	if err != nil {
		return nil, "", err
	}
	generation, err := randomID()
	if err != nil {
		return nil, "", err
	}
	cleanup(root)
	id, err := randomID()
	if err != nil {
		return nil, "", err
	}
	dir := filepath.Join(root, id)
	if err = makePrivateDir(dir); err != nil {
		return nil, "", err
	}
	lock, err := acquire(dir, lockWait)
	if err != nil {
		os.RemoveAll(dir)
		return nil, "", err
	}
	s := &Store{dir: dir, lock: lock, data: state{Version: stateVersion, Generation: generation, Workspace: workspace, Writer: writer, RecoverCmd: recoverCmd, Expires: time.Now().Add(lifetime), Calls: map[string]string{}, Decisions: map[string]decision{}}}
	if err = s.saveMetadata(s.data); err == nil {
		err = s.save(s.data)
	}
	if err != nil {
		s.lock.Close()
		os.RemoveAll(dir)
		return nil, "", err
	}
	return s, id, nil
}
func OpenReadOnly(root, workspace, id string) (*Store, error) {
	return openReadOnly(root, workspace, id, true)
}

func openReadOnly(root, workspace, id string, normalizeWorkspace bool) (*Store, error) {
	if !identifier.MatchString(id) {
		return nil, errors.New("invalid session")
	}
	p, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil || !samePath(resolved, p) {
		return nil, errors.New("session unavailable")
	}
	if err = privateDir(p); err != nil {
		return nil, errors.New("session unavailable")
	}
	if normalizeWorkspace {
		workspace, err = workspaceKey(workspace)
		if err != nil {
			return nil, err
		}
	}
	dir := filepath.Join(p, id)
	if err = privateDir(dir); err != nil {
		return nil, errors.New("session unavailable")
	}
	stored, err := loadStored(dir)
	if err != nil {
		return nil, errors.New("invalid session state")
	}
	data := stored.data
	if data.Workspace != workspace || !time.Now().Before(data.Expires) {
		return nil, errors.New("session unavailable or expired")
	}
	return &Store{dir: dir, readOnly: true, data: data}, nil
}

// OpenOrCreate opens an existing deterministic session or initializes a new one.
func OpenOrCreate(root, workspace, id, writer, recoverCmd string) (*Store, error) {
	if !identifier.MatchString(id) {
		return nil, errors.New("invalid session")
	}
	if !validWriter(writer) {
		return nil, errors.New("invalid writer")
	}
	if !validRecoverCmd(recoverCmd) {
		return nil, errors.New("invalid recover command")
	}
	root, err := checkRoot(root)
	if err != nil {
		return nil, err
	}
	workspace, err = workspaceKey(workspace)
	if err != nil {
		return nil, err
	}
	cleanup(root)
	dir := filepath.Join(root, id)
	if err = makePrivateDir(dir); err != nil && !os.IsExist(err) {
		return nil, err
	}
	if err = privateDir(dir); err != nil {
		return nil, errors.New("session directory is not private")
	}
	lock, err := acquire(dir, lockWait)
	if err != nil {
		return nil, err
	}
	s := &Store{dir: dir, lock: lock}
	fail := func(e error) (*Store, error) { lock.Close(); return nil, e }
	stored, err := loadStored(dir)
	if err == nil && time.Now().Before(stored.data.Expires) {
		if stored.data.Workspace != workspace || stored.data.Writer != writer {
			return fail(errors.New("session workspace or writer mismatch"))
		}
		s.data = stored.data
		if stored.legacy {
			if err = s.migrateLegacy(); err != nil {
				return fail(err)
			}
		}
		return s, nil
	} else if err != nil && !errors.Is(err, os.ErrNotExist) && !errors.Is(err, errCorruptMeta) && !errors.Is(err, errCorruptState) {
		return fail(err)
	}
	if err == nil {
		if err = removeState(dir); err != nil {
			return fail(err)
		}
	} else if errors.Is(err, errCorruptState) {
		// Quarantine rather than delete so the bad bytes stay inspectable;
		// the directory (and the quarantined file) ages out via cleanup.
		if err = quarantineState(dir); err != nil {
			return fail(err)
		}
	}
	if err = removeMetadata(dir); err != nil {
		return fail(err)
	}
	generation, err := randomID()
	if err != nil {
		return fail(err)
	}
	s.data = state{
		Version:    stateVersion,
		Generation: generation,
		Workspace:  workspace,
		Writer:     writer,
		RecoverCmd: recoverCmd,
		Expires:    time.Now().Add(lifetime),
		Calls:      map[string]string{},
		Decisions:  map[string]decision{},
	}
	if err = s.saveMetadata(s.data); err == nil {
		err = s.save(s.data)
	}
	if err != nil {
		return fail(err)
	}
	return s, nil
}

// SessionSummary describes a non-expired session in a workspace.
type SessionSummary struct {
	ID        string    `json:"id"`
	Workspace string    `json:"workspace"`
	Writer    string    `json:"writer"`
	Expires   time.Time `json:"expires"`
	Stats     Stats     `json:"stats"`
}

// visitSessions opens each workspace-scoped session at most once, in ID order.
// Returning false stops the walk after the current read-only handle is closed.
func visitSessions(root, workspace string, visit func(string, *Store) bool) error {
	p, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if !samePath(resolved, p) || privateDir(p) != nil {
		return errors.New("session root unavailable")
	}
	if workspace != "" {
		workspace, err = workspaceKey(workspace)
		if err != nil {
			return err
		}
	}
	entries, err := os.ReadDir(p)
	if err != nil {
		return err
	}
	if workspace == "" {
		return nil
	}
	for _, entry := range entries {
		if !entry.IsDir() || !identifier.MatchString(entry.Name()) {
			continue
		}
		s, err := openReadOnly(p, workspace, entry.Name(), false)
		if err != nil {
			continue
		}
		more := visit(entry.Name(), s)
		_ = s.Close()
		if !more {
			break
		}
	}
	return nil
}

// ListSessions returns non-expired sessions in the given workspace.
func ListSessions(root, workspace string) ([]SessionSummary, error) {
	var out []SessionSummary
	err := visitSessions(root, workspace, func(id string, s *Store) bool {
		out = append(out, SessionSummary{
			ID:        id,
			Workspace: s.data.Workspace,
			Writer:    s.data.Writer,
			Expires:   s.data.Expires,
			Stats:     s.data.Stats,
		})
		return true
	})
	return out, err
}

// FindByRef searches workspace-scoped sessions under root for a stored original reference ID.
// A prefix must match in exactly one session; a full 32-hex ID stops at the first hit.
// ponytail: opens every live session in the workspace (O(sessions) loads and
// locks, 12-hex short IDs never stop early). Callers that know the session ID
// already skip this and use OpenReadOnly+Show (see hookscli.readWorkspaceOriginal);
// if the unknown-session path gets hot, add a ref->session index file per workspace.
func FindByRef(root, workspace, refID string) (string, string, error) {
	if !refPattern.MatchString(refID) {
		return "", "", errors.New("invalid reference")
	}
	var original, sessionID string
	var ambiguous bool
	err := visitSessions(root, workspace, func(id string, s *Store) bool {
		orig, err := s.Show(refID)
		if errors.Is(err, domain.ErrAmbiguousRef) || (err == nil && sessionID != "") {
			ambiguous = true
			return false
		}
		if err != nil {
			return true
		}
		original, sessionID = orig, id
		return len(refID) < 32
	})
	if err != nil {
		return "", "", err
	}
	if ambiguous {
		return "", "", domain.ErrAmbiguousRef
	}
	if sessionID == "" {
		return "", "", errors.New("reference unavailable")
	}
	return original, sessionID, nil
}

func Open(root, workspace, id, writer string) (*Store, error) {
	if !identifier.MatchString(id) || (writer != "" && !validWriter(writer)) {
		return nil, errors.New("invalid session")
	}
	root, err := checkRoot(root)
	if err != nil {
		return nil, err
	}
	workspace, err = workspaceKey(workspace)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(root, id)
	if err = privateDir(dir); err != nil {
		return nil, errors.New("session unavailable")
	}
	lock, err := acquire(dir, lockWait)
	if err != nil {
		return nil, err
	}
	s := &Store{dir: dir, lock: lock}
	fail := func(e error) (*Store, error) { lock.Close(); return nil, e }
	stored, err := loadStored(dir)
	if err != nil {
		return fail(errors.New("session unavailable"))
	}
	s.data = stored.data
	if s.data.Workspace != workspace || (writer != "" && s.data.Writer != writer) || !time.Now().Before(s.data.Expires) {
		return fail(errors.New("session unavailable or expired"))
	}
	if stored.legacy {
		if err = s.migrateLegacy(); err != nil {
			return fail(err)
		}
	}
	return s, nil
}
func (s *Store) save(d state) error {
	stampSeq(d.Decisions)
	b, err := json.Marshal(payload(d))
	if err != nil {
		return err
	}
	return s.saveFile("state.json", b)
}
func (s *Store) saveMetadata(d state) error {
	b, err := json.Marshal(metadata{Version: metadataVersion, Generation: d.Generation, Stats: d.Stats, Expires: d.Expires})
	if err != nil {
		return err
	}
	return s.saveFile("meta.json", b)
}
func (s *Store) migrateLegacy() error {
	d := s.data
	generation, err := randomID()
	if err != nil {
		return err
	}
	d.Generation = generation
	if err = s.saveMetadata(d); err != nil {
		return err
	}
	d.Version = stateVersion
	if err = s.save(d); err != nil {
		return err
	}
	s.data = d
	return nil
}
func (s *Store) saveFile(name string, b []byte) error {
	if len(b) > maxStore {
		return errQuota
	}
	f, err := os.CreateTemp(s.dir, ".session-")
	if err != nil {
		return err
	}
	tempName := f.Name()
	defer os.Remove(tempName)
	if err = f.Chmod(0600); err == nil {
		_, err = f.Write(b)
	}
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if err = replaceState(tempName, filepath.Join(s.dir, name)); err != nil {
		return err
	}
	return syncDir(s.dir)
}
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.readOnly {
		return nil
	}
	if s.lock == nil {
		return nil
	}
	d := s.data
	d.Expires = time.Now().Add(lifetime)
	err := s.saveMetadata(d)
	if err == nil {
		s.data = d
	}
	e := s.lock.Close()
	s.lock = nil
	cleanup(filepath.Dir(s.dir))
	if err != nil {
		return err
	}
	return e
}
func (s *Store) check() error {
	if s.readOnly {
		return nil
	}
	if s.lock == nil {
		return errors.New("session closed")
	}
	return nil
}
func (s *Store) checkWritable() error {
	if s.readOnly {
		return errors.New("session is read-only")
	}
	if s.lock == nil {
		return errors.New("session closed")
	}
	return nil
}
func (s *Store) recoverCmd() string {
	if s.data.RecoverCmd != "" {
		return s.data.RecoverCmd
	}
	return defaultRecoverCmd
}
func (s *Store) HasTransformed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.data.Decisions {
		if d.ID != "" {
			return true
		}
	}
	return false
}
func (s *Store) VerifyPersisted() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(); err != nil {
		return err
	}
	disk, err := loadStored(s.dir)
	if err != nil || disk.data.Generation != s.data.Generation || disk.data.Workspace != s.data.Workspace || disk.data.Writer != s.data.Writer || disk.data.Decisions == nil {
		return errors.New("corrupted session state on disk")
	}
	return domain.VerifyDecisions(s.data.Decisions, disk.data.Decisions, s.recoverCmd())
}

func (s *Store) HasDecision(id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(); err != nil {
		return false, err
	}
	_, ok := s.data.Decisions[id]
	return ok, nil
}
func (s *Store) KnownCalls() (map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(); err != nil {
		return nil, err
	}
	m := map[string]string{}
	for k, v := range s.data.Calls {
		m[k] = v
	}
	return m, nil
}
func (s *Store) RecordCalls(calls map[string]string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkWritable(); err != nil {
		return err
	}
	d := s.data
	d.Calls = map[string]string{}
	for k, v := range s.data.Calls {
		d.Calls[k] = v
	}
	for k, v := range calls {
		if len(k) == 0 || len(k) > 1024 || len(v) == 0 || len(v) > 1024 {
			return errors.New("invalid call")
		}
		if old, ok := d.Calls[k]; ok && old != v {
			return ErrDiverged
		}
		d.Calls[k] = v
	}
	if err := s.save(d); err != nil {
		return err
	}
	s.data = d
	return nil
}

// HasShell reports whether agent has run a shell command in this session.
func (s *Store) HasShell(agent string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Contains(s.data.Shells, agent)
}

// RecordShell remembers that agent has a shell; it writes only the first time.
func (s *Store) RecordShell(agent string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkWritable(); err != nil {
		return err
	}
	if len(agent) > maxAgentID || slices.Contains(s.data.Shells, agent) {
		return nil
	}
	d := s.data
	d.Shells = append(slices.Clone(d.Shells), agent)
	if len(d.Shells) > maxShells {
		d.Shells = d.Shells[len(d.Shells)-maxShells:]
	}
	if err := s.save(d); err != nil {
		return err
	}
	s.data = d
	return nil
}

func (s *Store) Project(id, original string) (string, error) {
	out, err := s.ProjectBatch(map[string]string{id: original})
	return out[id], err
}

// ProjectAuto compacts any CLI tool output using structured, search, build/test, or generic folding.
func (s *Store) ProjectAuto(id, original string) (string, error) {
	return s.ProjectKind(id, "auto", original)
}

// ProjectStructured compacts structured JSON/MCP tool output reversibly.
func (s *Store) ProjectStructured(id, original string) (string, error) {
	return s.ProjectKind(id, "structured", original)
}

// ProjectSearch compacts Grep/Glob search output reversibly.
func (s *Store) ProjectSearch(id, original string) (string, error) {
	return s.ProjectKind(id, "search", original)
}

// ProjectKind compacts one tool output using the specified compactor family.
func (s *Store) ProjectKind(id, kind, original string) (string, error) {
	policy := compact.DefaultCostPolicy()
	out, err := s.projectBatchWithKind(map[string]string{id: original}, kind, nil, &policy)
	return out[id], err
}

// ProjectRouted opts into token-aware projection for pinned experimental codecs.
func (s *Store) ProjectRouted(id, kind, original string, minimumSavings float64, cost func(compact.Candidate) (compact.Costs, bool)) (string, error) {
	out, err := s.projectBatchWithKind(map[string]string{id: original}, kind, func(original, ref string) (string, string) {
		return compact.SelectReplay(kind, original, ref, s.recoverCmd(), minimumSavings, cost)
	}, nil)
	return out[id], err
}

// ProjectRoutedWithPolicy opts into cost-policy-driven projection across approved codec/v1/* codecs.
func (s *Store) ProjectRoutedWithPolicy(id, kind, original string, policy compact.CostPolicy) (string, error) {
	out, err := s.ProjectBatchRoutedWithPolicy(map[string]string{id: original}, kind, policy)
	return out[id], err
}

// ProjectBatchRoutedWithPolicy projects a batch of tool outputs using compact.CostPolicy.
func (s *Store) ProjectBatchRoutedWithPolicy(inputs map[string]string, kind string, policy compact.CostPolicy) (map[string]string, error) {
	return s.projectBatchWithKind(inputs, kind, s.policyRoute(kind, policy), &policy)
}

func (s *Store) policyRoute(kind string, policy compact.CostPolicy) func(string, string) (string, string) {
	approved := policy.Approved
	if len(approved) == 0 {
		approved = compact.AllCodecKindsV1()
	}
	return func(original, ref string) (string, string) {
		allowed := approved
		if s.data.Writer == "agy|compact" {
			allowed = maps.Clone(approved)
			delete(allowed, compact.PassingGroupsV1)
			delete(allowed, compact.JSONColumnsV1)
		}
		return compact.SelectReplayWithApproved(kind, original, ref, s.recoverCmd(), policy.MinimumSavings, allowed, policy.Evaluate)
	}
}

// ProjectSemantic opens a writer for inspection and again for commit. The
// summarizer runs between those lifetimes, with no session writer lock held.
func ProjectSemantic(ctx context.Context, open func() (*Store, error), id, kind, original string, policy compact.CostPolicy, summarizer compact.SemanticSummarizer) (string, error) {
	s, err := open()
	if err != nil {
		return original, err
	}
	if summarizer == nil || len(original) < 6144 || len(original) > 80000 || !utf8.ValidString(original) {
		defer s.Close()
		return s.ProjectRoutedWithPolicy(id, kind, original, policy)
	}

	s.mu.Lock()
	if err := s.checkWritable(); err != nil {
		s.mu.Unlock()
		_ = s.Close()
		return original, err
	}
	before := s.data
	draft := before
	out, fresh, err := s.projectSemanticBase(&draft, id, kind, original, policy)
	s.mu.Unlock()
	if err != nil {
		_ = s.Close()
		return original, err
	}
	if !fresh || out != original {
		defer s.Close()
		return s.ProjectRoutedWithPolicy(id, kind, original, policy)
	}
	if s.Close() != nil {
		return original, nil
	}

	deadline, cancel := context.WithTimeout(ctx, 3*time.Second)
	summary, summaryErr := summarizer.Summarize(deadline, original, 600)
	expired := deadline.Err() != nil
	cancel()
	outcome := func(stats *Stats) { stats.AIFailedOrTimeout++ }
	switch {
	case summaryErr != nil || expired || strings.TrimSpace(summary) == "" || !utf8.ValidString(summary):
		summary = ""
	case strings.Contains(summary, "[recover:") || !compact.VerifyLiteralInvariants(original, summary).Passed:
		summary = ""
		outcome = func(stats *Stats) { stats.AIRejectedInvariants++ }
	}

	s, err = open()
	if err != nil {
		return original, nil
	}
	defer s.Close()
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.checkWritable(); err != nil {
		return original, nil
	}
	if before.Generation != s.data.Generation || before.Workspace != s.data.Workspace ||
		before.Writer != s.data.Writer || before.RecoverCmd != s.data.RecoverCmd {
		return original, nil
	}
	draft = s.data
	out, fresh, err = s.projectSemanticBase(&draft, id, kind, original, policy)
	if err != nil {
		s.recordSemanticOutcome(func(stats *Stats) { stats.AIFailedOrTimeout++ })
		return original, err
	}
	if fresh {
		if summary != "" && out == original && before.Calls[id] == s.data.Calls[id] &&
			reflect.DeepEqual(before.History, s.data.History) {
			ref, err := domain.NewProjectionRef(draft.Decisions, s.newProjectionID)
			if err == nil {
				rec, saves := domain.SemanticDecision(original, summary, ref, s.recoverCmd())
				if saves {
					fallback := draft.Decisions[id]
					draft.Decisions[id] = rec
					if s.save(draft) == nil {
						s.data = draft
						s.recordSemanticOutcome(func(stats *Stats) { stats.AIAccepted++ })
						return rec.View, nil
					}
					draft.Decisions[id] = fallback
				} else {
					outcome = func(stats *Stats) { stats.AIRejectedSavings++ }
				}
			}
		}
		if err := s.save(draft); err == nil {
			s.data = draft
		} else {
			out = original
		}
	}
	s.recordSemanticOutcome(outcome)
	return out, nil
}

func (s *Store) recordSemanticOutcome(outcome func(*Stats)) {
	s.data.Stats.AIAttempted++
	outcome(&s.data.Stats)
	_ = s.saveMetadata(s.data)
}

func (s *Store) newProjectionID() (string, error) {
	if s.shortRefs {
		return shortID()
	}
	return randomID()
}

func (s *Store) projectSemanticBase(d *state, id, kind, original string, policy compact.CostPolicy) (string, bool, error) {
	out, fresh, err := domain.Project(d, map[string]string{id: original}, kind, s.recoverCmd(), s.newProjectionID, s.policyRoute(kind, policy), s.repeatPolicy(&policy))
	return out[id], fresh, err
}

func (s *Store) ProjectBatch(inputs map[string]string) (map[string]string, error) {
	return s.projectBatchWithKind(inputs, "", nil, nil)
}

func (s *Store) repeatPolicy(policy *compact.CostPolicy) *compact.CostPolicy {
	switch s.data.Writer {
	case "claude|compact", "codex|compact":
		return policy
	default:
		return nil
	}
}

func (s *Store) projectBatchWithKind(inputs map[string]string, kind string, route func(string, string) (string, string), costPolicy *compact.CostPolicy) (map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkWritable(); err != nil {
		return nil, err
	}
	d := s.data
	recoverCmd := s.recoverCmd()
	repeatPolicy := s.repeatPolicy(costPolicy)
	if route == nil && repeatPolicy != nil && (kind == "auto" || kind == "structured" || kind == "mcp") {
		route = func(original, ref string) (string, string) {
			return compact.SelectStructuralReplay(kind, original, ref, recoverCmd)
		}
	}
	out, changed, err := domain.Project(&d, inputs, kind, recoverCmd, s.newProjectionID, route, repeatPolicy)
	if err != nil {
		return nil, err
	}
	if changed {
		err := s.save(d)
		if errors.Is(err, errQuota) {
			// Pin new results as literal when storing their originals would evict evidence.
			for id, input := range inputs {
				if _, exists := s.data.Decisions[id]; !exists {
					d.Decisions[id] = decision{Hash: domain.Hash(input), Kind: kind}
					out[id] = input
				}
			}
			err = s.save(d)
		}
		if err != nil {
			return nil, err
		}
		s.data = d
	}
	return out, nil
}
func (s *Store) Show(id string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(); err != nil {
		return "", err
	}
	if !refPattern.MatchString(id) {
		return "", errors.New("invalid reference")
	}
	recCmd := s.recoverCmd()
	s.data.Stats.LocalStoreReads++
	defer func() {
		if !s.readOnly && s.data.Version == stateVersion {
			_ = s.saveMetadata(s.data)
		}
	}()
	// An exact ID wins; otherwise the prefix must name exactly one decision.
	var match *decision
	var matches int
	var scanned int64
	for _, v := range s.data.Decisions {
		scanned += int64(len(v.Original))
		if v.ID == "" || len(v.ID) < len(id) || v.ID[:len(id)] != id {
			continue
		}
		matches++
		if match == nil || v.ID == id {
			match = &v
		}
		if v.ID == id {
			matches = 1
			break
		}
	}
	s.data.Stats.LocalStoreBytesScanned += scanned
	if match == nil {
		return "", errors.New("reference unavailable")
	}
	if matches > 1 {
		return "", domain.ErrAmbiguousRef
	}
	if !domain.VerifyDecision(*match, recCmd) && !domain.FutureKind(*match, recCmd) {
		return "", errors.New("session integrity failure")
	}
	s.data.Stats.LocalStoreHits++
	return match.Original, nil
}

// RecordFailure keeps the latest maxFailures non-zero shell exits for PostCompact.
func (s *Store) RecordFailure(command string, exit int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkWritable(); err != nil {
		return err
	}
	if r := []rune(command); len(r) > maxFailureCommand {
		command = string(r[:maxFailureCommand-1]) + "…"
	}
	d := s.data
	d.Failures = append(append([]domain.Failure{}, s.data.Failures...), domain.Failure{Command: command, Exit: exit})
	if len(d.Failures) > maxFailures {
		d.Failures = d.Failures[len(d.Failures)-maxFailures:]
	}
	if err := s.save(d); err != nil {
		return err
	}
	s.data = d
	return nil
}

// Failures returns the recorded non-zero shell exits, oldest first.
func (s *Store) Failures() ([]domain.Failure, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(); err != nil {
		return nil, err
	}
	return append([]domain.Failure{}, s.data.Failures...), nil
}

// stampSeq numbers newly recorded transformed decisions after the highest existing number.
func stampSeq(decisions map[string]decision) {
	var next uint64
	var fresh []string
	for k, d := range decisions {
		if d.Seq > next {
			next = d.Seq
		}
		if d.ID != "" && d.Seq == 0 {
			fresh = append(fresh, k)
		}
	}
	sort.Strings(fresh) // ponytail: order within one batch is unknowable (map input); ID order is deterministic
	for _, k := range fresh {
		next++
		d := decisions[k]
		d.Seq = next
		decisions[k] = d
	}
}

// RecentRefs returns up to limit recovery reference IDs in recording order, newest last.
// A repeated ID keeps its latest position. Decisions from state without Seq are numbered on load, in call ID order.
func (s *Store) RecentRefs(limit int) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(); err != nil {
		return nil, err
	}
	var ds []decision
	for _, d := range s.data.Decisions {
		if d.ID != "" {
			ds = append(ds, d)
		}
	}
	sort.Slice(ds, func(i, j int) bool {
		if ds[i].Seq != ds[j].Seq {
			return ds[i].Seq < ds[j].Seq
		}
		return ds[i].ID < ds[j].ID
	})
	seen := map[string]bool{}
	var refs []string
	for i := len(ds) - 1; i >= 0 && (limit <= 0 || len(refs) < limit); i-- {
		if !seen[ds[i].ID] {
			seen[ds[i].ID] = true
			refs = append(refs, ds[i].ID)
		}
	}
	for i, j := 0, len(refs)-1; i < j; i, j = i+1, j-1 {
		refs[i], refs[j] = refs[j], refs[i]
	}
	return refs, nil
}

// Writer returns the session policy fixed at creation.
func (s *Store) Writer() string { s.mu.Lock(); defer s.mu.Unlock(); return s.data.Writer }

// Views returns transformed decisions so callers can detect replay in opaque inputs.
func (s *Store) Views() (map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(); err != nil {
		return nil, err
	}
	recCmd := s.recoverCmd()
	views := make(map[string]string)
	for id, d := range s.data.Decisions {
		if d.ID != "" {
			if domain.FutureKind(d, recCmd) {
				continue // unverifiable view from a newer build; never echo it
			}
			if !domain.VerifyDecision(d, recCmd) {
				return nil, errors.New("session integrity failure")
			}
			views[id] = d.View
		}
	}
	return views, nil
}

// cleanup skips locked or malformed sessions and removes only expired state.
func cleanup(root string) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, entry := range entries {
		dir := filepath.Join(root, entry.Name())
		if retired, ok := strings.CutPrefix(entry.Name(), ".expired-"); ok && identifier.MatchString(retired) {
			_ = os.RemoveAll(dir)
			continue
		}
		if !identifier.MatchString(entry.Name()) || privateDir(dir) != nil {
			continue
		}
		if _, err := os.Lstat(filepath.Join(dir, ".retired")); err == nil {
			_ = os.RemoveAll(dir)
			continue
		}
		lock, err := acquire(dir, 0)
		if err != nil {
			continue
		}
		if expired(dir) {
			removeExpiredSession(dir, lock)
			continue
		}
		removeStaleTemps(dir)
		lock.Close()
	}
}

// expired decides from meta.json alone (no state.json decode). A corrupt or
// orphaned meta.json ages out by file mtime; legacy v1 sessions have no
// meta.json and fall back to their state.json expiry.
func expired(dir string) bool {
	m, err := readMetadata(dir)
	if err == nil {
		return !time.Now().Before(m.Expires)
	}
	if errors.Is(err, os.ErrNotExist) {
		if stored, err := loadStored(dir); err == nil {
			return !time.Now().Before(stored.data.Expires)
		}
	}
	for _, name := range []string{"meta.json", "state.json"} {
		if fi, err := os.Lstat(filepath.Join(dir, name)); err == nil {
			return time.Since(fi.ModTime()) > lifetime
		}
	}
	return false
}

// staleTemp is how old an orphaned .session-* temp file must be to be removed.
const staleTemp = time.Hour

// removeStaleTemps deletes temp files left by a crashed writer. Callers hold
// the session lock, and every writer holds it while writing, so no live
// writer's file is touched; the age check is an extra margin.
func removeStaleTemps(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), ".session-") {
			continue
		}
		if fi, err := e.Info(); err == nil && fi.Mode().IsRegular() && time.Since(fi.ModTime()) > staleTemp {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

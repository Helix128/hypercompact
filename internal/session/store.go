// Package session persists private, replay-stable projections of tool output.
package session

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

const maxStore = 64 << 20
const maxText = 1 << 20
const lifetime = 24 * time.Hour
const defaultRecoverCmd = "hc-hooks show"

var identifier = regexp.MustCompile(`^[0-9a-f]{32}$`)
var recoverPattern = regexp.MustCompile(`^[a-z0-9._-]+ [a-z0-9._-]+$`)
var errQuota = errors.New("session quota exceeded")
var ErrDiverged = errors.New("session replay differs; start a new session")

type decision struct {
	Hash     string `json:"hash"`
	Kind     string `json:"kind,omitempty"`
	View     string `json:"view,omitempty"`
	Original string `json:"original,omitempty"`
	ID       string `json:"id,omitempty"`
}
type state struct {
	Stats      Stats               `json:"stats"`
	History    history             `json:"history,omitempty"`
	Version    int                 `json:"version"`
	Workspace  string              `json:"workspace"`
	Writer     string              `json:"writer"`
	RecoverCmd string              `json:"recover_cmd,omitempty"`
	Expires    time.Time           `json:"expires"`
	Calls      map[string]string   `json:"calls"`
	Decisions  map[string]decision `json:"decisions"`
}
type Store struct {
	mu       sync.Mutex
	dir      string
	lock     *os.File
	readOnly bool
	data     state
}

func randomID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// SessionIDForKey derives a deterministic 32-hex session ID from arbitrary key parts.
func SessionIDForKey(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:16])
}
func canonical(path string) (string, error) {
	p, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(p)
}
func privateDir(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 || fi.Mode().Perm()&0077 != 0 {
		return errors.New("session directory is not private")
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) != os.Geteuid() {
		return errors.New("session directory has wrong owner")
	}
	return nil
}
func checkRoot(root string) (string, error) {
	p, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	if err = os.MkdirAll(p, 0700); err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", err
	}
	if resolved != p {
		return "", errors.New("symlink in session root")
	}
	if err = privateDir(p); err != nil {
		return "", err
	}
	return p, nil
}
func acquire(dir string) (*os.File, error) {
	fd, err := syscall.Open(filepath.Join(dir, "lock"), syscall.O_CREAT|syscall.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), "lock")
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0077 != 0 {
		f.Close()
		return nil, errors.New("invalid session lock")
	}
	if err = syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, errors.New("session already in use")
	}
	return f, nil
}
func validWriter(w string) bool { return len(w) > 0 && len(w) <= 128 }
func validRecoverCmd(cmd string) bool {
	return cmd == "" || (len(cmd) <= 64 && recoverPattern.MatchString(cmd))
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
	workspace, err = canonical(workspace)
	if err != nil {
		return nil, "", err
	}
	cleanup(root)
	id, err := randomID()
	if err != nil {
		return nil, "", err
	}
	dir := filepath.Join(root, id)
	if err = os.Mkdir(dir, 0700); err != nil {
		return nil, "", err
	}
	lock, err := acquire(dir)
	if err != nil {
		os.RemoveAll(dir)
		return nil, "", err
	}
	s := &Store{dir: dir, lock: lock, data: state{Version: 1, Workspace: workspace, Writer: writer, RecoverCmd: recoverCmd, Expires: time.Now().Add(lifetime), Calls: map[string]string{}, Decisions: map[string]decision{}}}
	if err = s.save(s.data); err != nil {
		s.lock.Close()
		os.RemoveAll(dir)
		return nil, "", err
	}
	return s, id, nil
}
func OpenReadOnly(root, workspace, id string) (*Store, error) {
	if !identifier.MatchString(id) {
		return nil, errors.New("invalid session")
	}
	p, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil || resolved != p {
		return nil, errors.New("session unavailable")
	}
	if err = privateDir(p); err != nil {
		return nil, errors.New("session unavailable")
	}
	workspace, err = canonical(workspace)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(p, id)
	if err = privateDir(dir); err != nil {
		return nil, errors.New("session unavailable")
	}
	fd, err := syscall.Open(filepath.Join(dir, "state.json"), syscall.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, errors.New("session unavailable")
	}
	f := os.NewFile(uintptr(fd), "state")
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0077 != 0 || fi.Size() > maxStore {
		f.Close()
		return nil, errors.New("invalid session state")
	}
	var data state
	dec := json.NewDecoder(f)
	err = dec.Decode(&data)
	f.Close()
	if err != nil || data.Version != 1 || data.Calls == nil || data.Decisions == nil {
		return nil, errors.New("invalid session state")
	}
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
	workspace, err = canonical(workspace)
	if err != nil {
		return nil, err
	}
	cleanup(root)
	dir := filepath.Join(root, id)
	if err = os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return nil, err
	}
	if err = privateDir(dir); err != nil {
		return nil, errors.New("session directory is not private")
	}
	lock, err := acquire(dir)
	if err != nil {
		return nil, err
	}
	s := &Store{dir: dir, lock: lock}
	fail := func(e error) (*Store, error) { lock.Close(); return nil, e }
	statePath := filepath.Join(dir, "state.json")
	fd, err := syscall.Open(statePath, syscall.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err == nil {
		f := os.NewFile(uintptr(fd), "state")
		fi, statErr := f.Stat()
		if statErr != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0077 != 0 || fi.Size() > maxStore {
			f.Close()
			return fail(errors.New("invalid session state"))
		}
		var d state
		decErr := json.NewDecoder(f).Decode(&d)
		f.Close()
		if decErr != nil || d.Version != 1 || d.Calls == nil || d.Decisions == nil {
			return fail(errors.New("invalid session state"))
		}
		if time.Now().Before(d.Expires) {
			if d.Workspace != workspace || d.Writer != writer {
				return fail(errors.New("session workspace or writer mismatch"))
			}
			s.data = d
			return s, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fail(err)
	}
	s.data = state{
		Version:    1,
		Workspace:  workspace,
		Writer:     writer,
		RecoverCmd: recoverCmd,
		Expires:    time.Now().Add(lifetime),
		Calls:      map[string]string{},
		Decisions:  map[string]decision{},
	}
	if err = s.save(s.data); err != nil {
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

// ListSessions returns non-expired sessions in root (filtered by workspace if non-empty).
func ListSessions(root, workspace string) ([]SessionSummary, error) {
	p, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	if resolved != p || privateDir(p) != nil {
		return nil, errors.New("session root unavailable")
	}
	if workspace != "" {
		workspace, err = canonical(workspace)
		if err != nil {
			return nil, err
		}
	}
	entries, err := os.ReadDir(p)
	if err != nil {
		return nil, err
	}
	var out []SessionSummary
	for _, entry := range entries {
		if !entry.IsDir() || !identifier.MatchString(entry.Name()) {
			continue
		}
		if workspace != "" {
			s, err := OpenReadOnly(p, workspace, entry.Name())
			if err != nil {
				continue
			}
			out = append(out, SessionSummary{
				ID:        entry.Name(),
				Workspace: s.data.Workspace,
				Writer:    s.data.Writer,
				Expires:   s.data.Expires,
				Stats:     s.data.Stats,
			})
			_ = s.Close()
		}
	}
	return out, nil
}

// FindByRef searches workspace-scoped sessions under root for a stored original reference ID.
func FindByRef(root, workspace, refID string) (string, string, error) {
	if !identifier.MatchString(refID) {
		return "", "", errors.New("invalid reference")
	}
	sessions, err := ListSessions(root, workspace)
	if err != nil {
		return "", "", err
	}
	for _, info := range sessions {
		s, err := OpenReadOnly(root, workspace, info.ID)
		if err != nil {
			continue
		}
		orig, err := s.Show(refID)
		_ = s.Close()
		if err == nil {
			return orig, info.ID, nil
		}
	}
	return "", "", errors.New("reference unavailable")
}
func Open(root, workspace, id, writer string) (*Store, error) {
	if !identifier.MatchString(id) || (writer != "" && !validWriter(writer)) {
		return nil, errors.New("invalid session")
	}
	root, err := checkRoot(root)
	if err != nil {
		return nil, err
	}
	workspace, err = canonical(workspace)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(root, id)
	if err = privateDir(dir); err != nil {
		return nil, errors.New("session unavailable")
	}
	lock, err := acquire(dir)
	if err != nil {
		return nil, err
	}
	s := &Store{dir: dir, lock: lock}
	fail := func(e error) (*Store, error) { lock.Close(); return nil, e }
	fd, err := syscall.Open(filepath.Join(dir, "state.json"), syscall.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return fail(errors.New("session unavailable"))
	}
	f := os.NewFile(uintptr(fd), "state")
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0077 != 0 || fi.Size() > maxStore {
		f.Close()
		return fail(errors.New("invalid session state"))
	}
	dec := json.NewDecoder(f)
	err = dec.Decode(&s.data)
	f.Close()
	if err != nil || s.data.Version != 1 || s.data.Calls == nil || s.data.Decisions == nil {
		return fail(errors.New("invalid session state"))
	}
	if s.data.Workspace != workspace || (writer != "" && s.data.Writer != writer) || !time.Now().Before(s.data.Expires) {
		return fail(errors.New("session unavailable or expired"))
	}
	return s, nil
}
func (s *Store) save(d state) error {
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	if len(b) > maxStore {
		return errQuota
	}
	f, err := os.CreateTemp(s.dir, ".state-")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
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
	if err = os.Rename(name, filepath.Join(s.dir, "state.json")); err != nil {
		return err
	}
	dir, err := os.Open(s.dir)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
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
	err := s.save(d)
	syscall.Flock(int(s.lock.Fd()), syscall.LOCK_UN)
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
	fd, err := syscall.Open(filepath.Join(s.dir, "state.json"), syscall.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return errors.New("session state unavailable on disk")
	}
	f := os.NewFile(uintptr(fd), "state")
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0077 != 0 || fi.Size() > maxStore {
		f.Close()
		return errors.New("invalid session state on disk")
	}
	var disk state
	err = json.NewDecoder(f).Decode(&disk)
	f.Close()
	if err != nil || disk.Version != 1 || disk.Workspace != s.data.Workspace || disk.Writer != s.data.Writer || disk.Decisions == nil {
		return errors.New("corrupted session state on disk")
	}
	recCmd := s.recoverCmd()
	for id, mem := range s.data.Decisions {
		if mem.ID == "" {
			continue
		}
		onDisk, ok := disk.Decisions[id]
		if !ok || onDisk.ID != mem.ID || onDisk.Hash != mem.Hash || onDisk.Original != mem.Original || onDisk.View != mem.View {
			return errors.New("transformed session state missing on disk")
		}
		if hash(onDisk.Original) != onDisk.Hash || compactByKind(onDisk.Kind, onDisk.Original, onDisk.ID, recCmd) != onDisk.View {
			return errors.New("session integrity failure")
		}
	}
	return nil
}
func hash(text string) string { h := sha256.Sum256([]byte(text)); return hex.EncodeToString(h[:]) }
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

// ProjectWeb compacts WebFetch output reversibly.
func (s *Store) ProjectWeb(id, original string) (string, error) {
	return s.ProjectKind(id, "web", original)
}

// ProjectKind compacts one tool output using the specified compactor family.
func (s *Store) ProjectKind(id, kind, original string) (string, error) {
	out, err := s.projectBatchWithKind(map[string]string{id: original}, kind)
	return out[id], err
}

func (s *Store) ProjectBatch(inputs map[string]string) (map[string]string, error) {
	return s.projectBatchWithKind(inputs, "")
}

func (s *Store) projectBatchWithKind(inputs map[string]string, kind string) (map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkWritable(); err != nil {
		return nil, err
	}
	d := s.data
	d.Decisions = map[string]decision{}
	for k, v := range s.data.Decisions {
		d.Decisions[k] = v
	}
	recCmd := s.recoverCmd()
	out := map[string]string{}
	changed := false
	for id, original := range inputs {
		if len(id) == 0 || len(id) > 1024 {
			return nil, errors.New("invalid call id")
		}
		if old, ok := d.Decisions[id]; ok {
			if old.ID != "" {
				if hash(old.Original) != old.Hash || compactByKind(old.Kind, old.Original, old.ID, recCmd) != old.View {
					return nil, errors.New("session integrity failure")
				}
				if old.Hash != hash(original) && original != old.View {
					return nil, ErrDiverged
				}
				out[id] = old.View
			} else {
				if old.Hash != hash(original) {
					return nil, ErrDiverged
				}
				out[id] = original
			}
			continue
		}
		rec := decision{Hash: hash(original), Kind: kind}
		if len(original) >= 4096 && len(original) <= maxText && utf8.ValidString(original) {
			rid, err := randomID()
			if err != nil {
				return nil, err
			}
			view := compactByKind(kind, original, rid, recCmd)
			if len(view)+512 <= len(original) && len(view)*5 <= len(original)*4 {
				rec.ID = rid
				rec.View = view
				rec.Original = original
			}
		}
		d.Decisions[id] = rec
		if rec.ID != "" {
			out[id] = rec.View
		} else {
			out[id] = original
		}
		changed = true
	}
	if changed {
		err := s.save(d)
		if errors.Is(err, errQuota) {
			// Pin new results as literal when storing their originals would evict evidence.
			for id, input := range inputs {
				if _, exists := s.data.Decisions[id]; !exists {
					d.Decisions[id] = decision{Hash: hash(input), Kind: kind}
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
	if !identifier.MatchString(id) {
		return "", errors.New("invalid reference")
	}
	recCmd := s.recoverCmd()
	for _, v := range s.data.Decisions {
		if v.ID == id {
			if hash(v.Original) != v.Hash || compactByKind(v.Kind, v.Original, v.ID, recCmd) != v.View {
				return "", errors.New("session integrity failure")
			}
			return v.Original, nil
		}
	}
	return "", errors.New("reference unavailable")
}

// RecentRefs returns up to limit sorted recovery reference IDs stored in the session.
func (s *Store) RecentRefs(limit int) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(); err != nil {
		return nil, err
	}
	var refs []string
	for _, d := range s.data.Decisions {
		if d.ID != "" {
			refs = append(refs, d.ID)
		}
	}
	sort.Strings(refs)
	if limit > 0 && len(refs) > limit {
		refs = refs[len(refs)-limit:]
	}
	return refs, nil
}

// SliceLines returns 1-based inclusive FIRST:LAST lines from text.
func SliceLines(text, spec string) (string, error) {
	left, right, ok := strings.Cut(spec, ":")
	a, ea := strconv.Atoi(left)
	b, eb := strconv.Atoi(right)
	lines := strings.SplitAfter(text, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if !ok || ea != nil || eb != nil || a < 1 || b < a || b > len(lines) {
		return "", errors.New("invalid line range")
	}
	return strings.Join(lines[a-1:b], ""), nil
}

// Cargo emits this literal while waiting for another build's lock.
const cargoProgress = "    Blocking waiting for file lock on build directory\n"

func fold(original, id string) string {
	return foldWithRecover(original, id, defaultRecoverCmd)
}

func foldWithRecover(original, id, recoverCmd string) string {
	if recoverCmd == "" {
		recoverCmd = defaultRecoverCmd
	}
	lines := strings.SplitAfter(original, "\n")
	var b strings.Builder
	for i := 0; i < len(lines); {
		if end, names := passingSuite(lines, i); end > i {
			b.WriteString(lines[i])
			fmt.Fprintf(&b, "[hypercompact: all %d tests below passed, original lines %d-%d; recover: %s %s]\n", len(names), i+2, end, recoverCmd, id)
			for _, name := range names {
				b.WriteString(name)
				b.WriteByte('\n')
			}
			i = end
			continue
		}
		if end, names := passingGoTests(lines, i); end > i {
			fmt.Fprintf(&b, "[hypercompact: all %d Go tests below passed, original lines %d-%d; recover: %s %s]\n", len(names), i+1, end, recoverCmd, id)
			for _, name := range names {
				b.WriteString(name)
				b.WriteByte('\n')
			}
			i = end
			continue
		}
		if end, names := passingPytest(lines, i); end > i {
			fmt.Fprintf(&b, "[hypercompact: all %d pytest cases below passed, original lines %d-%d; recover: %s %s]\n", len(names), i+1, end, recoverCmd, id)
			for _, name := range names {
				b.WriteString(name)
				b.WriteByte('\n')
			}
			i = end
			continue
		}
		if end, names := passingJSTests(lines, i); end > i {
			fmt.Fprintf(&b, "[hypercompact: all %d JS/TS tests below passed, original lines %d-%d; recover: %s %s]\n", len(names), i+1, end, recoverCmd, id)
			for _, name := range names {
				b.WriteString(name)
				b.WriteByte('\n')
			}
			i = end
			continue
		}
		if end := benignBuildProgress(lines, i); end-i >= 8 {
			b.WriteString(lines[i])
			b.WriteString(lines[i+1])
			fmt.Fprintf(&b, "[hypercompact: omitted %d build/progress lines, original lines %d-%d; recover: %s %s]\n", end-i-4, i+3, end-2, recoverCmd, id)
			b.WriteString(lines[end-2])
			b.WriteString(lines[end-1])
			i = end
			continue
		}
		j := i + 1
		if lines[i] == cargoProgress {
			for j < len(lines) && lines[j] == cargoProgress {
				j++
			}
		}
		if j-i >= 4 {
			b.WriteString(lines[i])
			fmt.Fprintf(&b, "[hypercompact: omitted %d repeated progress lines, original lines %d-%d; recover: %s %s]\n", j-i-2, i+2, j-1, recoverCmd, id)
			b.WriteString(lines[j-1])
		} else {
			for k := i; k < j; k++ {
				b.WriteString(lines[k])
			}
		}
		i = j
	}
	return b.String()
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
			if hash(d.Original) != d.Hash || compactByKind(d.Kind, d.Original, d.ID, recCmd) != d.View {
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
		if !identifier.MatchString(entry.Name()) {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		if privateDir(dir) != nil {
			continue
		}
		lock, err := acquire(dir)
		if err != nil {
			continue
		}
		fd, err := syscall.Open(filepath.Join(dir, "state.json"), syscall.O_RDONLY|syscall.O_NOFOLLOW, 0)
		if err == nil {
			f := os.NewFile(uintptr(fd), "state")
			fi, e := f.Stat()
			var d state
			if e == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0077 == 0 && fi.Size() <= maxStore && json.NewDecoder(f).Decode(&d) == nil && d.Version == 1 && !d.Expires.IsZero() && !time.Now().Before(d.Expires) {
				os.RemoveAll(dir)
			}
			f.Close()
		}
		syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
		lock.Close()
	}
}

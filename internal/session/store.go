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
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

const maxStore = 64 << 20
const maxText = 1 << 20
const lifetime = 24 * time.Hour

var identifier = regexp.MustCompile(`^[0-9a-f]{32}$`)
var errQuota = errors.New("session quota exceeded")
var ErrDiverged = errors.New("session replay differs; start a new session")

type decision struct {
	Hash     string `json:"hash"`
	View     string `json:"view,omitempty"`
	Original string `json:"original,omitempty"`
	ID       string `json:"id,omitempty"`
}
type state struct {
	Stats     Stats               `json:"stats"`
	History   history             `json:"history,omitempty"`
	Version   int                 `json:"version"`
	Workspace string              `json:"workspace"`
	Writer    string              `json:"writer"`
	Expires   time.Time           `json:"expires"`
	Calls     map[string]string   `json:"calls"`
	Decisions map[string]decision `json:"decisions"`
}
type Store struct {
	mu   sync.Mutex
	dir  string
	lock *os.File
	data state
}

func randomID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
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
func Create(root, workspace, writer string) (*Store, string, error) {
	if !validWriter(writer) {
		return nil, "", errors.New("invalid writer")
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
	s := &Store{dir: dir, lock: lock, data: state{Version: 1, Workspace: workspace, Writer: writer, Expires: time.Now().Add(lifetime), Calls: map[string]string{}, Decisions: map[string]decision{}}}
	if err = s.save(s.data); err != nil {
		s.lock.Close()
		os.RemoveAll(dir)
		return nil, "", err
	}
	return s, id, nil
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
	if s.lock == nil {
		return errors.New("session closed")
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
	if err := s.check(); err != nil {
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
func (s *Store) ProjectBatch(inputs map[string]string) (map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(); err != nil {
		return nil, err
	}
	d := s.data
	d.Decisions = map[string]decision{}
	for k, v := range s.data.Decisions {
		d.Decisions[k] = v
	}
	out := map[string]string{}
	changed := false
	for id, original := range inputs {
		if len(id) == 0 || len(id) > 1024 {
			return nil, errors.New("invalid call id")
		}
		if old, ok := d.Decisions[id]; ok {
			if old.ID != "" {
				if hash(old.Original) != old.Hash || fold(old.Original, old.ID) != old.View {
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
		rec := decision{Hash: hash(original)}
		if len(original) >= 4096 && len(original) <= maxText && utf8.ValidString(original) {
			rid, err := randomID()
			if err != nil {
				return nil, err
			}
			view := fold(original, rid)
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
					d.Decisions[id] = decision{Hash: hash(input)}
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
	for _, v := range s.data.Decisions {
		if v.ID == id {
			if hash(v.Original) != v.Hash || fold(v.Original, v.ID) != v.View {
				return "", errors.New("session integrity failure")
			}
			return v.Original, nil
		}
	}
	return "", errors.New("reference unavailable")
}

// Cargo emits this literal while waiting for another build's lock.
const cargoProgress = "    Blocking waiting for file lock on build directory\n"

func fold(original, id string) string {
	lines := strings.SplitAfter(original, "\n")
	var b strings.Builder
	for i := 0; i < len(lines); {
		if end, names := passingSuite(lines, i); end > i {
			b.WriteString(lines[i])
			fmt.Fprintf(&b, "[hypercompact: all %d tests below passed, original lines %d-%d; recover: hc-claude show %s]\n", len(names), i+2, end, id)
			for _, name := range names {
				b.WriteString(name)
				b.WriteByte('\n')
			}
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
			fmt.Fprintf(&b, "[hypercompact: omitted %d repeated progress lines, original lines %d-%d; recover: hc-claude show %s]\n", j-i-2, i+2, j-1, id)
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
	views := make(map[string]string)
	for id, d := range s.data.Decisions {
		if d.ID != "" {
			if hash(d.Original) != d.Hash || fold(d.Original, d.ID) != d.View {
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

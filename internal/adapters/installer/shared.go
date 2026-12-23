package installer

// Every change to a file that belongs to the user or a client goes through
// editShared.

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"hypercompact/internal/adapters/hookenv"
)

// record notes what a shared file was before our first change: a private copy,
// or that there was no file. It tells which files and groups we created.
type record struct {
	path   string // of the copy
	text   []byte
	absent bool
	found  bool
}

const absentSuffix = ".absent"

func loadRecord(path string) (record, error) {
	dir, err := hookenv.BackupDir()
	if err != nil {
		return record{}, err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return record{}, err
	}
	sum := sha256.Sum256([]byte(abs))
	r := record{path: filepath.Join(dir, fmt.Sprintf("%x-%s", sum[:8], filepath.Base(path)))}
	if r.text, err = os.ReadFile(r.path); err == nil {
		r.found = true
		return r, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return record{}, err
	}
	if _, err = os.Stat(r.path + absentSuffix); err == nil {
		r.found, r.absent = true, true
		return r, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return record{}, err
	}
	return r, nil
}

func (r record) save(text []byte, existed bool) (record, error) {
	r.drop()
	name := r.path
	r.text, r.absent, r.found = text, !existed, true
	if !existed {
		name += absentSuffix
	}
	if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
		return r, err
	}
	return r, writeAtomicBytes(name, text)
}

func (r record) drop() {
	_ = removeFile(r.path)
	_ = removeFile(r.path + absentSuffix)
	_ = os.Remove(filepath.Dir(r.path)) // only when no other copy is left
}

// change describes one edit of a shared file.
type change struct {
	// edit returns the new text, or remove to delete the file.
	edit func(orig []byte, existed bool, r record) (out []byte, remove bool, err error)
	// check refuses a new text that differs in more than our own entries.
	check func(orig, out []byte) error
	// ours reports whether text already holds entries of ours.
	ours func(text []byte) bool
	// removing drops the private copy once the file is clean.
	removing bool
}

// editShared replaces a shared file. If the file changed between read and write
// (the client rewrote it) the edit is applied again.
// ponytail: a small window between the final compare and rename remains; flock
// would not help because the clients do not take it.
func editShared(path string, c change) (err error) {
	r, err := loadRecord(path)
	if err != nil {
		return fmt.Errorf("%s was left alone, no place for a copy of it: %w", path, err)
	}
	defer func() {
		if err != nil && r.found && !r.absent {
			err = fmt.Errorf("%w (a copy from before Hypercompact first changed it is at %s)", err, r.path)
		}
	}()
	for attempt := 0; ; attempt++ {
		target, err := resolveTarget(path)
		if err != nil {
			return err
		}
		orig, existed, err := readFile(target)
		if err != nil {
			return err
		}
		out, remove, err := c.edit(orig, existed, r)
		if err != nil {
			return fmt.Errorf("%s was left alone: %w", path, err)
		}
		if remove && !existed || !remove && bytes.Equal(out, orig) {
			if c.removing {
				r.drop()
			}
			return nil
		}
		if !remove {
			if err := c.check(orig, out); err != nil {
				return fmt.Errorf("%s was left alone: %w", path, err)
			}
		}
		if !r.found || !c.removing && !c.ours(orig) {
			if r, err = r.save(orig, existed); err != nil {
				return fmt.Errorf("%s was left alone, could not keep a copy of it: %w", path, err)
			}
		}
		now, stillThere, err := readFile(target)
		if err != nil {
			return err
		}
		if stillThere != existed || !bytes.Equal(now, orig) {
			if attempt >= 3 {
				return fmt.Errorf("%s keeps changing; giving up", path)
			}
			continue
		}
		if remove {
			err = removeFile(target)
		} else {
			err = writeAtomicBytes(target, out)
		}
		if err != nil {
			return err
		}
		if c.removing {
			r.drop()
		}
		return nil
	}
}

func readFile(path string) ([]byte, bool, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	return b, err == nil, err
}

// decodeJSON reads a settings object that may hold comments and trailing commas.
func decodeJSON(b []byte) (map[string]any, error) {
	b = bytes.TrimPrefix(b, []byte(bom))
	if len(bytes.TrimSpace(b)) == 0 {
		return map[string]any{}, nil
	}
	doc, err := parseDoc(b)
	if err != nil {
		return nil, err
	}
	b, err = blankComments(b)
	if err != nil {
		return nil, err
	}
	// parseDoc accepted it, so a comma after the last item is a trailing one.
	var strip func(*node)
	strip = func(n *node) {
		for i, it := range n.items {
			strip(it.val)
			if i == len(n.items)-1 && it.comma >= 0 {
				b[it.comma] = ' '
			}
		}
	}
	strip(doc)
	var v any
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	m, ok := v.(map[string]any)
	if !ok && v != nil {
		return nil, errors.New("it does not hold a JSON object")
	}
	if m == nil {
		m = map[string]any{}
	}
	return m, nil
}

func readJSONMap(path string) (map[string]any, error) {
	b, _, err := readFile(path)
	if err != nil {
		return nil, err
	}
	m, err := decodeJSON(b)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return m, nil
}

// withoutOurs drops our entries and the containers that are empty without them.
// It changes m.
func withoutOurs(m map[string]any, marker string) map[string]any {
	if hooks, ok := m["hooks"].(map[string]any); ok {
		for ev, v := range hooks {
			if groups, ok := v.([]any); ok {
				if kept := stripHookGroups(groups, marker); len(kept) == 0 {
					delete(hooks, ev)
				} else {
					hooks[ev] = kept
				}
			}
		}
		if len(hooks) == 0 {
			delete(m, "hooks")
		}
	}
	if servers, ok := m["mcpServers"].(map[string]any); ok {
		delete(servers, skillsMCPName)
		if len(servers) == 0 {
			delete(m, "mcpServers")
		}
	}
	return m
}

// checkJSON compares everything but our entries. added is the command being
// inserted, which the marker alone misses when the program was renamed.
func checkJSON(marker, added string) func([]byte, []byte) error {
	return func(orig, out []byte) error {
		var docs [2]map[string]any
		for i, b := range [][]byte{orig, out} {
			m, err := decodeJSON(b)
			if err != nil {
				return err
			}
			docs[i] = withoutOurs(without(m, added), marker)
		}
		if !reflect.DeepEqual(docs[0], docs[1]) {
			return errors.New("the change would have touched settings that are not Hypercompact's")
		}
		return nil
	}
}

// without drops the hooks that run exactly command. It changes m.
func without(m map[string]any, command string) map[string]any {
	hooks, _ := m["hooks"].(map[string]any)
	for ev, v := range hooks {
		groups, ok := v.([]any)
		if !ok || command == "" {
			continue
		}
		var kept []any
		for _, g := range groups {
			gm, _ := g.(map[string]any)
			list, _ := gm["hooks"].([]any)
			rest := slices.DeleteFunc(slices.Clone(list), func(h any) bool {
				hm, _ := h.(map[string]any)
				return hm["command"] == command
			})
			if len(rest) == len(list) {
				kept = append(kept, g)
			} else if len(rest) > 0 {
				gm["hooks"] = rest
				kept = append(kept, gm)
			}
		}
		if hooks[ev] = kept; len(kept) == 0 {
			delete(hooks, ev)
		}
	}
	if hooks != nil && len(hooks) == 0 {
		delete(m, "hooks")
	}
	return m
}

func hasOurJSON(marker string) func([]byte) bool {
	return func(b []byte) bool {
		m, err := decodeJSON(b)
		if err != nil {
			return false
		}
		n, _ := decodeJSON(b)
		return !reflect.DeepEqual(m, withoutOurs(n, marker))
	}
}

// ourHandler finds the next hook that a release wrote: its event, group and
// handler. whole is true when the group holds nothing else.
func ourHandler(b []byte, doc *node, marker string) (ev string, group, handler int, whole, found bool) {
	hooks := doc.lookup("hooks")
	if hooks == nil || hooks.open != '{' {
		return
	}
	for _, event := range hooks.items {
		if event.val.open != '[' {
			continue
		}
		for g, it := range event.val.items {
			gm, err := decodeJSON(b[it.val.start:it.val.end])
			if err != nil {
				continue
			}
			list, _ := gm["hooks"].([]any)
			var mine []int
			for h, v := range list {
				if releaseEntry(marker, event.key, gm, v) {
					mine = append(mine, h)
				}
			}
			if len(mine) > 0 {
				return event.key, g, mine[0], len(mine) == len(list), true
			}
		}
	}
	return
}

// removeHandlers takes our hooks out and returns the events that held them.
func removeHandlers(b []byte, marker string) ([]byte, []string, error) {
	var events []string
	for {
		doc, err := parseDoc(b)
		if err != nil {
			return nil, nil, err
		}
		ev, group, handler, whole, found := ourHandler(b, doc, marker)
		if !found {
			return b, events, nil
		}
		if !slices.Contains(events, ev) {
			events = append(events, ev)
		}
		if whole {
			b = removeItem(b, doc.lookup("hooks", ev), group)
		} else {
			b = removeItem(b, doc.lookup("hooks", ev, group, "hooks"), handler)
		}
	}
}

// matchers are the ones releases wrote, by event; "" means none.
var matchers = map[string][]string{
	"SessionStart":       {""},
	"SubagentStart":      {""},
	"PreToolUse":         {"Bash"},
	"PostToolUse":        {"Bash", "Bash|Grep|Glob|mcp__.*", "Bash|Grep|Glob|WebFetch|WebSearch|mcp__.*"},
	"PostToolUseFailure": {""},
	"PreCompact":         {""},
	"PostCompact":        {""},
}

// releaseEntry reports whether a hook in a group is exactly what a release
// wrote. One that the user edited is theirs to keep.
func releaseEntry(marker, event string, group map[string]any, handler any) bool {
	h, ok := handler.(map[string]any)
	if !ok {
		return false
	}
	matcher, hasMatcher := group["matcher"].(string)
	keys := 1 // "hooks"
	if hasMatcher {
		keys = 2
	}
	if len(group) != keys || !slices.Contains(matchers[event], matcher) {
		return false
	}
	for key, v := range h {
		if key != "command" && !(key == "type" && v == "command") && !(key == "shell" && v == "powershell") {
			return false
		}
	}
	cmd, _ := h["command"].(string)
	// The program alone, quoted or not, then the arguments. A quote in its path is
	// written as policy.ShellQuote does, or as PowerShell or another shell would.
	re := `^(& )?('([^']|'"'"'|'\\''|'')*'|"[^"]*"|[^ '"=;&|]+) ` + regexp.QuoteMeta(marker) + `( --mode (observe|compact))?$`
	return isHypercompactCmd(cmd, marker) && regexp.MustCompile(re).MatchString(cmd)
}

// editedEvents lists the events that hold a hook of ours that no release wrote.
func editedEvents(m map[string]any, marker string) []string {
	hooks, _ := m["hooks"].(map[string]any)
	var events []string
	for ev, v := range hooks {
		groups, _ := v.([]any)
		for _, g := range groups {
			gm, _ := g.(map[string]any)
			list, _ := gm["hooks"].([]any)
			for _, h := range list {
				hm, _ := h.(map[string]any)
				if cmd, _ := hm["command"].(string); isHypercompactCmdAnywhere(cmd, marker) && !releaseEntry(marker, ev, gm, h) && !slices.Contains(events, ev) {
					events = append(events, ev)
				}
			}
		}
	}
	slices.Sort(events)
	return events
}

// ourCommand finds our program and arguments inside a longer command.
var ourCommand = regexp.MustCompile(`(^|[\\/'" ])(hypercomp|hc-hooks)(?i:\.exe)?['"]? handle `)

func isHypercompactCmdAnywhere(cmd, marker string) bool {
	return ourCommand.MatchString(cmd) && strings.Contains(cmd, " "+marker)
}

// ourProgram reports whether an MCP server entry runs Hypercompact.
func ourProgram(v any) bool {
	m, _ := v.(map[string]any)
	command, _ := m["command"].(string)
	return programPath.MatchString(command)
}

// releaseServer reports whether an MCP server entry is one a release wrote.
func releaseServer(v any) bool {
	m, ok := v.(map[string]any)
	if !ok {
		return false
	}
	for key, v := range m {
		if key != "command" && key != "args" && !(key == "type" && v == "stdio") {
			return false
		}
	}
	return ourProgram(m) && reflect.DeepEqual(m["args"], []any{"skills", "mcp"})
}

// editedServer reports a server with our name that no release wrote.
func editedServer(m map[string]any) bool {
	servers, _ := m["mcpServers"].(map[string]any)
	v, ok := servers[skillsMCPName]
	return ok && !releaseServer(v)
}

func spaceless(b []byte) string { return string(bytes.Join(bytes.Fields(b), nil)) }

// prune removes a container that we emptied, unless the user had it empty before
// us, in which case its old inside comes back.
func prune(b []byte, r record, path ...any) []byte {
	doc, err := parseDoc(b)
	if err != nil {
		return b
	}
	n := doc.lookup(path...)
	if n == nil || n.open == 0 || len(n.items) > 0 {
		return b
	}
	inner := b[n.start+1 : n.end-1]
	if old, err := parseDoc(r.text); r.found && err == nil {
		if was := old.lookup(path...); was != nil && was.open == n.open && len(was.items) == 0 {
			if text := r.text[was.start+1 : was.end-1]; spaceless(text) == spaceless(inner) {
				return splice(b, n.start+1, n.end-1, string(text))
			}
		}
	}
	if len(bytes.TrimSpace(inner)) > 0 {
		return b
	}
	parent := doc.lookup(path[:len(path)-1]...)
	return removeItem(b, parent, parent.member(path[len(path)-1].(string)))
}

// removeOurs takes every entry that a release wrote out of the document.
func removeOurs(orig []byte, existed bool, r record, marker string) ([]byte, bool, error) {
	if len(bytes.TrimSpace(orig)) == 0 {
		return orig, existed && r.absent, nil
	}
	if _, err := decodeJSON(orig); err != nil {
		return nil, false, err
	}
	b, events, err := removeHandlers(orig, marker)
	if err != nil {
		return nil, false, err
	}
	for _, ev := range events {
		b = prune(b, r, "hooks", ev)
	}
	if len(events) > 0 {
		b = prune(b, r, "hooks")
	}
	doc, err := parseDoc(b)
	if err != nil {
		return nil, false, err
	}
	m, err := decodeJSON(b)
	if err != nil {
		return nil, false, err
	}
	if servers := doc.lookup("mcpServers"); servers.member(skillsMCPName) >= 0 && !editedServer(m) {
		b = prune(removeItem(b, servers, servers.member(skillsMCPName)), r, "mcpServers")
		if doc, err = parseDoc(b); err != nil {
			return nil, false, err
		}
	}
	if len(doc.items) > 0 {
		return b, false, nil
	}
	inner := b[doc.start+1 : doc.end-1]
	outside := bytes.TrimPrefix(slices.Concat(b[:doc.start], b[doc.end:]), []byte(bom))
	bare := len(bytes.TrimSpace(inner)) == 0 && len(bytes.TrimSpace(outside)) == 0
	switch {
	case r.absent && bare:
		return nil, true, nil
	case bytes.Equal(b, orig):
		return b, false, nil
	case r.found && !r.absent && len(bytes.TrimSpace(r.text)) == 0 && bare:
		return r.text, false, nil
	}
	if old, err := parseDoc(r.text); r.found && err == nil && len(old.items) == 0 {
		if text := r.text[old.start+1 : old.end-1]; spaceless(text) == spaceless(inner) {
			return splice(b, doc.start+1, doc.end-1, string(text)), false, nil
		}
	}
	if bare {
		b = splice(b, doc.start+1, doc.end-1, "")
	}
	return b, false, nil
}

func cleanJSON(path, marker string) error {
	return editShared(path, change{
		edit: func(orig []byte, existed bool, r record) ([]byte, bool, error) {
			if !existed {
				return nil, true, nil
			}
			return removeOurs(orig, existed, r, marker)
		},
		check:    checkJSON(marker, ""),
		ours:     hasOurJSON(marker),
		removing: true,
	})
}

var errNoObject = errors.New("it does not hold a JSON object")

// insertJSON adds entries of ours to a shared file.
func insertJSON(path, marker, added string, edit func(b []byte, doc *node, m map[string]any) ([]byte, error)) error {
	return editShared(path, change{
		edit: func(orig []byte, _ bool, _ record) ([]byte, bool, error) {
			m, err := decodeJSON(orig)
			if err != nil {
				return nil, false, err
			}
			b := orig
			if len(bytes.TrimSpace(bytes.TrimPrefix(b, []byte(bom)))) == 0 {
				b = []byte("{}\n")
			}
			doc, err := parseDoc(b)
			if err != nil {
				return nil, false, err
			}
			if doc.open != '{' {
				return nil, false, errNoObject
			}
			out, err := edit(b, doc, m)
			if err == nil && bytes.Equal(out, b) {
				out = orig
			}
			return out, false, err
		},
		check: checkJSON(marker, added),
		ours:  hasOurJSON(marker),
	})
}

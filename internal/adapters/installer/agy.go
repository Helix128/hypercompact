package installer

// Antigravity's plugin folder is Hypercompact's, but users add to its files. A
// file that holds only what a release wrote is written and removed whole; any
// other one is edited like a shared file.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"hypercompact/internal/domain/policy"
)

const agyMarker = "handle agy"

var agyEvents = []string{"SessionStart", "PreToolUse", "PostInvocation"}

// agyFile is one file of the plugin folder.
type agyFile struct {
	name string
	// theirs drops what a release wrote from the document, leaving the user's.
	theirs func(m map[string]any)
}

var agyFiles = []agyFile{
	// The manifest comes first: without it Antigravity loads nothing.
	{"plugin.json", func(m map[string]any) {
		maps.DeleteFunc(m, func(key string, v any) bool {
			want, ours := pluginManifest[key]
			return ours && reflect.DeepEqual(v, want)
		})
	}},
	{"hooks.json", theirAgyHooks},
	{"mcp_config.json", func(m map[string]any) {
		servers, ok := m["mcpServers"].(map[string]any)
		if !ok {
			return
		}
		if !editedServer(m) {
			delete(servers, skillsMCPName)
		}
		if len(servers) == 0 {
			delete(m, "mcpServers")
		}
	}},
}

// userText reports whether the text holds anything that is not a release's.
func (f agyFile) userText(b []byte) bool {
	if len(bytes.TrimSpace(b)) == 0 {
		return false
	}
	m, err := decodeJSON(b)
	if err != nil {
		return true
	}
	f.theirs(m)
	blank, err := blankComments(b)
	return len(m) > 0 || err != nil || !bytes.Equal(blank, b)
}

// whole reports whether the file may be written or removed without reading
// further: nothing of the user's is in it, not even a repeated key or a comment.
func (f agyFile) whole(b []byte) bool {
	if len(bytes.TrimSpace(b)) == 0 {
		return true
	}
	if f.userText(b) {
		return false
	}
	m, err := decodeJSON(b)
	if err != nil {
		return false
	}
	out, err := encodeJSON(m)
	var a, c bytes.Buffer
	return err == nil && json.Compact(&a, b) == nil && json.Compact(&c, out) == nil && a.Len() == c.Len()
}

func (f agyFile) check(orig, out []byte) error {
	var docs [2]map[string]any
	for i, b := range [][]byte{orig, out} {
		m, err := decodeJSON(b)
		if err != nil {
			return err
		}
		f.theirs(m)
		docs[i] = m
	}
	if !reflect.DeepEqual(docs[0], docs[1]) {
		return errors.New("the change would have touched settings that are not Hypercompact's")
	}
	return nil
}

func agyHooksDoc(mode, selfBin string) map[string]any {
	handler := map[string]any{
		"type":    "command",
		"command": fmt.Sprintf("%s %s --mode %s", policy.ShellQuote(selfBin), agyMarker, mode),
		"timeout": 10,
	}
	return map[string]any{
		"SessionStart": []any{handler},
		"PreToolUse": []any{
			map[string]any{"matcher": "run_command", "hooks": []any{handler}},
		},
		"PostInvocation": []any{handler},
	}
}

func installAgy(path, scope, projectDir, mode, selfBin string) error {
	for _, f := range agyFiles {
		file := filepath.Join(path, f.name)
		b, existed, err := readFile(file)
		if err != nil {
			return err
		}
		whole := !existed || f.whole(b)
		switch {
		case f.name == "mcp_config.json" && whole:
			err = writeAtomicJSON(file, map[string]any{"mcpServers": map[string]any{skillsMCPName: mcpServer(selfBin)}})
		case f.name == "mcp_config.json":
			err = upsertJSONMCP(file, selfBin)
		case f.name == "hooks.json" && whole:
			err = writeAtomicJSON(file, map[string]any{"hypercompact": agyHooksDoc(mode, selfBin)})
		case f.name == "hooks.json":
			err = mergeAgy(file, f, func(b []byte) ([]byte, error) { return insertAgyHooks(b, mode, selfBin) })
		case whole:
			err = writeAtomicJSON(file, pluginManifest)
		default:
			err = mergeAgy(file, f, addManifestKeys)
		}
		if err != nil {
			return err
		}
	}
	return installMCP("agy", scope, projectDir, selfBin)
}

// mergeAgy adds what a release writes to a file that holds the user's content.
func mergeAgy(path string, f agyFile, edit func(b []byte) ([]byte, error)) error {
	return editShared(path, change{
		edit: func(orig []byte, _ bool, _ record) ([]byte, bool, error) {
			if _, err := decodeJSON(orig); err != nil {
				return nil, false, err
			}
			out, err := edit(orig)
			return out, false, err
		},
		check: f.check,
		ours:  func([]byte) bool { return false },
	})
}

func addManifestKeys(b []byte) ([]byte, error) {
	for _, key := range []string{"name", "version", "description"} {
		doc, err := parseDoc(b)
		if err != nil {
			return nil, err
		}
		if doc.open != '{' {
			return nil, errNoObject
		}
		if doc.member(key) < 0 {
			b = appendItem(b, nil, doc, key, pluginManifest[key])
		}
	}
	return b, nil
}

// releaseAgyHandler reports whether a handler is exactly what a release wrote.
func releaseAgyHandler(v any) bool {
	h, ok := v.(map[string]any)
	return ok && len(h) == 3 && h["type"] == "command" && fmt.Sprint(h["timeout"]) == "10" &&
		releaseEntry(agyMarker, "SessionStart", map[string]any{"hooks": nil}, map[string]any{"command": h["command"]})
}

// agyHandlers lists the handlers of an item of an event: itself, or its hooks.
// ours is true for a group shaped as a release wrote it, or a handler.
func agyHandlers(event string, item any) (list []any, group, ours bool) {
	m, _ := item.(map[string]any)
	if list, group = m["hooks"].([]any); group {
		return list, true, event == "PreToolUse" && len(m) == 2 && m["matcher"] == "run_command"
	}
	return []any{item}, false, event != "PreToolUse"
}

// theirAgyHooks takes the release handlers, and what is empty without them, out
// of the document.
func theirAgyHooks(m map[string]any) {
	set, ok := m["hypercompact"].(map[string]any)
	if !ok {
		return
	}
	for _, ev := range agyEvents {
		items, ok := set[ev].([]any)
		if !ok {
			continue
		}
		var kept []any
		for _, item := range items {
			list, group, ours := agyHandlers(ev, item)
			rest := slices.DeleteFunc(slices.Clone(list), func(h any) bool { return ours && releaseAgyHandler(h) })
			switch {
			case len(rest) == len(list):
				kept = append(kept, item)
			case len(rest) > 0 && group:
				item.(map[string]any)["hooks"] = rest
				kept = append(kept, item)
			}
		}
		if set[ev] = kept; len(kept) == 0 {
			delete(set, ev)
		}
	}
	if len(set) == 0 {
		delete(m, "hypercompact")
	}
}

// agyHandler is where a handler sits in hooks.json.
type agyHandler struct {
	event   string
	path    []any // of the handler
	value   any
	release bool
}

// allAgyHandlers lists the handlers of the events releases wrote.
func allAgyHandlers(b []byte) ([]agyHandler, error) {
	m, err := decodeJSON(b)
	if err != nil {
		return nil, err
	}
	set, ok := m["hypercompact"].(map[string]any)
	if m["hypercompact"] != nil && !ok {
		return nil, errors.New(`"hypercompact" is not an object`)
	}
	var all []agyHandler
	for _, ev := range agyEvents {
		items, ok := set[ev].([]any)
		if set[ev] != nil && !ok {
			return nil, fmt.Errorf("hypercompact.%s is not a list", ev)
		}
		for i, item := range items {
			list, group, ours := agyHandlers(ev, item)
			for j, h := range list {
				path := []any{"hypercompact", ev, i}
				if group {
					path = append(path, "hooks", j)
				}
				all = append(all, agyHandler{ev, path, h, ours && releaseAgyHandler(h)})
			}
		}
	}
	return all, nil
}

// runsAgyHook reports a handler that runs our hook, whoever wrote it.
func runsAgyHook(v any) (string, bool) {
	h, _ := v.(map[string]any)
	cmd, _ := h["command"].(string)
	return cmd, isHypercompactCmdAnywhere(cmd, agyMarker)
}

// insertAgyHooks refreshes the release handlers in place and adds one to each
// event that runs none; an event where the user edited ours keeps theirs.
func insertAgyHooks(b []byte, mode, selfBin string) ([]byte, error) {
	if len(bytes.TrimSpace(b)) == 0 {
		b = []byte("{}\n")
	}
	want := agyHooksDoc(mode, selfBin)
	handler := want["SessionStart"].([]any)[0].(map[string]any)
	all, err := allAgyHandlers(b)
	if err != nil {
		return nil, err
	}
	has := map[string]bool{}
	for _, h := range all {
		cmd, runs := runsAgyHook(h.value)
		has[h.event] = has[h.event] || runs
		if h.release && cmd != handler["command"] {
			doc, err := parseDoc(b)
			if err != nil {
				return nil, err
			}
			b = replaceValue(b, doc.lookup(h.path...), handler)
		}
	}
	for _, ev := range agyEvents {
		if has[ev] {
			continue
		}
		doc, err := parseDoc(b)
		if err != nil {
			return nil, err
		}
		if doc.open != '{' {
			return nil, errNoObject
		}
		switch set := doc.lookup("hypercompact"); {
		case set == nil:
			b = appendItem(b, nil, doc, "hypercompact", map[string]any{ev: want[ev]})
		case set.open != '{':
			return nil, errors.New(`"hypercompact" is not a JSON object`)
		case set.member(ev) < 0:
			b = appendItem(b, doc, set, ev, want[ev])
		case set.lookup(ev).open != '[':
			return nil, fmt.Errorf("hypercompact.%s is not a JSON list", ev)
		default:
			b = appendItem(b, set, set.lookup(ev), "", want[ev].([]any)[0])
		}
	}
	return b, nil
}

// removeAgyHooks takes the release handlers out of the text.
func removeAgyHooks(b []byte) ([]byte, error) {
	var events []string
	for {
		all, err := allAgyHandlers(b)
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(all, func(h agyHandler) bool { return h.release })
		if i < 0 {
			break
		}
		doc, err := parseDoc(b)
		if err != nil {
			return nil, err
		}
		path := all[i].path
		// A group goes with its last handler.
		if len(path) == 5 && len(doc.lookup(path[:4]...).items) == 1 {
			path = path[:3]
		}
		last := len(path) - 1
		b = removeItem(b, doc.lookup(path[:last]...), path[last].(int))
		events = append(events, all[i].event)
	}
	for _, ev := range events {
		b = prune(b, record{}, "hypercompact", ev)
	}
	if len(events) > 0 {
		b = prune(b, record{}, "hypercompact")
	}
	return b, nil
}

// bareJSON reports an empty object with nothing around or in it.
func bareJSON(b []byte) bool {
	return string(bytes.Join(bytes.Fields(bytes.TrimPrefix(b, []byte(bom))), nil)) == "{}"
}

// uninstallAgy takes our part out of each plugin file, and the file with it when
// nothing else is left.
func uninstallAgy(path string) error {
	var errs []error
	for _, f := range agyFiles {
		file := filepath.Join(path, f.name)
		b, existed, err := readFile(file)
		switch {
		case err != nil || !existed:
		case f.whole(b):
			err = removeFile(file)
		case f.name == "mcp_config.json":
			if err = cleanJSON(file, noHooks); err == nil {
				if b, existed, err = readFile(file); err == nil && existed && bareJSON(b) {
					err = removeFile(file)
				}
			}
		case f.name == "hooks.json":
			err = editShared(file, change{
				edit: func(orig []byte, existed bool, _ record) ([]byte, bool, error) {
					if !existed {
						return nil, true, nil
					}
					out, err := removeAgyHooks(orig)
					return out, err == nil && bareJSON(out), err
				},
				check:    f.check,
				ours:     func([]byte) bool { return false },
				removing: true,
			})
		}
		// A plugin.json that the user added to stays as it is.
		errs = append(errs, err)
	}
	_ = os.Remove(path) // only when empty
	return errors.Join(errs...)
}

// userAgyFiles lists the plugin files that hold something of the user's.
func userAgyFiles(dir string) []string {
	var files []string
	for _, f := range agyFiles {
		path := filepath.Join(dir, f.name)
		if b, existed, err := readFile(path); err == nil && existed && f.userText(b) {
			files = append(files, path)
		}
	}
	return files
}

// editedAgyHooks lists the hooks of ours in the plugin that no release wrote.
func editedAgyHooks(dir string) []Entry {
	path := filepath.Join(dir, "hooks.json")
	b, _, err := readFile(path)
	if err != nil {
		return nil
	}
	all, err := allAgyHandlers(b)
	if err != nil {
		return nil
	}
	var entries []Entry
	for _, h := range all {
		if cmd, runs := runsAgyHook(h.value); runs && !h.release {
			entries = append(entries, Entry{fmt.Sprintf("the hook under hypercompact.%s in %s", h.event, path), []string{cmd}})
		}
	}
	return entries
}

// agyMode finds our hook in the plugin and the mode it runs in.
func agyMode(dir string) (bool, string) {
	b, _, err := readFile(filepath.Join(dir, "hooks.json"))
	if err != nil {
		return false, ""
	}
	all, err := allAgyHandlers(b)
	if err != nil {
		return false, ""
	}
	for _, h := range all {
		if cmd, runs := runsAgyHook(h.value); runs {
			if strings.Contains(cmd, "--mode observe") {
				return true, "observe"
			}
			return true, "compact"
		}
	}
	return false, ""
}

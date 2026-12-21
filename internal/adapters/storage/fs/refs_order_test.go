package fs

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Recent refs keep recording order even when lexical order differs.
func TestRecentRefsRecordingOrder(t *testing.T) {
	s, err := OpenOrCreate(filepath.Join(t.TempDir(), "store"), t.TempDir(), strings.Repeat("a", 32), "claude|compact", "hc-hooks show")
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{"zz01", "yy02", "xx03", "ww04", "vv05"} // descending lexical order
	for i, rid := range ids {
		project(t, s, map[string]string{string(rune('a' + i)): rid})
	}
	got, err := s.RecentRefs(3)
	if err != nil {
		t.Fatal(err)
	}
	if want := ids[2:]; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

// A legacy decision (no Seq) must sort before one recorded after the upgrade.
func TestRecentRefsLegacyBeforeNew(t *testing.T) {
	s, err := OpenOrCreate(filepath.Join(t.TempDir(), "store"), t.TempDir(), strings.Repeat("a", 32), "claude|compact", "hc-hooks show")
	if err != nil {
		t.Fatal(err)
	}
	project(t, s, map[string]string{"old": "zz01"})
	d := s.data
	for k, v := range d.Decisions {
		v.Seq = 0 // simulate pre-upgrade state
		d.Decisions[k] = v
	}
	s.data = d
	stampSeq(s.data.Decisions) // what loadStored now does
	project(t, s, map[string]string{"new": "aa02"})
	got, err := s.RecentRefs(8)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"zz01", "aa02"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

// Two decisions sharing one ID list it once, at its latest position.
func TestRecentRefsRepeatedID(t *testing.T) {
	s, err := OpenOrCreate(filepath.Join(t.TempDir(), "store"), t.TempDir(), strings.Repeat("a", 32), "claude|compact", "hc-hooks show")
	if err != nil {
		t.Fatal(err)
	}
	project(t, s, map[string]string{"a": "id01"})
	project(t, s, map[string]string{"b": "id02"})
	project(t, s, map[string]string{"c": "id03"})
	for k, d := range s.data.Decisions {
		if d.ID == "id03" {
			d.ID = "id01" // same ID as the oldest, newest position
			s.data.Decisions[k] = d
		}
	}
	got, err := s.RecentRefs(8)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"id02", "id01"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

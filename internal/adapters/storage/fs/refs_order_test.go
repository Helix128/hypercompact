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

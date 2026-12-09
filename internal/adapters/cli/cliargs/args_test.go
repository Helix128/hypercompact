package cliargs

import (
	"reflect"
	"testing"
)

func TestSplitPositionalAndFlags(t *testing.T) {
	vf := map[string]bool{"--session": true}
	tests := []struct {
		name      string
		args      []string
		pos, flgs []string
	}{
		{"empty", nil, nil, nil},
		{"pos before flag", []string{"a", "--x"}, []string{"a"}, []string{"--x"}},
		{"value flag consumes next", []string{"--session", "s", "a"}, []string{"a"}, []string{"--session", "s"}},
		{"equals form keeps next positional", []string{"--session=s", "a"}, []string{"a"}, []string{"--session=s"}},
		{"bool flag does not consume", []string{"--bool", "a"}, []string{"a"}, []string{"--bool"}},
		{"value flag missing value", []string{"a", "--session"}, []string{"a"}, []string{"--session"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			pos, flgs := SplitPositionalAndFlags(tc.args, vf)
			if !reflect.DeepEqual(pos, tc.pos) || !reflect.DeepEqual(flgs, tc.flgs) {
				t.Fatalf("got %v %v, want %v %v", pos, flgs, tc.pos, tc.flgs)
			}
		})
	}
}

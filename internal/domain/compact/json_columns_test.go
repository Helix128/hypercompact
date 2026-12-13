package compact

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestJSONColumnsMCPFixture(t *testing.T) {
	// Mirrors the mcp-json records in tests/hooks_bench.py.
	var rows []string
	for i := 0; i < 60; i++ {
		rows = append(rows, fmt.Sprintf(`{"id":%d,"state":"open","title":"Issue %03d: stabilize parser","user":{"login":"dev_%d","id":%d},"labels":[{"name":"bug"},{"name":"hooks"}]}`, 1000+i, i, i%5, i+10))
	}
	original := "[\n" + strings.Join(rows, ",\n") + "\n]"
	view, ok := JSONColumns(original, "abc", "recover")
	if !ok || !strings.Contains(view, "recover: recover abc") {
		t.Fatalf("expected recoverable view: %q", view)
	}
	var encoded struct {
		Keys    []string            `json:"keys"`
		Columns [][]json.RawMessage `json:"columns"`
	}
	if err := json.Unmarshal([]byte(strings.SplitN(view, "\n", 2)[1]), &encoded); err != nil {
		t.Fatal(err)
	}
	if strings.Join(encoded.Keys, ",") != "id,state,title,user,labels" || len(encoded.Columns[1]) != 1 || len(encoded.Columns[4]) != 1 {
		t.Fatalf("unexpected columns: %+v", encoded)
	}
	for i, row := range rows {
		var want map[string]json.RawMessage
		if err := json.Unmarshal([]byte(row), &want); err != nil {
			t.Fatal(err)
		}
		for j, key := range encoded.Keys {
			column := encoded.Columns[j]
			index := i
			if len(column) == 1 {
				index = 0
			}
			if string(column[index]) != string(want[key]) {
				t.Fatalf("row %d field %s: %s != %s", i, key, column[index], want[key])
			}
		}
	}
}

func TestJSONColumnsRejectsAmbiguousRecords(t *testing.T) {
	row := `{"a":"null","b":null,"c":1,"d":true}`
	cases := []string{
		"[" + strings.Repeat(row+",", 11) + `{"b":null,"a":"null","c":1,"d":true}]`,
		"[" + strings.Repeat(row+",", 11) + `{"a":1,"a":2}]`,
		"[" + strings.Repeat(row+",", 11) + `{"a":"\ud800","b":null,"c":1,"d":true}]`,
		"[" + strings.Repeat(row+",", 11) + "{\"a\":\"\xff\"}]",
		`[{"a":1}]`,
	}
	for _, input := range cases {
		if view, ok := JSONColumns(input, "id", "recover"); ok {
			t.Errorf("accepted ambiguous input: %s", view)
		}
	}
}

package compact

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"unicode/utf8"
)

var jsonSurrogateEscape = regexp.MustCompile(`(?i)\\u[d][89abcdef][0-9a-f]{2}`)

// JSONColumns presents homogeneous records as ordered JSON columns. A column
// with one value applies to every row; otherwise it has one value per row.
func JSONColumns(original, id, recoverCmd string) (string, bool) {
	if !utf8.ValidString(original) || jsonSurrogateEscape.MatchString(original) {
		return "", false
	}
	if _, err := strictJSONDecode([]byte(original)); err != nil {
		return "", false
	}
	var rows []json.RawMessage
	if json.Unmarshal([]byte(original), &rows) != nil || len(rows) < 12 {
		return "", false
	}
	var keys []string
	var columns [][]json.RawMessage
	for rowIndex, row := range rows {
		dec := json.NewDecoder(bytes.NewReader(row))
		tok, err := dec.Token()
		if err != nil || tok != json.Delim('{') {
			return "", false
		}
		index := 0
		for dec.More() {
			tok, err = dec.Token()
			key, ok := tok.(string)
			if err != nil || !ok {
				return "", false
			}
			if rowIndex == 0 {
				keys = append(keys, key)
				columns = append(columns, nil)
			} else if index >= len(keys) || key != keys[index] {
				return "", false
			}
			var value json.RawMessage
			if dec.Decode(&value) != nil {
				return "", false
			}
			var compact bytes.Buffer
			if json.Compact(&compact, value) != nil {
				return "", false
			}
			columns[index] = append(columns[index], compact.Bytes())
			index++
		}
		if index != len(keys) || index == 0 || index > 16 {
			return "", false
		}
	}
	for i, column := range columns {
		constant := true
		for _, value := range column[1:] {
			if !bytes.Equal(value, column[0]) {
				constant = false
				break
			}
		}
		if constant {
			columns[i] = column[:1]
		}
	}
	data, err := json.Marshal(struct {
		Keys    []string            `json:"keys"`
		Columns [][]json.RawMessage `json:"columns"`
	}{keys, columns})
	if err != nil {
		return "", false
	}
	if recoverCmd == "" {
		recoverCmd = defaultRecoverCmd
	}
	view := fmt.Sprintf("[hypercompact: %d JSON records; columns with one value repeat; recover: %s %s]\n%s\n", len(rows), recoverCmd, id, data)
	if !compactEnough(original, view) {
		return "", false
	}
	return view, true
}

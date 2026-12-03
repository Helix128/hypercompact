package evidence

import (
	"strings"
	"testing"
)

func TestNeedleAndNeighborhood(t *testing.T) {
	original := strings.Repeat("progress ok\n", 7819) +
		"src/main.go:17: func handler()\r\n" +
		"warning: protocol v2 must not exceed 17 ms\r\n" +
		strings.Repeat("progress ok\n", 2179)
	index := New(original)
	got, err := index.Search(Query{Text: `v[0-9] must not`, Regex: true, Kind: "diagnostics", Limit: 1, Context: 1})
	if err != nil || len(got.Matches) != 1 {
		t.Fatalf("matches = %+v, error = %v", got, err)
	}
	if m := got.Matches[0]; m.Line != 7821 || m.First != 7820 || m.Last != 7822 ||
		m.Text != "src/main.go:17: func handler()\r\nwarning: protocol v2 must not exceed 17 ms\r\nprogress ok\n" {
		t.Fatalf("incorrect neighborhood: %+v", m)
	}
	f := index.Facts()
	if f.Bytes != len(original) || f.Lines != 10000 || f.CandidateLines["paths"] != 1 ||
		f.CandidateLines["symbols"] != 1 || f.CandidateLines["diagnostics"] != 1 {
		t.Fatalf("incorrect facts: %+v", f)
	}
}

func TestLineOffsetsPreserveEmptyAndUnterminatedLines(t *testing.T) {
	for input, count := range map[string]int{"": 0, "\n": 1, "\n\n": 2, "\nlast": 2} {
		index := New(input)
		if got := index.Facts().Lines; got != count {
			t.Fatalf("lines in %q: got %d, want %d", input, got, count)
		}
		for n := range count {
			match, _ := index.rangeMatch(n, count)
			if match.Text != input || match.First != 1 || match.Last != count {
				t.Fatalf("unexpected match in %q: %+v", input, match)
			}
		}
	}
}

func TestSearchBoundsAndPagination(t *testing.T) {
	index := New(strings.Repeat("warning ", 1600) + "\nwarning A\nwarning B")
	q := Query{Text: "warning", Limit: 1}
	page, err := index.Search(q)
	if err != nil || len(page.Matches) != 1 || page.NextAfter != 1 ||
		page.Matches[0].OmittedBytes != 12801 || page.Matches[0].Text != "" {
		t.Fatalf("unexpected first page: %+v, %v", page, err)
	}
	q.After = page.NextAfter
	q.Limit = 2
	page, err = index.Search(q)
	if err != nil || len(page.Matches) != 2 || page.NextAfter != 0 ||
		page.Matches[1].Line != 3 || page.Matches[1].Text != "warning B" {
		t.Fatalf("unexpected last page: %+v, %v", page, err)
	}
}

func TestRelatedSearchRanksExactNeedleAboveDecoys(t *testing.T) {
	tail := "test auth::warm_cache_refresh_session_24ms ... ok\n" +
		"test auth::cold_cache_refresh_session_31ms_chk_b42 ... ok\n" +
		"test auth::cold_cache_init_session_17ms ... ok\n"
	original := strings.Repeat("test auth::case_0000 ... ok\n", 10000) + tail
	q := Query{Text: "Find the passing case for refreshing a session when the cache is cold", Related: true, Limit: 2, Context: 1}
	got, err := New(original).Search(q)
	if err != nil || len(got.Matches) != 2 || got.NextAfter != 0 {
		t.Fatalf("matches = %+v, err = %v", got, err)
	}
	first := got.Matches[0]
	if first.Line != 10002 || first.First != 10001 || first.Last != 10003 ||
		first.Text != tail {
		t.Fatalf("unexpected top match: %+v", first)
	}
	q.After = 1
	if _, err := New(original).Search(q); err == nil {
		t.Fatal("related ranking must reject line pagination")
	}
}

func TestRelatedSearchKeepsOriginalOrderAtLimit(t *testing.T) {
	index := New("warning: cache one\nwarning: cache two\nwarning: cache three\n" +
		"cache refresh ignored\nwarning: cache refresh A\nwarning: cache refresh B\n")
	query := Query{Text: "cache refresh", Related: true, Kind: "diagnostics", Limit: 3}
	result, err := index.Search(query)
	if err != nil || len(result.Matches) != 3 {
		t.Fatalf("matches = %+v, err = %v", result, err)
	}
	for k, line := range []int{5, 6, 1} {
		if result.Matches[k].Line != line {
			t.Fatalf("rank %d: got line %d, want %d", k+1, result.Matches[k].Line, line)
		}
	}
}

func BenchmarkRelatedSearch(b *testing.B) {
	original := strings.Repeat("test auth::case_0000 ... ok\n", 10000) +
		"test auth::cold_cache_refresh_session_31ms ... ok\n"
	index := New(original)
	query := Query{Text: "Find the passing case for refreshing a session when the cache is cold", Related: true, Limit: 3, Context: 1}
	b.ReportAllocs()
	for b.Loop() {
		result, err := index.Search(query)
		if err != nil || len(result.Matches) != 3 || result.Matches[0].Line != 10001 {
			b.Fatalf("unexpected result: %+v, %v", result, err)
		}
	}
}

func BenchmarkLiteralNeighborhood(b *testing.B) {
	original := strings.Repeat("progress ok\n", 10000) + "warning: needle\r\nfinal"
	query := Query{Text: "needle", Limit: 1, Context: 1}
	b.ReportAllocs()
	for b.Loop() {
		result, err := New(original).Search(query)
		if err != nil || len(result.Matches) != 1 || result.Matches[0].Text != "progress ok\nwarning: needle\r\nfinal" {
			b.Fatalf("unexpected result: %+v, %v", result, err)
		}
	}
}

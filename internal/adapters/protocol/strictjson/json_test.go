package strictjson

import (
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	deep := strings.Repeat("[", 300) + strings.Repeat("]", 300)
	cases := []struct {
		name string
		in   string
		ok   bool
	}{
		{"object", `{"a":1,"b":[true,null,"x"]}`, true},
		{"escaped pair", `{"a":"😀"}`, true},
		{"empty", ``, false},
		{"truncated object", `{"a":`, false},
		{"truncated string", `{"a":"x`, false},
		{"truncated array", `[1,2`, false},
		{"duplicate key", `{"a":1,"a":2}`, false},
		{"lone high surrogate", `{"a":"\ud800"}`, false},
		{"lone low surrogate", `{"a":"\udc00"}`, false},
		{"invalid utf8", "{\"a\":\"\xff\"}", false},
		{"trailing data", `{} {}`, false},
		{"too deep", deep, false},
		{"garbage", `not json`, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v, err := Parse([]byte(c.in))
			if (err == nil) != c.ok {
				t.Fatalf("Parse err=%v, want ok=%v", err, c.ok)
			}
			if (ValidateJSON([]byte(c.in)) == nil) != c.ok {
				t.Fatal("ValidateJSON disagrees with Parse")
			}
			if c.ok && v == nil {
				t.Fatal("nil value on success")
			}
		})
	}
}

func TestParseTooLarge(t *testing.T) {
	if _, err := Parse(make([]byte, MaxBytes+1)); err != ErrInvalidJSON {
		t.Fatalf("err=%v", err)
	}
}

func TestValueAccessors(t *testing.T) {
	v, err := Parse([]byte(`{"s":"hi","n":12,"t":true,"f":false,"z":null,"l":[1]}`))
	if err != nil {
		t.Fatal(err)
	}
	if v.Get("s").Text() != "hi" || !v.Get("s").Is('"') || v.Get("n").Text() != "12" {
		t.Fatal("string/number accessors wrong")
	}
	if !v.Get("t").Is('t') || !v.Get("f").Is('f') || !v.Get("z").Is('n') || len(v.Get("l").Items) != 1 {
		t.Fatal("kind accessors wrong")
	}
	var nilv *Value
	if nilv.Get("x") != nil || nilv.Text() != "" || nilv.Is('{') || v.Get("missing").Text() != "" {
		t.Fatal("nil handling wrong")
	}
}

func TestCanonicalHash(t *testing.T) {
	a, err := CanonicalHash([]byte(`{"b":1,"a":[1,2]}`))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := CanonicalHash([]byte(" { \"a\" : [1, 2], \"b\" : 1 } "))
	if a != b || len(a) != 64 {
		t.Fatalf("hash mismatch %q %q", a, b)
	}
	for _, bad := range []string{``, `{"a":`, `nope`} {
		if _, err := CanonicalHash([]byte(bad)); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
}

func FuzzParse(f *testing.F) {
	for _, s := range []string{
		`{"a":1}`, `[1,"x",null,true]`, `{"a":"😀"}`, `{"a":"\ud800"}`,
		`{"a":1,"a":2}`, `{"a":`, ``, `[[[[]]]]`, "\xff", `"é"`, `{"k":{"k":[{}]}}`,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		v, err := Parse(data)
		if err != nil {
			if v != nil {
				t.Fatal("value returned with error")
			}
			return
		}
		if v == nil || v.Start < 0 || v.End < v.Start || v.End > len(data) {
			t.Fatalf("bad span %+v for %q", v, data)
		}
		if ValidateJSON(data) != nil {
			t.Fatal("ValidateJSON disagrees with Parse")
		}
	})
}

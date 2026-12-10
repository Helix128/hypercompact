package release

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRedirectToPlainHTTPRefused(t *testing.T) {
	// base is https-like (non-loopback) logic is covered by checkRedirect directly.
	via := mustReq(t, "https://github.com/a")
	if err := checkRedirect(mustReq(t, "http://evil.example/x"), []*http.Request{via}); err == nil {
		t.Fatal("http redirect from https allowed")
	}
	if err := checkRedirect(mustReq(t, "http://127.0.0.1/x"), []*http.Request{via}); err == nil {
		t.Fatal("loopback http redirect from https allowed")
	}
	if err := checkRedirect(mustReq(t, "https://objects.example/x"), []*http.Request{via}); err != nil {
		t.Fatal(err)
	}
	lb := mustReq(t, "http://127.0.0.1:1/a")
	if err := checkRedirect(mustReq(t, "http://localhost:2/x"), []*http.Request{lb}); err != nil {
		t.Fatalf("loopback->loopback http: %v", err)
	}
	if err := checkRedirect(mustReq(t, "http://evil.example/x"), []*http.Request{lb}); err == nil {
		t.Fatal("loopback http -> external http allowed")
	}
}

func TestRedirectCapAndCrossHostHeaders(t *testing.T) {
	via := []*http.Request{}
	for i := 0; i <= maxRedirects; i++ {
		via = append(via, mustReq(t, "https://a.example/"))
	}
	if err := checkRedirect(mustReq(t, "https://a.example/"), via); err == nil {
		t.Fatal("redirect cap not enforced")
	}
	first := mustReq(t, "https://a.example/")
	req := mustReq(t, "https://b.example/")
	req.Header.Set("Authorization", "secret")
	req.Header.Set("Cookie", "c=1")
	if err := checkRedirect(req, []*http.Request{first}); err != nil {
		t.Fatal(err)
	}
	if req.Header.Get("Authorization") != "" || req.Header.Get("Cookie") != "" {
		t.Fatal("credentials kept across hosts")
	}
	same := mustReq(t, "https://a.example/y")
	same.Header.Set("Authorization", "secret")
	_ = checkRedirect(same, []*http.Request{first})
	if same.Header.Get("Authorization") == "" {
		t.Fatal("same-host header dropped")
	}
}

func TestReadRefusesRedirectToExternalHTTP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://evil.example/x", http.StatusFound)
	}))
	defer srv.Close()
	_, err := NewGitHub(srv.URL).Read(context.Background(), srv.URL, 10)
	if err == nil || !strings.Contains(err.Error(), "insecure") {
		t.Fatalf("err = %v", err)
	}
}

func TestLatestStable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"tag_name":"v3","prerelease":false,"draft":true},{"tag_name":"nightly-`+strings.Repeat("a", 40)+`","prerelease":true},{"tag_name":"v2","prerelease":false},{"tag_name":"v1","prerelease":false}]`)
	}))
	defer srv.Close()
	got, err := NewGitHub(srv.URL).LatestStable(context.Background())
	if err != nil || got != "v2" {
		t.Fatalf("got (%q, %v)", got, err)
	}
}

func TestLatestStableSkipsUnsafeTags(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"tag_name":"..","prerelease":false},{"tag_name":".","prerelease":false},{"tag_name":"v9/../x","prerelease":false},{"tag_name":"v9?x","prerelease":false},{"tag_name":"v1","prerelease":false}]`)
	}))
	defer srv.Close()
	got, err := NewGitHub(srv.URL).LatestStable(context.Background())
	if err != nil || got != "v1" {
		t.Fatalf("got (%q, %v), want v1", got, err)
	}
}

func mustReq(t *testing.T, u string) *http.Request {
	r, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

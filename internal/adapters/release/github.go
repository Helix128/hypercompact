package release

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"time"
)

type GitHub struct {
	client *http.Client
	apiURL string
}

func NewGitHub(apiURL string) GitHub {
	return GitHub{apiURL: apiURL, client: &http.Client{Timeout: 2 * time.Minute, CheckRedirect: checkRedirect}}
}

const maxRedirects = 5

// checkRedirect allows https redirects only (loopback http only when the
// original request was loopback http), caps the hop count, and drops
// credentials when the host changes.
func checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) > maxRedirects {
		return fmt.Errorf("too many redirects")
	}
	first := via[0].URL
	if req.URL.Scheme != "https" && !(req.URL.Scheme == "http" && first.Scheme == "http" && isLoopback(req.URL.Hostname()) && isLoopback(first.Hostname())) {
		return fmt.Errorf("refusing an insecure release redirect to %s", req.URL.Redacted())
	}
	if req.URL.Host != via[len(via)-1].URL.Host {
		for _, h := range []string{"Authorization", "Cookie", "Proxy-Authorization"} {
			req.Header.Del(h)
		}
	}
	return nil
}

func isLoopback(h string) bool {
	ip := net.ParseIP(h)
	return h == "localhost" || (ip != nil && ip.IsLoopback())
}

func (g GitHub) Read(ctx context.Context, address string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s: HTTP %s", address, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("download exceeds %d bytes: %s", limit, address)
	}
	return body, nil
}

var nightlyTag = regexp.MustCompile(`^nightly-[0-9a-f]{40}$`)

func (g GitHub) LatestNightly(ctx context.Context) (string, error) {
	return g.firstRelease(ctx, "nightly", func(tag string, prerelease bool) bool { return prerelease && nightlyTag.MatchString(tag) })
}

// LatestStable resolves the newest published non-prerelease tag, so callers
// can fetch every asset from one fixed tag instead of racing "latest".
func (g GitHub) LatestStable(ctx context.Context) (string, error) {
	return g.firstRelease(ctx, "stable", func(tag string, prerelease bool) bool {
		return !prerelease && safeTag.MatchString(tag) && tag != "." && tag != ".."
	})
}

var safeTag = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

func (g GitHub) firstRelease(ctx context.Context, kind string, ok func(tag string, prerelease bool) bool) (string, error) {
	api, err := url.Parse(g.apiURL)
	if err != nil {
		return "", err
	}
	query := api.Query()
	const pageSize = 100
	query.Set("per_page", strconv.Itoa(pageSize))
	for page := 1; ; page++ {
		query.Set("page", strconv.Itoa(page))
		api.RawQuery = query.Encode()
		body, err := g.Read(ctx, api.String(), 16<<20)
		if err != nil {
			return "", fmt.Errorf(kind+" release lookup: %w", err)
		}
		var releases []struct {
			Tag        string `json:"tag_name"`
			Prerelease bool   `json:"prerelease"`
			Draft      bool   `json:"draft"`
		}
		if err := json.Unmarshal(body, &releases); err != nil {
			return "", fmt.Errorf(kind+" release lookup: %w", err)
		}
		for _, release := range releases {
			if !release.Draft && ok(release.Tag, release.Prerelease) {
				return release.Tag, nil
			}
		}
		if len(releases) < pageSize {
			return "", fmt.Errorf("no published %s release was found", kind)
		}
	}
}

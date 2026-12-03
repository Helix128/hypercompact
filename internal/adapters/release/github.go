package release

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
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
	return GitHub{apiURL: apiURL, client: &http.Client{
		Timeout: 2 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return fmt.Errorf("too many redirects")
			}
			if via[len(via)-1].URL.Scheme == "https" && req.URL.Scheme != "https" {
				return fmt.Errorf("refusing an insecure release redirect")
			}
			return nil
		},
	}}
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
			return "", fmt.Errorf("nightly release lookup: %w", err)
		}
		var releases []struct {
			Tag        string `json:"tag_name"`
			Prerelease bool   `json:"prerelease"`
			Draft      bool   `json:"draft"`
		}
		if err := json.Unmarshal(body, &releases); err != nil {
			return "", fmt.Errorf("nightly release lookup: %w", err)
		}
		for _, release := range releases {
			if release.Prerelease && !release.Draft && nightlyTag.MatchString(release.Tag) {
				return release.Tag, nil
			}
		}
		if len(releases) < pageSize {
			return "", fmt.Errorf("no published nightly release was found")
		}
	}
}

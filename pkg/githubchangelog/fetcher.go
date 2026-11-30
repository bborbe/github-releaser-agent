// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package githubchangelog fetches CHANGELOG.md byte content from a target
// GitHub repository at a specific ref via the REST contents API. It is the
// only network boundary the planning step crosses; kept narrow and
// mockable.
//
// Auth model: a bearer token is supplied at construction time (GitHub App
// installation access token or PAT). Empty token means anonymous (60/hr
// rate limit — sufficient for tests, never for production).
package githubchangelog

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/bborbe/errors"
	"github.com/bborbe/github-releaser-agent/pkg/githubapimetrics"
	libhttp "github.com/bborbe/http"
	"github.com/golang/glog"
)

//counterfeiter:generate -o ../../mocks/fetcher.go --fake-name Fetcher . Fetcher

// Fetcher reads CHANGELOG.md bytes from a remote GitHub repo at a ref.
// Implementations MUST be safe for concurrent use. Returned bytes are the
// raw decoded file contents (no base64, no JSON wrapper).
type Fetcher interface {
	Fetch(ctx context.Context, owner, repo, ref string) ([]byte, error)
}

// NewHTTPFetcher constructs a Fetcher backed by net/http against
// api.github.com. token is the bearer token (GitHub App IAT or PAT);
// empty token sends no Authorization header. The internal http.Client
// has a 15-second timeout — operations that exceed this return a wrapped
// context-deadline-exceeded error.
func NewHTTPFetcher(token string, apiMetrics githubapimetrics.Metrics) Fetcher {
	apiBase := apiBaseFromEnv()
	return &httpFetcher{
		client: &http.Client{
			Timeout: 15 * time.Second,
			Transport: retryTransportFor(
				apiBase,
				apiMetrics.Transport(http.DefaultTransport),
			),
		},
		token:   token,
		apiBase: apiBase,
	}
}

// apiBaseFromEnv returns GITHUB_API_BASE_URL when set, so a probe can point
// this client at a stub, and the production GitHub API otherwise.
func apiBaseFromEnv() string {
	if v := os.Getenv("GITHUB_API_BASE_URL"); v != "" {
		return v
	}
	return "https://api.github.com"
}

// retryTransportFor wraps the default transport with the shared rate-limit
// retry round tripper. api.github.com is always retried; the host of apiBase
// is added too when it differs, so a test seam pointing at a stub server is
// covered without duplicating the production host. MaxWait bounds a single
// wait, not the whole call: MaxAttempts (default 5) multiplies it, so MaxWait
// is set to one second to keep the worst-case sleep (5 × 1s) inside the
// client's 15-second timeout, leaving ten seconds for the requests themselves.
// A longer wait is deferred, so the rate-limit response is returned promptly
// instead of surfacing as a context-deadline error.
func retryTransportFor(apiBase string, inner http.RoundTripper) http.RoundTripper {
	hosts := []string{"api.github.com"}
	if u, err := url.Parse(apiBase); err == nil && u.Hostname() != "" &&
		u.Hostname() != "api.github.com" {
		hosts = append(hosts, u.Hostname())
	}
	return libhttp.NewRoundTripperRetryWithBackoff(
		inner,
		libhttp.RetryBackoffOptions{RetryHosts: hosts, MaxWait: 1 * time.Second},
	)
}

// newHTTPFetcherWithBase is an internal constructor used by tests to
// point the fetcher at a test server. Not exported.
func newHTTPFetcherWithBase(
	token, apiBase string,
	apiMetrics githubapimetrics.Metrics,
) Fetcher {
	return &httpFetcher{
		client: &http.Client{
			Timeout:   15 * time.Second,
			Transport: retryTransportFor(apiBase, apiMetrics.Transport(http.DefaultTransport)),
		},
		token:   token,
		apiBase: apiBase,
	}
}

type httpFetcher struct {
	client  *http.Client
	token   string
	apiBase string
}

// contentResponse is the slim JSON shape we read from /repos/.../contents/.
// Extra fields returned by GitHub are ignored.
type contentResponse struct {
	Encoding string `json:"encoding"`
	Content  string `json:"content"`
}

// Fetch implements Fetcher. Returns wrapped errors on:
//   - empty owner/repo/ref (caller bug; returns "fetch CHANGELOG.md: owner empty" etc.)
//   - request construction failure
//   - HTTP transport failure (timeout, DNS, connection reset)
//   - non-2xx response (returns "fetch CHANGELOG.md: status %d: %s")
//   - JSON decode failure
//   - unsupported encoding (returns "fetch CHANGELOG.md: unsupported encoding %q")
//   - base64 decode failure
func (f *httpFetcher) Fetch(ctx context.Context, owner, repo, ref string) ([]byte, error) {
	if owner == "" {
		return nil, errors.Errorf(ctx, "fetch CHANGELOG.md: owner empty")
	}
	if repo == "" {
		return nil, errors.Errorf(ctx, "fetch CHANGELOG.md: repo empty")
	}
	if ref == "" {
		return nil, errors.Errorf(ctx, "fetch CHANGELOG.md: ref empty")
	}

	// owner/repo are path segments, ref is a query value — escape each so a
	// crafted owner/repo/ref cannot corrupt the URL or inject query params.
	endpoint := fmt.Sprintf(
		"%s/repos/%s/%s/contents/CHANGELOG.md?ref=%s",
		f.apiBase, url.PathEscape(owner), url.PathEscape(repo), url.QueryEscape(ref),
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, errors.Wrapf(ctx, err, "fetch CHANGELOG.md: build request")
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if f.token != "" {
		req.Header.Set("Authorization", "Bearer "+f.token)
	}

	resp, err := f.client.Do(req)
	if err != nil {
		return nil, errors.Wrapf(ctx, err, "fetch CHANGELOG.md: http %s/%s@%s", owner, repo, ref)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, errors.Wrapf(ctx, err, "fetch CHANGELOG.md: read body")
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// Truncate body for log safety.
		preview := string(body)
		if len(preview) > 200 {
			preview = preview[:200]
		}
		return nil, errors.Errorf(
			ctx,
			"fetch CHANGELOG.md: status %d: %s",
			resp.StatusCode,
			preview,
		)
	}

	glog.V(2).
		Infof("fetch CHANGELOG.md: GET %s/%s@%s status=%d bytes=%d", owner, repo, ref, resp.StatusCode, len(body))

	var cr contentResponse
	if err := json.Unmarshal(body, &cr); err != nil {
		return nil, errors.Wrapf(ctx, err, "fetch CHANGELOG.md: decode json")
	}
	if cr.Encoding != "base64" {
		return nil, errors.Errorf(
			ctx,
			"fetch CHANGELOG.md: unsupported encoding %q (want base64)",
			cr.Encoding,
		)
	}
	// GitHub embeds literal newlines inside the base64 string; strip them.
	cleaned := strings.NewReplacer("\n", "", "\r", "").Replace(cr.Content)
	decoded, err := base64.StdEncoding.DecodeString(cleaned)
	if err != nil {
		return nil, errors.Wrapf(ctx, err, "fetch CHANGELOG.md: base64 decode")
	}
	return decoded, nil
}

// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package githubapimetrics counts every GitHub API HTTP round trip an agent
// makes, split by the rate-limit bucket the request path spends, and stamps
// each sample with the App id (credential) and cluster so spend is
// attributable across the fleet.
//
// The counters are registered on the per-run registry the Kubernetes Job
// pushes when a release finishes; there is no /metrics endpoint. The same
// metric names and label sets are exposed by github-pr-watcher and
// github-build-watcher, so a cross-service query can group by bucket and
// join the agents' spend.
//
// Every bounded label combination is pre-initialised to zero. The search and
// graphql buckets are unreachable in this agent today — every call site is a
// core /repos/... endpoint — and they are kept deliberately: the
// cross-service query groups by bucket, so a uniform bucket domain is what
// keeps this agent's rows joinable with the watchers'.
package githubapimetrics

import (
	"bytes"
	"io"
	"net/http"
	"strconv"
	"strings"

	libhttp "github.com/bborbe/http"
	"github.com/prometheus/client_golang/prometheus"
)

const (
	// BucketCore is the rate-limit bucket for the default REST endpoints.
	BucketCore = "core"
	// BucketSearch is the rate-limit bucket for /search endpoints.
	BucketSearch = "search"
	// BucketGraphQL is the rate-limit bucket for the GraphQL endpoint.
	BucketGraphQL = "graphql"

	// OutcomeSuccess marks a round trip whose status is below 400.
	OutcomeSuccess = "success"
	// OutcomeError marks a round trip that failed or returned status >= 400.
	OutcomeError = "error"

	// ServiceName is the service label value shared by every series this
	// package emits. It is deliberately the agent's own name, not the
	// factory's maintainer-agent-github-releaser, so the cross-service query
	// lines up with the watchers.
	ServiceName = "github-releaser-agent"
)

// Bucket returns the GitHub rate-limit bucket a request spends, derived from
// the request path only. A response header must never be consulted: the
// bucket a response names belongs to that response and arrives after the
// call, so reading it misattributes every call that follows a different
// bucket's response.
func Bucket(req *http.Request) string {
	if req == nil || req.URL == nil {
		return BucketCore
	}
	path := req.URL.Path
	switch {
	case strings.HasPrefix(path, "/search/"), strings.HasPrefix(path, "/api/v3/search/"):
		return BucketSearch
	case path == "/graphql", path == "/api/graphql":
		return BucketGraphQL
	default:
		return BucketCore
	}
}

// Credential returns the App id as a decimal string, or "anonymous" when the
// id is not positive. It never returns a token, a PEM or an empty string.
func Credential(appID int64) string {
	if appID <= 0 {
		return "anonymous"
	}
	return strconv.FormatInt(appID, 10)
}

// Metrics owns both halves of one mechanism: the counters and the transport
// that feeds them. Installing the transport without the counters, or the
// reverse, is never a valid combination, so they share one interface.
type Metrics interface {
	// IncCall records one round trip in bucket with outcome.
	IncCall(bucket, outcome string)
	// IncRateLimited records one rate-limited response in bucket with class.
	IncRateLimited(bucket, class string)
	// AddCalls adds delta to the call counter for bucket/outcome. A run-once
	// process uses it to carry the value a previous run already pushed, so the
	// pushed series stays cumulative across runs.
	AddCalls(bucket, outcome string, delta float64)
	// AddRateLimited adds delta to the rate-limited counter for bucket/class.
	AddRateLimited(bucket, class string, delta float64)
	// Transport wraps base so every wire attempt is counted.
	Transport(base http.RoundTripper) http.RoundTripper
}

// New registers the counters on registry and returns a usable Metrics. The
// registry is the per-run one the caller pushes; credential is the App id
// string from Credential and cluster is the deployment's cluster label.
func New(registry *prometheus.Registry, credential, cluster string) Metrics {
	m := &metrics{
		credential: credential,
		cluster:    cluster,
		calls: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "github_api_calls_total",
				Help: "Total GitHub API HTTP round trips, counted once per call at the transport including transport errors, by service, credential, rate-limit bucket, outcome and cluster. The bucket is derived from the request path (search, graphql or core), never from a response header; outcome is success for a status below 400 and error otherwise.",
			},
			[]string{"service", "credential", "bucket", "outcome", "cluster"},
		),
		rateLimited: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "github_api_rate_limited_total",
				Help: "Total GitHub API responses rejected by rate limiting, by service, credential, request-path bucket, class and cluster. Counted when the status is 429, or 403 with X-RateLimit-Remaining: 0 or a Retry-After header; class is primary, secondary or unclassified from the shared bborbe/http classifier.",
			},
			[]string{"service", "credential", "bucket", "class", "cluster"},
		),
	}
	registry.MustRegister(m.calls, m.rateLimited)
	m.preinitialise()
	return m
}

type metrics struct {
	credential  string
	cluster     string
	calls       *prometheus.CounterVec
	rateLimited *prometheus.CounterVec
}

// preinitialise materialises every bounded label combination at zero so a
// missing count reads as zero rather than as an absent series.
func (m *metrics) preinitialise() {
	for _, bucket := range []string{BucketCore, BucketSearch, BucketGraphQL} {
		for _, outcome := range []string{OutcomeSuccess, OutcomeError} {
			m.calls.WithLabelValues(ServiceName, m.credential, bucket, outcome, m.cluster).Add(0)
		}
		for _, class := range []string{
			string(libhttp.RateLimitClassPrimary),
			string(libhttp.RateLimitClassSecondary),
			string(libhttp.RateLimitClassUnclassified),
		} {
			m.rateLimited.WithLabelValues(
				ServiceName,
				m.credential,
				bucket,
				class,
				m.cluster,
			).Add(0)
		}
	}
}

// IncCall implements Metrics.
func (m *metrics) IncCall(bucket, outcome string) {
	m.calls.WithLabelValues(ServiceName, m.credential, bucket, outcome, m.cluster).Inc()
}

// IncRateLimited implements Metrics.
func (m *metrics) IncRateLimited(bucket, class string) {
	m.rateLimited.WithLabelValues(ServiceName, m.credential, bucket, class, m.cluster).Inc()
}

// AddCalls implements Metrics.
func (m *metrics) AddCalls(bucket, outcome string, delta float64) {
	m.calls.WithLabelValues(ServiceName, m.credential, bucket, outcome, m.cluster).Add(delta)
}

// AddRateLimited implements Metrics.
func (m *metrics) AddRateLimited(bucket, class string, delta float64) {
	m.rateLimited.WithLabelValues(ServiceName, m.credential, bucket, class, m.cluster).Add(delta)
}

// Transport implements Metrics.
func (m *metrics) Transport(base http.RoundTripper) http.RoundTripper {
	return &countingRoundTripper{metrics: m, inner: base}
}

type countingRoundTripper struct {
	metrics Metrics
	inner   http.RoundTripper
}

// RoundTrip calls the inner transport first, then records the call and any
// rate limiting, returning the response and error unchanged. It never reads
// the response body.
func (t *countingRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.inner.RoundTrip(req)

	bucket := Bucket(req)
	if err == nil && resp != nil && resp.StatusCode < 400 {
		t.metrics.IncCall(bucket, OutcomeSuccess)
	} else {
		t.metrics.IncCall(bucket, OutcomeError)
	}

	if resp != nil && isRateLimited(resp) {
		t.metrics.IncRateLimited(bucket, string(rateLimitClass(resp)))
	}

	return resp, err
}

// rateLimitClass classifies resp with the shared GitHub rate-limit rule
// (bborbe/http ClassifyRateLimitResponse). The response body is read into a
// copy and restored so the caller still reads the full body.
func rateLimitClass(resp *http.Response) libhttp.RateLimitClass {
	switch libhttp.ClassifyRateLimitResponse(resp, readAndRestoreBody(resp)) {
	case libhttp.RateLimitClassPrimary:
		return libhttp.RateLimitClassPrimary
	case libhttp.RateLimitClassSecondary:
		return libhttp.RateLimitClassSecondary
	default:
		return libhttp.RateLimitClassUnclassified
	}
}

// rateLimitBodyPeekBytes bounds how much of a rate-limit response body is
// buffered for classification.
const rateLimitBodyPeekBytes = 4096

// readAndRestoreBody reads at most rateLimitBodyPeekBytes of resp.Body and
// replaces resp.Body with a reader that replays those bytes followed by the
// unread remainder, so the caller still reads the full body. A read error is
// not swallowed: it re-surfaces on the caller's own read, after the prefix.
func readAndRestoreBody(resp *http.Response) []byte {
	if resp == nil || resp.Body == nil {
		return nil
	}
	prefix, readErr := io.ReadAll(io.LimitReader(resp.Body, rateLimitBodyPeekBytes))
	rest := io.Reader(resp.Body)
	if readErr != nil {
		rest = rateLimitErrReader{err: readErr}
	}
	resp.Body = rateLimitPeekedBody{
		Reader: io.MultiReader(bytes.NewReader(prefix), rest),
		Closer: resp.Body,
	}
	return prefix
}

// rateLimitPeekedBody replays a buffered prefix before the rest of the
// original body and closes the original body.
type rateLimitPeekedBody struct {
	io.Reader
	io.Closer
}

// rateLimitErrReader returns err on every read.
type rateLimitErrReader struct {
	err error
}

func (r rateLimitErrReader) Read([]byte) (int, error) {
	return 0, r.err
}

// isRateLimited reports whether the response is a rate-limit response: a 429,
// or a 403 carrying X-RateLimit-Remaining: 0 or a Retry-After header.
func isRateLimited(resp *http.Response) bool {
	if resp.StatusCode == http.StatusTooManyRequests {
		return true
	}
	if resp.StatusCode != http.StatusForbidden {
		return false
	}
	if resp.Header.Get("Retry-After") != "" {
		return true
	}
	return resp.Header.Get("X-RateLimit-Remaining") == "0"
}

// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package githubapimetrics_test

import (
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/bborbe/github-releaser-agent/pkg/githubapimetrics"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

// roundTripperFunc adapts a function to http.RoundTripper.
type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// newRequest builds a GET request against api.github.com at path.
func newRequest(path string) *http.Request {
	req, err := http.NewRequest(http.MethodGet, "https://api.github.com"+path, nil)
	Expect(err).NotTo(HaveOccurred())
	return req
}

// sampleValue returns the value of the sample in family whose labels match
// want exactly, or -1 when no such sample exists.
func sampleValue(registry *prometheus.Registry, family string, want map[string]string) float64 {
	families, err := registry.Gather()
	Expect(err).NotTo(HaveOccurred())
	for _, mf := range families {
		if mf.GetName() != family {
			continue
		}
		for _, m := range mf.GetMetric() {
			if labelsMatch(m, want) {
				return m.GetCounter().GetValue()
			}
		}
	}
	return -1
}

func labelsMatch(m *dto.Metric, want map[string]string) bool {
	if len(m.GetLabel()) != len(want) {
		return false
	}
	for _, lp := range m.GetLabel() {
		if want[lp.GetName()] != lp.GetValue() {
			return false
		}
	}
	return true
}

var _ = Describe("Bucket", func() {
	DescribeTable("derives the bucket from the request path only",
		func(path, expected string) {
			Expect(githubapimetrics.Bucket(newRequest(path))).To(Equal(expected))
		},
		Entry("/search/issues", "/search/issues", githubapimetrics.BucketSearch),
		Entry("/api/v3/search/issues", "/api/v3/search/issues", githubapimetrics.BucketSearch),
		Entry("/graphql", "/graphql", githubapimetrics.BucketGraphQL),
		Entry("/api/graphql", "/api/graphql", githubapimetrics.BucketGraphQL),
		Entry("/repos/o/r/tags", "/repos/o/r/tags", githubapimetrics.BucketCore),
		Entry("/rate_limit", "/rate_limit", githubapimetrics.BucketCore),
		Entry("/search without trailing slash", "/search", githubapimetrics.BucketCore),
		Entry("/repos/o/search/x", "/repos/o/search/x", githubapimetrics.BucketCore),
		Entry("/graphql/x", "/graphql/x", githubapimetrics.BucketCore),
	)

	It("ignores the query string", func() {
		req, err := http.NewRequest(
			http.MethodGet,
			"https://api.github.com/repos/o/r/tags?foo=/search/",
			nil,
		)
		Expect(err).NotTo(HaveOccurred())
		Expect(githubapimetrics.Bucket(req)).To(Equal(githubapimetrics.BucketCore))
	})

	It("returns core for a nil request", func() {
		Expect(githubapimetrics.Bucket(nil)).To(Equal(githubapimetrics.BucketCore))
	})
})

var _ = Describe("Credential", func() {
	DescribeTable("returns the App id or anonymous",
		func(appID int64, expected string) {
			Expect(githubapimetrics.Credential(appID)).To(Equal(expected))
		},
		Entry("zero", int64(0), "anonymous"),
		Entry("negative", int64(-1), "anonymous"),
		Entry("positive", int64(123456), "123456"),
	)
})

var _ = Describe("New", func() {
	var registry *prometheus.Registry

	BeforeEach(func() {
		registry = prometheus.NewRegistry()
		githubapimetrics.New(registry, "test", "test-cluster")
	})

	It("pre-initialises every bounded combination to zero", func() {
		for _, bucket := range []string{
			githubapimetrics.BucketCore,
			githubapimetrics.BucketSearch,
			githubapimetrics.BucketGraphQL,
		} {
			for _, outcome := range []string{
				githubapimetrics.OutcomeSuccess,
				githubapimetrics.OutcomeError,
			} {
				Expect(sampleValue(registry, "github_api_calls_total", map[string]string{
					"service":    githubapimetrics.ServiceName,
					"credential": "test",
					"bucket":     bucket,
					"outcome":    outcome,
					"cluster":    "test-cluster",
				})).To(Equal(0.0), "calls %s/%s", bucket, outcome)
			}
			for _, class := range []string{"primary", "secondary", "unclassified"} {
				Expect(sampleValue(registry, "github_api_rate_limited_total", map[string]string{
					"service":    githubapimetrics.ServiceName,
					"credential": "test",
					"bucket":     bucket,
					"class":      class,
					"cluster":    "test-cluster",
				})).To(Equal(0.0), "rate limited %s/%s", bucket, class)
			}
		}
	})

	It("exposes both families with exactly the expected label keys", func() {
		families, err := registry.Gather()
		Expect(err).NotTo(HaveOccurred())

		expected := map[string][]string{
			"github_api_calls_total": {
				"bucket",
				"cluster",
				"credential",
				"outcome",
				"service",
			},
			"github_api_rate_limited_total": {
				"bucket",
				"class",
				"cluster",
				"credential",
				"service",
			},
		}
		for name, wantKeys := range expected {
			var found *dto.MetricFamily
			for _, mf := range families {
				if mf.GetName() == name {
					found = mf
				}
			}
			Expect(found).NotTo(BeNil(), "family %s present", name)
			keys := make([]string, 0, len(found.GetMetric()[0].GetLabel()))
			for _, lp := range found.GetMetric()[0].GetLabel() {
				keys = append(keys, lp.GetName())
			}
			Expect(keys).To(ConsistOf(wantKeys))
		}
	})
})

var _ = Describe("counting transport", func() {
	var registry *prometheus.Registry
	var metrics githubapimetrics.Metrics

	BeforeEach(func() {
		registry = prometheus.NewRegistry()
		metrics = githubapimetrics.New(registry, "test", "test-cluster")
	})

	callValue := func(bucket, outcome string) float64 {
		return sampleValue(registry, "github_api_calls_total", map[string]string{
			"service":    githubapimetrics.ServiceName,
			"credential": "test",
			"bucket":     bucket,
			"outcome":    outcome,
			"cluster":    "test-cluster",
		})
	}

	rateLimitedValue := func(bucket, class string) float64 {
		return sampleValue(registry, "github_api_rate_limited_total", map[string]string{
			"service":    githubapimetrics.ServiceName,
			"credential": "test",
			"bucket":     bucket,
			"class":      class,
			"cluster":    "test-cluster",
		})
	}

	It(
		"attributes each call to the bucket its request path spends, not the previous response",
		func() {
			transport := metrics.Transport(
				roundTripperFunc(func(req *http.Request) (*http.Response, error) {
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"X-Ratelimit-Resource": []string{"core"}},
						Body:       http.NoBody,
					}, nil
				}),
			)

			_, err := transport.RoundTrip(newRequest("/search/issues"))
			Expect(err).NotTo(HaveOccurred())

			// This core response names the core bucket in its header. A
			// response-derived implementation would attribute the NEXT call to
			// core; a path-derived one keeps it on search.
			_, err = transport.RoundTrip(newRequest("/repos/o/r/tags"))
			Expect(err).NotTo(HaveOccurred())

			_, err = transport.RoundTrip(newRequest("/search/issues"))
			Expect(err).NotTo(HaveOccurred())

			Expect(callValue(githubapimetrics.BucketSearch, githubapimetrics.OutcomeSuccess)).
				To(Equal(2.0))
			Expect(callValue(githubapimetrics.BucketCore, githubapimetrics.OutcomeSuccess)).
				To(Equal(1.0))
		},
	)

	It("does not move a call to another bucket when a header contradicts the path", func() {
		transport := metrics.Transport(
			roundTripperFunc(func(req *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"X-Ratelimit-Resource": []string{"search"}},
					Body:       http.NoBody,
				}, nil
			}),
		)

		_, err := transport.RoundTrip(newRequest("/repos/o/r/tags"))
		Expect(err).NotTo(HaveOccurred())

		Expect(callValue(githubapimetrics.BucketCore, githubapimetrics.OutcomeSuccess)).
			To(Equal(1.0))
		Expect(callValue(githubapimetrics.BucketSearch, githubapimetrics.OutcomeSuccess)).
			To(Equal(0.0))
	})

	It("counts a transport error as one error", func() {
		transport := metrics.Transport(
			roundTripperFunc(func(req *http.Request) (*http.Response, error) {
				return nil, errors.New("boom")
			}),
		)

		_, err := transport.RoundTrip(newRequest("/repos/o/r/tags"))
		Expect(err).To(HaveOccurred())

		Expect(callValue(githubapimetrics.BucketCore, githubapimetrics.OutcomeError)).
			To(Equal(1.0))
		Expect(rateLimitedValue(githubapimetrics.BucketCore, "unclassified")).To(Equal(0.0))
	})

	It("counts a 429 as one error plus one unclassified rate-limit", func() {
		transport := metrics.Transport(
			roundTripperFunc(func(req *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusTooManyRequests,
					Header:     http.Header{},
					Body:       http.NoBody,
				}, nil
			}),
		)

		_, err := transport.RoundTrip(newRequest("/repos/o/r/tags"))
		Expect(err).NotTo(HaveOccurred())

		Expect(callValue(githubapimetrics.BucketCore, githubapimetrics.OutcomeError)).
			To(Equal(1.0))
		Expect(rateLimitedValue(githubapimetrics.BucketCore, "unclassified")).To(Equal(1.0))
	})

	DescribeTable("counts a rate-limiting 403 under its class",
		func(header http.Header, wantClass string) {
			transport := metrics.Transport(
				roundTripperFunc(func(req *http.Request) (*http.Response, error) {
					return &http.Response{
						StatusCode: http.StatusForbidden,
						Header:     header,
						Body:       http.NoBody,
					}, nil
				}),
			)

			_, err := transport.RoundTrip(newRequest("/repos/o/r/tags"))
			Expect(err).NotTo(HaveOccurred())

			Expect(callValue(githubapimetrics.BucketCore, githubapimetrics.OutcomeError)).
				To(Equal(1.0))
			for _, class := range []string{"primary", "secondary", "unclassified"} {
				want := 0.0
				if class == wantClass {
					want = 1.0
				}
				Expect(rateLimitedValue(githubapimetrics.BucketCore, class)).To(Equal(want))
			}
		},
		Entry("X-RateLimit-Remaining: 0",
			http.Header{"X-Ratelimit-Remaining": []string{"0"}}, "primary"),
		Entry("Retry-After", http.Header{"Retry-After": []string{"60"}}, "secondary"),
	)

	It("labels a primary rate limit with class primary", func() {
		const body = `{"message":"API rate limit exceeded"}`
		transport := metrics.Transport(
			roundTripperFunc(func(req *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusTooManyRequests,
					Header:     http.Header{"X-Ratelimit-Remaining": []string{"0"}},
					Body:       io.NopCloser(strings.NewReader(body)),
				}, nil
			}),
		)

		_, err := transport.RoundTrip(newRequest("/repos/o/r/tags"))
		Expect(err).NotTo(HaveOccurred())

		Expect(rateLimitedValue(githubapimetrics.BucketCore, "primary")).To(Equal(1.0))
		Expect(rateLimitedValue(githubapimetrics.BucketCore, "secondary")).To(Equal(0.0))
		Expect(rateLimitedValue(githubapimetrics.BucketCore, "unclassified")).To(Equal(0.0))
	})

	It("labels a secondary rate limit with class secondary", func() {
		const body = `{"message":"You have exceeded a secondary rate limit"}`
		transport := metrics.Transport(
			roundTripperFunc(func(req *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusTooManyRequests,
					Header:     http.Header{"Retry-After": []string{"1"}},
					Body:       io.NopCloser(strings.NewReader(body)),
				}, nil
			}),
		)

		_, err := transport.RoundTrip(newRequest("/repos/o/r/tags"))
		Expect(err).NotTo(HaveOccurred())

		Expect(rateLimitedValue(githubapimetrics.BucketCore, "secondary")).To(Equal(1.0))
		Expect(rateLimitedValue(githubapimetrics.BucketCore, "primary")).To(Equal(0.0))
		Expect(rateLimitedValue(githubapimetrics.BucketCore, "unclassified")).To(Equal(0.0))
	})

	It("leaves the response body readable for the caller after classifying", func() {
		const body = `{"message":"API rate limit exceeded"}`
		transport := metrics.Transport(
			roundTripperFunc(func(req *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusTooManyRequests,
					Header:     http.Header{"X-Ratelimit-Remaining": []string{"0"}},
					Body:       io.NopCloser(strings.NewReader(body)),
				}, nil
			}),
		)

		resp, err := transport.RoundTrip(newRequest("/repos/o/r/tags"))
		Expect(err).NotTo(HaveOccurred())
		read, readErr := io.ReadAll(resp.Body)
		Expect(readErr).NotTo(HaveOccurred())
		Expect(string(read)).To(Equal(body))
		Expect(rateLimitedValue(githubapimetrics.BucketCore, "primary")).To(Equal(1.0))
	})

	It("does not count a plain 403 as rate limited", func() {
		transport := metrics.Transport(
			roundTripperFunc(func(req *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusForbidden,
					Header:     http.Header{},
					Body:       http.NoBody,
				}, nil
			}),
		)

		_, err := transport.RoundTrip(newRequest("/repos/o/r/tags"))
		Expect(err).NotTo(HaveOccurred())

		Expect(callValue(githubapimetrics.BucketCore, githubapimetrics.OutcomeError)).
			To(Equal(1.0))
		Expect(rateLimitedValue(githubapimetrics.BucketCore, "unclassified")).To(Equal(0.0))
	})
})

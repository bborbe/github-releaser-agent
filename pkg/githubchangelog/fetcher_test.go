// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package githubchangelog_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"time"

	"github.com/bborbe/github-releaser-agent/pkg/githubapimetrics"
	"github.com/bborbe/github-releaser-agent/pkg/githubchangelog"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

var _ = Describe("httpFetcher", func() {
	ctx := context.Background()

	It("happy path: returns decoded base64 content", func() {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{
				"encoding": "base64",
				"content":  "IyMgVW5yZWxlYXNlZAo=",
			})
		}))
		defer server.Close()

		fetcher := githubchangelog.NewHTTPFetcherForTest(
			"test-token",
			server.URL,
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		data, err := fetcher.Fetch(ctx, "bborbe", "maintainer", "master")

		Expect(err).NotTo(HaveOccurred())
		Expect(data).To(Equal([]byte("## Unreleased\n")))
	})

	It("authorization header forwarded", func() {
		var capturedAuth string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			capturedAuth = r.Header.Get("Authorization")
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{
				"encoding": "base64",
				"content":  "IyMgVW5yZWxlYXNlZAo=",
			})
		}))
		defer server.Close()

		fetcher := githubchangelog.NewHTTPFetcherForTest(
			"test-token",
			server.URL,
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		_, err := fetcher.Fetch(ctx, "bborbe", "maintainer", "master")
		Expect(err).NotTo(HaveOccurred())
		Expect(capturedAuth).To(Equal("Bearer test-token"))
	})

	It("no auth header when token empty", func() {
		var capturedAuth string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			capturedAuth = r.Header.Get("Authorization")
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{
				"encoding": "base64",
				"content":  "IyMgVW5yZWxlYXNlZAo=",
			})
		}))
		defer server.Close()

		fetcher := githubchangelog.NewHTTPFetcherForTest(
			"",
			server.URL,
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		_, err := fetcher.Fetch(ctx, "bborbe", "maintainer", "master")
		Expect(err).NotTo(HaveOccurred())
		Expect(capturedAuth).To(BeEmpty())
	})

	It("url contains owner/repo/ref", func() {
		var capturedPath, capturedRef string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			capturedPath = r.URL.Path
			capturedRef = r.URL.Query().Get("ref")
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{
				"encoding": "base64",
				"content":  "IyMgVW5yZWxlYXNlZAo=",
			})
		}))
		defer server.Close()

		fetcher := githubchangelog.NewHTTPFetcherForTest(
			"test-token",
			server.URL,
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		_, err := fetcher.Fetch(ctx, "foo", "bar", "mybranch")
		Expect(err).NotTo(HaveOccurred())
		Expect(capturedPath).To(Equal("/repos/foo/bar/contents/CHANGELOG.md"))
		Expect(capturedRef).To(Equal("mybranch"))
	})

	It("404 returns wrapped error", func() {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]string{"message": "Not Found"})
		}))
		defer server.Close()

		fetcher := githubchangelog.NewHTTPFetcherForTest(
			"test-token",
			server.URL,
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		_, err := fetcher.Fetch(ctx, "bborbe", "maintainer", "master")

		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("fetch CHANGELOG.md"))
		Expect(err.Error()).To(ContainSubstring("status 404"))
	})

	It("5xx returns wrapped error", func() {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		defer server.Close()

		fetcher := githubchangelog.NewHTTPFetcherForTest(
			"test-token",
			server.URL,
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		_, err := fetcher.Fetch(ctx, "bborbe", "maintainer", "master")

		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("fetch CHANGELOG.md"))
		Expect(err.Error()).To(ContainSubstring("status 503"))
	})

	It("malformed JSON returns wrapped error", func() {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("not-json"))
		}))
		defer server.Close()

		fetcher := githubchangelog.NewHTTPFetcherForTest(
			"test-token",
			server.URL,
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		_, err := fetcher.Fetch(ctx, "bborbe", "maintainer", "master")

		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("decode json"))
	})

	It("unsupported encoding rejected", func() {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{
				"encoding": "utf-8",
				"content":  "hi",
			})
		}))
		defer server.Close()

		fetcher := githubchangelog.NewHTTPFetcherForTest(
			"test-token",
			server.URL,
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		_, err := fetcher.Fetch(ctx, "bborbe", "maintainer", "master")

		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("unsupported encoding \"utf-8\""))
	})

	It("bad base64 returns wrapped error", func() {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{
				"encoding": "base64",
				"content":  "!!!not-base64!!!",
			})
		}))
		defer server.Close()

		fetcher := githubchangelog.NewHTTPFetcherForTest(
			"test-token",
			server.URL,
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		_, err := fetcher.Fetch(ctx, "bborbe", "maintainer", "master")

		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("base64 decode"))
	})

	It("empty owner rejected", func() {
		server := httptest.NewServer(
			http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}),
		)
		defer server.Close()

		fetcher := githubchangelog.NewHTTPFetcherForTest(
			"test-token",
			server.URL,
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		_, err := fetcher.Fetch(ctx, "", "maintainer", "master")

		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("owner empty"))
	})

	It("empty repo rejected", func() {
		server := httptest.NewServer(
			http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}),
		)
		defer server.Close()

		fetcher := githubchangelog.NewHTTPFetcherForTest(
			"test-token",
			server.URL,
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		_, err := fetcher.Fetch(ctx, "bborbe", "", "master")

		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("repo empty"))
	})

	It("empty ref rejected", func() {
		server := httptest.NewServer(
			http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}),
		)
		defer server.Close()

		fetcher := githubchangelog.NewHTTPFetcherForTest(
			"test-token",
			server.URL,
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		_, err := fetcher.Fetch(ctx, "bborbe", "maintainer", "")

		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("ref empty"))
	})

	It("newlines in base64 content stripped", func() {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			// Base64 of "## Unreleased\n" with embedded newline
			_ = json.NewEncoder(w).Encode(map[string]string{
				"encoding": "base64",
				"content":  "IyMgVW5y\nZWxlYXNlZAo=",
			})
		}))
		defer server.Close()

		fetcher := githubchangelog.NewHTTPFetcherForTest(
			"test-token",
			server.URL,
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		data, err := fetcher.Fetch(ctx, "bborbe", "maintainer", "master")

		Expect(err).NotTo(HaveOccurred())
		Expect(data).To(Equal([]byte("## Unreleased\n")))
	})

	It("retries a 429 and succeeds on the second attempt", func() {
		requestCount := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requestCount++
			if requestCount == 1 {
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{
				"encoding": "base64",
				"content":  "IyMgVW5yZWxlYXNlZAo=",
			})
		}))
		defer server.Close()

		fetcher := githubchangelog.NewHTTPFetcherForTest(
			"test-token",
			server.URL,
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		data, err := fetcher.Fetch(ctx, "bborbe", "maintainer", "master")

		Expect(err).NotTo(HaveOccurred())
		Expect(data).To(Equal([]byte("## Unreleased\n")))
		Expect(requestCount).To(Equal(2))
	})

	It("defers a 429 whose Retry-After exceeds the max wait", func() {
		requestCount := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requestCount++
			w.Header().Set("Retry-After", "60")
			w.WriteHeader(http.StatusTooManyRequests)
		}))
		defer server.Close()

		fetcher := githubchangelog.NewHTTPFetcherForTest(
			"test-token",
			server.URL,
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		started := time.Now()
		_, err := fetcher.Fetch(ctx, "bborbe", "maintainer", "master")
		elapsed := time.Since(started)

		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("status 429"))
		Expect(requestCount).To(Equal(1))
		Expect(elapsed).To(BeNumerically("<", 5*time.Second))
	})

	It("does not retry a plain 403", func() {
		requestCount := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requestCount++
			w.WriteHeader(http.StatusForbidden)
		}))
		defer server.Close()

		fetcher := githubchangelog.NewHTTPFetcherForTest(
			"test-token",
			server.URL,
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		_, err := fetcher.Fetch(ctx, "bborbe", "maintainer", "master")

		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("status 403"))
		Expect(requestCount).To(Equal(1))
	})
})

var _ = Describe("github API metrics wiring", func() {
	It("counts a production-constructor fetch with the full expected label set", func() {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{
				"encoding": "base64",
				"content":  "IyMgVW5yZWxlYXNlZAo=",
			})
		}))
		defer server.Close()

		registry := prometheus.NewRegistry()
		metrics := githubapimetrics.New(registry, "test", "test-cluster")
		fetcher := githubchangelog.NewHTTPFetcherForTest("test-token", server.URL, metrics)
		_, err := fetcher.Fetch(context.Background(), "bborbe", "maintainer", "master")
		Expect(err).NotTo(HaveOccurred())

		want := map[string]string{
			"service":    "github-releaser-agent",
			"credential": "test",
			"bucket":     "core",
			"outcome":    "success",
			"cluster":    "test-cluster",
		}

		var found *dto.Metric
		families, err := registry.Gather()
		Expect(err).NotTo(HaveOccurred())
		for _, mf := range families {
			if mf.GetName() != "github_api_calls_total" {
				continue
			}
			for _, m := range mf.GetMetric() {
				labels := map[string]string{}
				for _, lp := range m.GetLabel() {
					labels[lp.GetName()] = lp.GetValue()
				}
				if labels["outcome"] == "success" && m.GetCounter().GetValue() == 1 {
					found = m
				}
			}
		}
		Expect(found).NotTo(BeNil())

		got := map[string]string{}
		for _, lp := range found.GetLabel() {
			got[lp.GetName()] = lp.GetValue()
		}
		Expect(got).To(Equal(want))
		Expect(found.GetCounter().GetValue()).To(Equal(1.0))
	})
})

var _ = Describe("apiBaseFromEnv", func() {
	ctx := context.Background()

	restoreEnv := func() {
		previous, had := os.LookupEnv("GITHUB_API_BASE_URL")
		DeferCleanup(func() {
			if had {
				_ = os.Setenv("GITHUB_API_BASE_URL", previous)
			} else {
				_ = os.Unsetenv("GITHUB_API_BASE_URL")
			}
		})
	}

	It("production constructor uses api.github.com when unset", func() {
		restoreEnv()
		_ = os.Unsetenv("GITHUB_API_BASE_URL")

		Expect(githubchangelog.APIBaseFromEnv()).To(Equal("https://api.github.com"))

		reached := false
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			reached = true
		}))
		defer server.Close()

		fetcher := githubchangelog.NewHTTPFetcher(
			"",
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		reqCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		defer cancel()
		_, _ = fetcher.Fetch(reqCtx, "bborbe", "maintainer", "master")

		Expect(reached).To(BeFalse())
	})

	It("production constructor honours GITHUB_API_BASE_URL", func() {
		reached := false
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			reached = true
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{
				"encoding": "base64",
				"content":  "IyMgVW5yZWxlYXNlZAo=",
			})
		}))
		defer server.Close()

		GinkgoT().Setenv("GITHUB_API_BASE_URL", server.URL)

		fetcher := githubchangelog.NewHTTPFetcher(
			"test-token",
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		data, err := fetcher.Fetch(ctx, "bborbe", "maintainer", "master")

		Expect(err).NotTo(HaveOccurred())
		Expect(data).To(Equal([]byte("## Unreleased\n")))
		Expect(reached).To(BeTrue())
	})
})

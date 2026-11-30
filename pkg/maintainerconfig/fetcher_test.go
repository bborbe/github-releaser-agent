// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package maintainerconfig_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"time"

	"github.com/bborbe/errors"
	"github.com/bborbe/github-releaser-agent/pkg/githubapimetrics"
	"github.com/bborbe/github-releaser-agent/pkg/maintainerconfig"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/prometheus/client_golang/prometheus"
)

var _ = Describe("httpFetcher", func() {
	ctx := context.Background()

	It("happy path: 200 OK with valid base64 YAML returns decoded bytes", func() {
		yamlBytes := []byte("release:\n  changelogRewrite: true\n")
		encoded := base64.StdEncoding.EncodeToString(yamlBytes)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			Expect(r.URL.Path).To(Equal("/repos/bborbe/maintainer/contents/.maintainer.yaml"))
			Expect(r.URL.Query().Get("ref")).To(Equal("master"))
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{
				"encoding": "base64",
				"content":  encoded,
			})
		}))
		defer server.Close()

		fetcher := maintainerconfig.NewHTTPFetcherForTest(
			"",
			server.URL,
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		data, err := fetcher.Fetch(ctx, "bborbe", "maintainer", "master")

		Expect(err).NotTo(HaveOccurred())
		Expect(data).To(Equal(yamlBytes))
	})

	It("404: file absent returns ErrFileNotFound", func() {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]string{"message": "Not Found"})
		}))
		defer server.Close()

		fetcher := maintainerconfig.NewHTTPFetcherForTest(
			"",
			server.URL,
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		data, err := fetcher.Fetch(ctx, "bborbe", "maintainer", "master")

		Expect(errors.Is(err, maintainerconfig.ErrFileNotFound)).To(BeTrue())
		Expect(data).To(BeNil())
	})

	It("500: server error returns wrapped non-2xx error", func() {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("boom"))
		}))
		defer server.Close()

		fetcher := maintainerconfig.NewHTTPFetcherForTest(
			"",
			server.URL,
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		data, err := fetcher.Fetch(ctx, "bborbe", "maintainer", "master")

		Expect(err).To(HaveOccurred())
		Expect(errors.Is(err, maintainerconfig.ErrFileNotFound)).To(BeFalse())
		Expect(err.Error()).To(ContainSubstring("status 500"))
		Expect(data).To(BeNil())
	})

	It("500 response with sensitive body returns redacted error", func() {
		secret := "/internal/path/credentials.json missing — uid=42"
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(secret))
		}))
		defer server.Close()

		fetcher := maintainerconfig.NewHTTPFetcherForTest(
			"",
			server.URL,
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		_, err := fetcher.Fetch(ctx, "bborbe", "maintainer", "master")

		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("status 500"))
		Expect(err.Error()).To(ContainSubstring("body_sha256_prefix="))
		Expect(err.Error()).To(ContainSubstring("body_bytes="))
		// CRITICAL: the raw body bytes MUST NOT leak into the error.
		Expect(err.Error()).NotTo(ContainSubstring("/internal/path"))
		Expect(err.Error()).NotTo(ContainSubstring("credentials.json"))
		Expect(err.Error()).NotTo(ContainSubstring("uid=42"))
	})

	It("oversize body rejected with cap in error", func() {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			// Write 2 MiB of data — exceeds the 1 MiB cap. Shape doesn't
			// matter; MaxBytesReader trips before JSON parse.
			big := make([]byte, 2<<20)
			_, _ = w.Write(big)
		}))
		defer server.Close()

		fetcher := maintainerconfig.NewHTTPFetcherForTest(
			"",
			server.URL,
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		data, err := fetcher.Fetch(ctx, "bborbe", "maintainer", "master")

		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("read body"))
		Expect(err.Error()).To(ContainSubstring("cap="))
		Expect(data).To(BeNil())
	})

	It("empty owner rejected with descriptive error", func() {
		server := httptest.NewServer(
			http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}),
		)
		defer server.Close()

		fetcher := maintainerconfig.NewHTTPFetcherForTest(
			"",
			server.URL,
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		_, err := fetcher.Fetch(ctx, "", "maintainer", "master")
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("owner empty"))
	})

	It("empty repo rejected with descriptive error", func() {
		server := httptest.NewServer(
			http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}),
		)
		defer server.Close()

		fetcher := maintainerconfig.NewHTTPFetcherForTest(
			"",
			server.URL,
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		_, err := fetcher.Fetch(ctx, "bborbe", "", "master")
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("repo empty"))
	})

	It("empty ref rejected with descriptive error", func() {
		server := httptest.NewServer(
			http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}),
		)
		defer server.Close()

		fetcher := maintainerconfig.NewHTTPFetcherForTest(
			"",
			server.URL,
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		_, err := fetcher.Fetch(ctx, "bborbe", "maintainer", "")
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("ref empty"))
	})

	It("fetch bytes parse cleanly via the lib parser (round-trip test)", func() {
		yamlBytes := []byte("release:\n  changelogRewrite: true\n")
		encoded := base64.StdEncoding.EncodeToString(yamlBytes)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{
				"encoding": "base64",
				"content":  encoded,
			})
		}))
		defer server.Close()

		fetcher := maintainerconfig.NewHTTPFetcherForTest(
			"",
			server.URL,
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		data, err := fetcher.Fetch(ctx, "bborbe", "maintainer", "master")
		Expect(err).NotTo(HaveOccurred())

		cfg, err := maintainerconfig.Parse(ctx, data)
		Expect(err).NotTo(HaveOccurred())
		Expect(cfg.Release.ChangelogRewrite).To(BeTrue())
	})

	It("release.allowFork parses under the strict parser (fork opt-in regression)", func() {
		// Regression guard. maintainerconfig.Parse aliases the lib's
		// ParseStrict (KnownFields(true)), so any field the pinned lib does
		// not know fails the whole config. When github-release-watcher
		// v0.3.1 introduced release.allowFork, this agent still pinned
		// maintainer v0.45.0 and rejected every opted-in fork's config with
		// "field allowFork not found in type maintainerconfig.ReleaseConfig",
		// failing the release task into human_review. Requires maintainer
		// >= v0.48.0.
		yamlBytes := []byte("release:\n  autoRelease: true\n  allowFork: true\n")
		encoded := base64.StdEncoding.EncodeToString(yamlBytes)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{
				"encoding": "base64",
				"content":  encoded,
			})
		}))
		defer server.Close()

		fetcher := maintainerconfig.NewHTTPFetcherForTest(
			"",
			server.URL,
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		data, err := fetcher.Fetch(ctx, "bborbe", "tts-mcp", "master")
		Expect(err).NotTo(HaveOccurred())

		cfg, err := maintainerconfig.Parse(ctx, data)
		Expect(err).NotTo(HaveOccurred())
		Expect(cfg.Release.AutoRelease).To(BeTrue())
		Expect(cfg.Release.AllowFork).To(BeTrue())
	})

	It("an unknown top-level namespace no longer fails the whole config", func() {
		// Same failure class as the allowFork regression above, second
		// occurrence. On 2026-08-16 `goUpdate:` was added to two repos'
		// .maintainer.yaml; this agent's pinned lib predated the namespace,
		// ParseStrict rejected the document with "field goUpdate not found",
		// planning failed with error_category=invalid_config, and the task's
		// assignee was cleared — so the release never tagged and never
		// retried. bborbe/github-update-go-watcher and bborbe/go-skeleton both
		// stopped releasing silently.
		//
		// The allowFork fix was another pin bump, which only moved the next
		// occurrence forward. maintainer v0.49.0 removes the class: ParseStrict
		// ignores namespaces it does not know, while still rejecting typos
		// INSIDE a namespace it owns. `futureBot:` below is deliberately a
		// namespace no released maintainer declares — this must keep passing
		// as new bots are added, without another bump here.
		yamlBytes := []byte(
			"release:\n  autoRelease: true\ngoUpdate:\n  autoUpdate: true\nfutureBot:\n  enabled: true\n",
		)
		encoded := base64.StdEncoding.EncodeToString(yamlBytes)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{
				"encoding": "base64",
				"content":  encoded,
			})
		}))
		defer server.Close()

		fetcher := maintainerconfig.NewHTTPFetcherForTest(
			"",
			server.URL,
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		data, err := fetcher.Fetch(ctx, "bborbe", "github-update-go-watcher", "master")
		Expect(err).NotTo(HaveOccurred())

		cfg, err := maintainerconfig.Parse(ctx, data)
		Expect(err).NotTo(HaveOccurred())
		Expect(cfg.Release.AutoRelease).To(BeTrue())
	})

	It("authorization header forwarded when token is set", func() {
		var capturedAuth string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			capturedAuth = r.Header.Get("Authorization")
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{
				"encoding": "base64",
				"content": base64.StdEncoding.EncodeToString(
					[]byte("release:\n  autoRelease: true\n"),
				),
			})
		}))
		defer server.Close()

		fetcher := maintainerconfig.NewHTTPFetcherForTest(
			"test-token",
			server.URL,
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		_, err := fetcher.Fetch(ctx, "bborbe", "maintainer", "master")
		Expect(err).NotTo(HaveOccurred())
		Expect(capturedAuth).To(Equal("Bearer test-token"))
	})

	It("malformed JSON returns wrapped error", func() {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("not-json"))
		}))
		defer server.Close()

		fetcher := maintainerconfig.NewHTTPFetcherForTest(
			"",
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

		fetcher := maintainerconfig.NewHTTPFetcherForTest(
			"",
			server.URL,
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		_, err := fetcher.Fetch(ctx, "bborbe", "maintainer", "master")
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring(`unsupported encoding "utf-8"`))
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

		fetcher := maintainerconfig.NewHTTPFetcherForTest(
			"",
			server.URL,
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		_, err := fetcher.Fetch(ctx, "bborbe", "maintainer", "master")
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("base64 decode"))
	})

	It("empty 200 OK body with no encoding field rejected", func() {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		}))
		defer server.Close()

		fetcher := maintainerconfig.NewHTTPFetcherForTest(
			"",
			server.URL,
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		_, err := fetcher.Fetch(ctx, "bborbe", "maintainer", "master")
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring(`unsupported encoding ""`))
	})

	It("retries a 429 and succeeds on the second attempt", func() {
		yamlBytes := []byte("release:\n  changelogRewrite: true\n")
		encoded := base64.StdEncoding.EncodeToString(yamlBytes)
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
				"content":  encoded,
			})
		}))
		defer server.Close()

		fetcher := maintainerconfig.NewHTTPFetcherForTest(
			"",
			server.URL,
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		data, err := fetcher.Fetch(ctx, "bborbe", "maintainer", "master")

		Expect(err).NotTo(HaveOccurred())
		Expect(data).To(Equal(yamlBytes))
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

		fetcher := maintainerconfig.NewHTTPFetcherForTest(
			"",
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

	It(
		"bounds the total retry sleep so a repeated four-second wait does not exhaust the deadline",
		func() {
			requestCount := 0
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					requestCount++
					w.Header().Set("Retry-After", "4")
					w.WriteHeader(http.StatusTooManyRequests)
				}),
			)
			defer server.Close()

			fetcher := maintainerconfig.NewHTTPFetcherForTest(
				"",
				server.URL,
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			started := time.Now()
			_, err := fetcher.Fetch(ctx, "bborbe", "maintainer", "master")
			elapsed := time.Since(started)

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("status 429"))
			Expect(err.Error()).NotTo(ContainSubstring("context deadline exceeded"))
			Expect(requestCount).To(Equal(1))
			Expect(elapsed).To(BeNumerically("<", 5*time.Second))
		},
	)

	It("does not retry a plain 403", func() {
		requestCount := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requestCount++
			w.WriteHeader(http.StatusForbidden)
		}))
		defer server.Close()

		fetcher := maintainerconfig.NewHTTPFetcherForTest(
			"",
			server.URL,
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		_, err := fetcher.Fetch(ctx, "bborbe", "maintainer", "master")

		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("status 403"))
		Expect(requestCount).To(Equal(1))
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

		Expect(maintainerconfig.APIBaseFromEnv()).To(Equal("https://api.github.com"))

		reached := false
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			reached = true
		}))
		defer server.Close()

		fetcher := maintainerconfig.NewHTTPFetcher(
			"",
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		reqCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		defer cancel()
		_, _ = fetcher.Fetch(reqCtx, "bborbe", "maintainer", "master")

		Expect(reached).To(BeFalse())
	})

	It("production constructor honours GITHUB_API_BASE_URL", func() {
		yamlBytes := []byte("release:\n  changelogRewrite: true\n")
		encoded := base64.StdEncoding.EncodeToString(yamlBytes)
		reached := false
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			reached = true
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{
				"encoding": "base64",
				"content":  encoded,
			})
		}))
		defer server.Close()

		GinkgoT().Setenv("GITHUB_API_BASE_URL", server.URL)

		fetcher := maintainerconfig.NewHTTPFetcher(
			"test-token",
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		data, err := fetcher.Fetch(ctx, "bborbe", "maintainer", "master")

		Expect(err).NotTo(HaveOccurred())
		Expect(data).To(Equal(yamlBytes))
		Expect(reached).To(BeTrue())
	})
})

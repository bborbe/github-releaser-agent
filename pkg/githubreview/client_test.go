// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package githubreview_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"time"

	"github.com/bborbe/github-releaser-agent/pkg/githubapimetrics"
	"github.com/bborbe/github-releaser-agent/pkg/githubreview"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/prometheus/client_golang/prometheus"
)

var _ = Describe("httpClient", func() {
	ctx := context.Background()

	Describe("TagExists", func() {
		It("returns tag SHA on 200", func() {
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(map[string]interface{}{
						"ref": "refs/tags/v1.0.0",
						"object": map[string]string{
							"sha":  "abc123def456",
							"type": "commit",
						},
					})
				}),
			)
			defer server.Close()

			client := githubreview.NewHTTPClientForTest(
				"test-token",
				server.URL,
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			sha, err := client.TagExists(ctx, "bborbe", "maintainer", "v1.0.0")

			Expect(err).NotTo(HaveOccurred())
			Expect(sha).To(Equal("abc123def456"))
		})

		It("returns ErrTagNotFound on 404", func() {
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(http.StatusNotFound)
					_ = json.NewEncoder(w).Encode(map[string]string{"message": "Not Found"})
				}),
			)
			defer server.Close()

			client := githubreview.NewHTTPClientForTest(
				"test-token",
				server.URL,
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			_, err := client.TagExists(ctx, "bborbe", "maintainer", "v99.0.0")

			Expect(err).To(HaveOccurred())
			Expect(errors.Is(err, githubreview.ErrTagNotFound)).To(BeTrue())
		})

		It("returns wrapped error on 5xx", func() {
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(http.StatusServiceUnavailable)
				}),
			)
			defer server.Close()

			client := githubreview.NewHTTPClientForTest(
				"test-token",
				server.URL,
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			_, err := client.TagExists(ctx, "bborbe", "maintainer", "v1.0.0")

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("TagExists"))
			Expect(err.Error()).To(ContainSubstring("status 503"))
		})

		It("rejects empty owner", func() {
			client := githubreview.NewHTTPClientForTest(
				"test-token",
				"https://api.github.com",
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			_, err := client.TagExists(ctx, "", "maintainer", "v1.0.0")

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("TagExists"))
			Expect(err.Error()).To(ContainSubstring("owner/repo/tag must be non-empty"))
		})

		It("rejects empty repo", func() {
			client := githubreview.NewHTTPClientForTest(
				"test-token",
				"https://api.github.com",
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			_, err := client.TagExists(ctx, "bborbe", "", "v1.0.0")

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("TagExists"))
			Expect(err.Error()).To(ContainSubstring("owner/repo/tag must be non-empty"))
		})

		It("rejects empty tag", func() {
			client := githubreview.NewHTTPClientForTest(
				"test-token",
				"https://api.github.com",
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			_, err := client.TagExists(ctx, "bborbe", "maintainer", "")

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("TagExists"))
			Expect(err.Error()).To(ContainSubstring("owner/repo/tag must be non-empty"))
		})

		It("sets Authorization header", func() {
			var capturedAuth string
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					capturedAuth = r.Header.Get("Authorization")
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(map[string]interface{}{
						"ref": "refs/tags/v1.0.0",
						"object": map[string]string{
							"sha":  "abc123",
							"type": "commit",
						},
					})
				}),
			)
			defer server.Close()

			client := githubreview.NewHTTPClientForTest(
				"my-secret-token",
				server.URL,
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			_, err := client.TagExists(ctx, "bborbe", "maintainer", "v1.0.0")

			Expect(err).NotTo(HaveOccurred())
			Expect(capturedAuth).To(Equal("Bearer my-secret-token"))
		})

		It("sets Accept and X-GitHub-Api-Version headers", func() {
			var capturedAccept, capturedVersion string
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					capturedAccept = r.Header.Get("Accept")
					capturedVersion = r.Header.Get("X-GitHub-Api-Version")
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(map[string]interface{}{
						"ref": "refs/tags/v1.0.0",
						"object": map[string]string{
							"sha":  "abc123",
							"type": "commit",
						},
					})
				}),
			)
			defer server.Close()

			client := githubreview.NewHTTPClientForTest(
				"test-token",
				server.URL,
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			_, err := client.TagExists(ctx, "bborbe", "maintainer", "v1.0.0")

			Expect(err).NotTo(HaveOccurred())
			Expect(capturedAccept).To(Equal("application/vnd.github+json"))
			Expect(capturedVersion).To(Equal("2022-11-28"))
		})

		It("returns error on malformed JSON", func() {
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte("not-json"))
				}),
			)
			defer server.Close()

			client := githubreview.NewHTTPClientForTest(
				"test-token",
				server.URL,
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			_, err := client.TagExists(ctx, "bborbe", "maintainer", "v1.0.0")

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("TagExists"))
			Expect(err.Error()).To(ContainSubstring("decode json"))
		})

		It("retries a 429 and succeeds on the second attempt", func() {
			requestCount := 0
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					requestCount++
					if requestCount == 1 {
						w.Header().Set("Retry-After", "1")
						w.WriteHeader(http.StatusTooManyRequests)
						return
					}
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(map[string]interface{}{
						"object": map[string]string{
							"sha": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
						},
					})
				}),
			)
			defer server.Close()

			client := githubreview.NewHTTPClientForTest(
				"test-token",
				server.URL,
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			sha, err := client.TagExists(ctx, "bborbe", "maintainer", "v1.0.0")

			Expect(err).NotTo(HaveOccurred())
			Expect(sha).To(Equal("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"))
			Expect(requestCount).To(Equal(2))
		})

		It("defers a 429 whose Retry-After exceeds the max wait", func() {
			requestCount := 0
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					requestCount++
					w.Header().Set("Retry-After", "60")
					w.WriteHeader(http.StatusTooManyRequests)
				}),
			)
			defer server.Close()

			client := githubreview.NewHTTPClientForTest(
				"test-token",
				server.URL,
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			started := time.Now()
			_, err := client.TagExists(ctx, "bborbe", "maintainer", "v1.0.0")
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

				client := githubreview.NewHTTPClientForTest(
					"test-token",
					server.URL,
					githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
				)
				started := time.Now()
				_, err := client.TagExists(ctx, "bborbe", "maintainer", "v1.0.0")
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
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					requestCount++
					w.WriteHeader(http.StatusForbidden)
				}),
			)
			defer server.Close()

			client := githubreview.NewHTTPClientForTest(
				"test-token",
				server.URL,
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			_, err := client.TagExists(ctx, "bborbe", "maintainer", "v1.0.0")

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("status 403"))
			Expect(requestCount).To(Equal(1))
		})
	})

	Describe("ResolveTagCommit", func() {
		It("returns commit SHA for lightweight tag (type=commit)", func() {
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(map[string]interface{}{
						"sha": "tag-sha-123",
						"object": map[string]string{
							"sha":  "commit-sha-456",
							"type": "commit",
						},
					})
				}),
			)
			defer server.Close()

			client := githubreview.NewHTTPClientForTest(
				"test-token",
				server.URL,
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			sha, err := client.ResolveTagCommit(ctx, "bborbe", "maintainer", "tag-sha-123")

			Expect(err).NotTo(HaveOccurred())
			Expect(sha).To(Equal("commit-sha-456"))
		})

		It("returns error for chained annotated tag (type=tag, tag-of-tag)", func() {
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(map[string]interface{}{
						"sha": "tag-sha-123",
						"object": map[string]string{
							"sha":  "wrapped-tag-sha-789",
							"type": "tag",
						},
					})
				}),
			)
			defer server.Close()

			client := githubreview.NewHTTPClientForTest(
				"test-token",
				server.URL,
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			sha, err := client.ResolveTagCommit(ctx, "bborbe", "maintainer", "tag-sha-123")

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("chained annotated tag"))
			Expect(err.Error()).To(ContainSubstring("tag-sha-123"))
			Expect(sha).To(BeEmpty())
		})

		It("returns error for unknown type", func() {
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(map[string]interface{}{
						"sha": "tag-sha-123",
						"object": map[string]string{
							"sha":  "some-sha",
							"type": "blob",
						},
					})
				}),
			)
			defer server.Close()

			client := githubreview.NewHTTPClientForTest(
				"test-token",
				server.URL,
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			_, err := client.ResolveTagCommit(ctx, "bborbe", "maintainer", "tag-sha-123")

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("ResolveTagCommit"))
			Expect(err.Error()).To(ContainSubstring("unknown tag object type"))
		})

		It("returns wrapped error on 5xx", func() {
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(http.StatusServiceUnavailable)
				}),
			)
			defer server.Close()

			client := githubreview.NewHTTPClientForTest(
				"test-token",
				server.URL,
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			_, err := client.ResolveTagCommit(ctx, "bborbe", "maintainer", "tag-sha-123")

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("ResolveTagCommit"))
			Expect(err.Error()).To(ContainSubstring("status 503"))
		})

		It("rejects empty owner", func() {
			client := githubreview.NewHTTPClientForTest(
				"test-token",
				"https://api.github.com",
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			_, err := client.ResolveTagCommit(ctx, "", "maintainer", "tag-sha-123")

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("ResolveTagCommit"))
			Expect(err.Error()).To(ContainSubstring("owner/repo/tagSHA must be non-empty"))
		})

		It("rejects empty repo", func() {
			client := githubreview.NewHTTPClientForTest(
				"test-token",
				"https://api.github.com",
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			_, err := client.ResolveTagCommit(ctx, "bborbe", "", "tag-sha-123")

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("ResolveTagCommit"))
			Expect(err.Error()).To(ContainSubstring("owner/repo/tagSHA must be non-empty"))
		})

		It("rejects empty tagSHA", func() {
			client := githubreview.NewHTTPClientForTest(
				"test-token",
				"https://api.github.com",
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			_, err := client.ResolveTagCommit(ctx, "bborbe", "maintainer", "")

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("ResolveTagCommit"))
			Expect(err.Error()).To(ContainSubstring("owner/repo/tagSHA must be non-empty"))
		})

		It("returns error on malformed JSON", func() {
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte("not-json"))
				}),
			)
			defer server.Close()

			client := githubreview.NewHTTPClientForTest(
				"test-token",
				server.URL,
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			_, err := client.ResolveTagCommit(ctx, "bborbe", "maintainer", "tag-sha-123")

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("ResolveTagCommit"))
			Expect(err.Error()).To(ContainSubstring("decode json"))
		})
	})

	Describe("FetchChangelog", func() {
		It("returns decoded base64 content", func() {
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(map[string]string{
						"encoding": "base64",
						"content":  "IyMgVW5yZWxlYXNlZAo=",
					})
				}),
			)
			defer server.Close()

			client := githubreview.NewHTTPClientForTest(
				"test-token",
				server.URL,
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			data, err := client.FetchChangelog(ctx, "bborbe", "maintainer")

			Expect(err).NotTo(HaveOccurred())
			Expect(data).To(Equal([]byte("## Unreleased\n")))
		})

		It("strips newlines from base64 content", func() {
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(map[string]string{
						"encoding": "base64",
						"content":  "IyMgVW5y\nZWxlYXNlZAo=",
					})
				}),
			)
			defer server.Close()

			client := githubreview.NewHTTPClientForTest(
				"test-token",
				server.URL,
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			data, err := client.FetchChangelog(ctx, "bborbe", "maintainer")

			Expect(err).NotTo(HaveOccurred())
			Expect(data).To(Equal([]byte("## Unreleased\n")))
		})

		It("returns error for non-base64 encoding", func() {
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(map[string]string{
						"encoding": "utf-8",
						"content":  "some content",
					})
				}),
			)
			defer server.Close()

			client := githubreview.NewHTTPClientForTest(
				"test-token",
				server.URL,
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			_, err := client.FetchChangelog(ctx, "bborbe", "maintainer")

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("FetchChangelog"))
			Expect(err.Error()).To(ContainSubstring("unsupported encoding"))
		})

		It("returns error on bad base64", func() {
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(map[string]string{
						"encoding": "base64",
						"content":  "!!!not-base64!!!",
					})
				}),
			)
			defer server.Close()

			client := githubreview.NewHTTPClientForTest(
				"test-token",
				server.URL,
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			_, err := client.FetchChangelog(ctx, "bborbe", "maintainer")

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("FetchChangelog"))
			Expect(err.Error()).To(ContainSubstring("base64 decode"))
		})

		It("returns wrapped error on 5xx", func() {
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(http.StatusServiceUnavailable)
				}),
			)
			defer server.Close()

			client := githubreview.NewHTTPClientForTest(
				"test-token",
				server.URL,
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			_, err := client.FetchChangelog(ctx, "bborbe", "maintainer")

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("FetchChangelog"))
			Expect(err.Error()).To(ContainSubstring("status 503"))
		})

		It("rejects empty owner", func() {
			client := githubreview.NewHTTPClientForTest(
				"test-token",
				"https://api.github.com",
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			_, err := client.FetchChangelog(ctx, "", "maintainer")

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("FetchChangelog"))
			Expect(err.Error()).To(ContainSubstring("owner/repo must be non-empty"))
		})

		It("rejects empty repo", func() {
			client := githubreview.NewHTTPClientForTest(
				"test-token",
				"https://api.github.com",
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			_, err := client.FetchChangelog(ctx, "bborbe", "")

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("FetchChangelog"))
			Expect(err.Error()).To(ContainSubstring("owner/repo must be non-empty"))
		})

		It("returns error on malformed JSON", func() {
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte("not-json"))
				}),
			)
			defer server.Close()

			client := githubreview.NewHTTPClientForTest(
				"test-token",
				server.URL,
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			_, err := client.FetchChangelog(ctx, "bborbe", "maintainer")

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("FetchChangelog"))
			Expect(err.Error()).To(ContainSubstring("decode json"))
		})

		It("does not include ?ref= in URL", func() {
			var capturedURL string
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					capturedURL = r.URL.String()
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(map[string]string{
						"encoding": "base64",
						"content":  "IyMgVW5yZWxlYXNlZAo=",
					})
				}),
			)
			defer server.Close()

			client := githubreview.NewHTTPClientForTest(
				"test-token",
				server.URL,
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			_, err := client.FetchChangelog(ctx, "bborbe", "maintainer")

			Expect(err).NotTo(HaveOccurred())
			Expect(capturedURL).ToNot(ContainSubstring("?ref="))
			Expect(capturedURL).To(ContainSubstring("/contents/CHANGELOG.md"))
		})

		It("sets Authorization header", func() {
			var capturedAuth string
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					capturedAuth = r.Header.Get("Authorization")
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(map[string]string{
						"encoding": "base64",
						"content":  "IyMgVW5yZWxlYXNlZAo=",
					})
				}),
			)
			defer server.Close()

			client := githubreview.NewHTTPClientForTest(
				"my-secret-token",
				server.URL,
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			_, err := client.FetchChangelog(ctx, "bborbe", "maintainer")

			Expect(err).NotTo(HaveOccurred())
			Expect(capturedAuth).To(Equal("Bearer my-secret-token"))
		})

		It("strips carriage returns from base64 content", func() {
			// Use raw JSON to include actual CR+LF bytes (not escape sequences)
			// since json.Encode would double-encode them.
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					// Base64 of "## Unreleased\n" is "IyMgVW5yZWxlYXNlZAo=\n"
					// We embed literal CR (0x0d) and LF (0x0a) bytes in the content.
					rawJSON := "{\"encoding\":\"base64\",\"content\":\"IyMgVW5yZWxlYXNlZAo=\\r\\n\"}"
					_, _ = w.Write([]byte(rawJSON))
				}),
			)
			defer server.Close()

			client := githubreview.NewHTTPClientForTest(
				"test-token",
				server.URL,
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			data, err := client.FetchChangelog(ctx, "bborbe", "maintainer")

			Expect(err).NotTo(HaveOccurred())
			Expect(data).To(Equal([]byte("## Unreleased\n")))
		})
	})

	Describe("Error message sanitization", func() {
		It("bearer token does not appear in error messages", func() {
			// #nosec G101 -- test token, not a real credential
			token := "ghp_verylongtokenthatweshouldnotsee1234567890abcdef"
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(http.StatusInternalServerError)
				}),
			)
			defer server.Close()

			client := githubreview.NewHTTPClientForTest(
				token,
				server.URL,
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			_, err := client.TagExists(ctx, "bborbe", "maintainer", "v1.0.0")

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).ToNot(ContainSubstring(token))
			Expect(err.Error()).ToNot(ContainSubstring("ghp_"))
		})

		It("bearer token does not appear in FetchChangelog errors", func() {
			// #nosec G101 -- test token, not a real credential
			token := "ghp_verylongtokenthatweshouldnotsee1234567890abcdef"
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(http.StatusInternalServerError)
				}),
			)
			defer server.Close()

			client := githubreview.NewHTTPClientForTest(
				token,
				server.URL,
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			_, err := client.FetchChangelog(ctx, "bborbe", "maintainer")

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).ToNot(ContainSubstring(token))
			Expect(err.Error()).ToNot(ContainSubstring("ghp_"))
		})
	})

	Describe("ResolveTagCommit headers", func() {
		It("sets Authorization header", func() {
			var capturedAuth string
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					capturedAuth = r.Header.Get("Authorization")
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(map[string]interface{}{
						"sha": "tag-sha-123",
						"object": map[string]string{
							"sha":  "commit-sha-456",
							"type": "commit",
						},
					})
				}),
			)
			defer server.Close()

			client := githubreview.NewHTTPClientForTest(
				"test-token-xyz",
				server.URL,
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			_, err := client.ResolveTagCommit(ctx, "bborbe", "maintainer", "tag-sha-123")

			Expect(err).NotTo(HaveOccurred())
			Expect(capturedAuth).To(Equal("Bearer test-token-xyz"))
		})

		It("sets Accept and X-GitHub-Api-Version headers", func() {
			var capturedAccept, capturedVersion string
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					capturedAccept = r.Header.Get("Accept")
					capturedVersion = r.Header.Get("X-GitHub-Api-Version")
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(map[string]interface{}{
						"sha": "tag-sha-123",
						"object": map[string]string{
							"sha":  "commit-sha-456",
							"type": "commit",
						},
					})
				}),
			)
			defer server.Close()

			client := githubreview.NewHTTPClientForTest(
				"test-token",
				server.URL,
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			_, err := client.ResolveTagCommit(ctx, "bborbe", "maintainer", "tag-sha-123")

			Expect(err).NotTo(HaveOccurred())
			Expect(capturedAccept).To(Equal("application/vnd.github+json"))
			Expect(capturedVersion).To(Equal("2022-11-28"))
		})

		It("returns error on 404", func() {
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(http.StatusNotFound)
					_ = json.NewEncoder(w).Encode(map[string]string{"message": "Not Found"})
				}),
			)
			defer server.Close()

			client := githubreview.NewHTTPClientForTest(
				"test-token",
				server.URL,
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			_, err := client.ResolveTagCommit(ctx, "bborbe", "maintainer", "nonexistent")

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("ResolveTagCommit"))
			Expect(err.Error()).To(ContainSubstring("status 404"))
		})
	})

	Describe("FetchChangelog headers", func() {
		It("sets Authorization header", func() {
			var capturedAuth string
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					capturedAuth = r.Header.Get("Authorization")
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(map[string]string{
						"encoding": "base64",
						"content":  "IyMgVW5yZWxlYXNlZAo=",
					})
				}),
			)
			defer server.Close()

			client := githubreview.NewHTTPClientForTest(
				"test-token-abc",
				server.URL,
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			_, err := client.FetchChangelog(ctx, "bborbe", "maintainer")

			Expect(err).NotTo(HaveOccurred())
			Expect(capturedAuth).To(Equal("Bearer test-token-abc"))
		})

		It("sets Accept and X-GitHub-Api-Version headers", func() {
			var capturedAccept, capturedVersion string
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					capturedAccept = r.Header.Get("Accept")
					capturedVersion = r.Header.Get("X-GitHub-Api-Version")
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(map[string]string{
						"encoding": "base64",
						"content":  "IyMgVW5yZWxlYXNlZAo=",
					})
				}),
			)
			defer server.Close()

			client := githubreview.NewHTTPClientForTest(
				"test-token",
				server.URL,
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			_, err := client.FetchChangelog(ctx, "bborbe", "maintainer")

			Expect(err).NotTo(HaveOccurred())
			Expect(capturedAccept).To(Equal("application/vnd.github+json"))
			Expect(capturedVersion).To(Equal("2022-11-28"))
		})

		It("returns error on 404", func() {
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(http.StatusNotFound)
					_ = json.NewEncoder(w).Encode(map[string]string{"message": "Not Found"})
				}),
			)
			defer server.Close()

			client := githubreview.NewHTTPClientForTest(
				"test-token",
				server.URL,
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			_, err := client.FetchChangelog(ctx, "bborbe", "maintainer")

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("FetchChangelog"))
			Expect(err.Error()).To(ContainSubstring("status 404"))
		})
	})

	Describe("TagExists transport error", func() {
		It("returns wrapped error on transport failure", func() {
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					// Close immediately without responding
					w.WriteHeader(http.StatusOK)
				}),
			)
			server.Close()

			client := githubreview.NewHTTPClientForTest(
				"test-token",
				server.URL,
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			_, err := client.TagExists(ctx, "bborbe", "maintainer", "v1.0.0")

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("TagExists"))
			Expect(err.Error()).To(ContainSubstring("http"))
		})
	})

	Describe("CreateRelease", func() {
		It("CreateReleaseTreatsAlreadyExistsAsSuccess", func() {
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(http.StatusUnprocessableEntity)
					_, _ = w.Write([]byte(
						`{"message":"Validation Failed","errors":[{"resource":"Release",` +
							`"code":"already_exists","field":"tag_name"}]}`,
					))
				}),
			)
			defer server.Close()

			client := githubreview.NewHTTPClientForTest(
				"test-token",
				server.URL,
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			created, err := client.CreateRelease(
				ctx, "bborbe", "example", "v1.0.0", "v1.0.0", "notes",
			)

			Expect(err).NotTo(HaveOccurred())
			Expect(created).To(BeFalse())
		})

		It("CreateReleaseReturnsWrappedErrorOnOtherNon2xx", func() {
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(http.StatusInternalServerError)
				}),
			)
			defer server.Close()

			client := githubreview.NewHTTPClientForTest(
				"test-token",
				server.URL,
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			created, err := client.CreateRelease(
				ctx, "bborbe", "example", "v1.0.0", "v1.0.0", "notes",
			)

			Expect(err).To(HaveOccurred())
			Expect(created).To(BeFalse())
			Expect(errors.Is(err, githubreview.ErrReleaseRejected)).To(BeTrue())
		})

		It("CreateReleaseCreatesOn201", func() {
			var gotMethod, gotPath, gotAuth, gotAccept, gotVersion, gotContentType string
			var got createReleaseRequestForTest
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					gotMethod = r.Method
					gotPath = r.URL.Path
					gotAuth = r.Header.Get("Authorization")
					gotAccept = r.Header.Get("Accept")
					gotVersion = r.Header.Get("X-GitHub-Api-Version")
					gotContentType = r.Header.Get("Content-Type")
					_ = json.NewDecoder(r.Body).Decode(&got)
					w.WriteHeader(http.StatusCreated)
				}),
			)
			defer server.Close()

			client := githubreview.NewHTTPClientForTest(
				"my-secret-token",
				server.URL,
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			created, err := client.CreateRelease(
				ctx, "bborbe", "example", "v1.2.3", "v1.2.3", "release notes",
			)

			Expect(err).NotTo(HaveOccurred())
			Expect(created).To(BeTrue())
			Expect(gotMethod).To(Equal(http.MethodPost))
			Expect(gotPath).To(Equal("/repos/bborbe/example/releases"))
			Expect(got.TagName).To(Equal("v1.2.3"))
			Expect(got.Name).To(Equal("v1.2.3"))
			Expect(got.Body).To(Equal("release notes"))
			Expect(gotAuth).To(Equal("Bearer my-secret-token"))
			Expect(gotAccept).To(Equal("application/vnd.github+json"))
			Expect(gotVersion).To(Equal("2022-11-28"))
			Expect(gotContentType).To(Equal("application/json"))
		})

		It("CreateReleaseUnreachableWrapsSentinel", func() {
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(http.StatusOK)
				}),
			)
			server.Close()

			client := githubreview.NewHTTPClientForTest(
				"test-token",
				server.URL,
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			created, err := client.CreateRelease(
				ctx, "bborbe", "example", "v1.0.0", "v1.0.0", "notes",
			)

			Expect(err).To(HaveOccurred())
			Expect(created).To(BeFalse())
			Expect(errors.Is(err, githubreview.ErrReleaseUnreachable)).To(BeTrue())
		})

		It("CreateReleaseRejectsEmptyOwnerRepoTag", func() {
			client := githubreview.NewHTTPClientForTest(
				"test-token",
				"https://api.github.com",
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			_, err := client.CreateRelease(ctx, "", "example", "v1.0.0", "v1.0.0", "notes")

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("CreateRelease"))
			Expect(err.Error()).To(ContainSubstring("owner/repo/tag must be non-empty"))
		})

		It("CreateReleaseRejectionDoesNotLeakToken", func() {
			// #nosec G101 -- test token, not a real credential
			token := "ghp_verylongtokenthatweshouldnotsee1234567890abcdef"
			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(http.StatusInternalServerError)
				}),
			)
			defer server.Close()

			client := githubreview.NewHTTPClientForTest(
				token,
				server.URL,
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)
			_, err := client.CreateRelease(
				ctx, "bborbe", "example", "v1.0.0", "v1.0.0", "notes",
			)

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).ToNot(ContainSubstring(token))
			Expect(err.Error()).ToNot(ContainSubstring("ghp_"))
		})
	})
})

// createReleaseRequestForTest mirrors the private request struct so the test
// can decode and assert on the JSON field names.
type createReleaseRequestForTest struct {
	TagName string `json:"tag_name"`
	Name    string `json:"name"`
	Body    string `json:"body"`
}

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

		Expect(githubreview.APIBaseFromEnv()).To(Equal("https://api.github.com"))

		reached := false
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			reached = true
		}))
		defer server.Close()

		client := githubreview.NewHTTPClient(
			"",
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		reqCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		defer cancel()
		_, _ = client.TagExists(reqCtx, "bborbe", "github-releaser-agent", "v1.0.0")

		Expect(reached).To(BeFalse())
	})

	It("production constructor honours GITHUB_API_BASE_URL", func() {
		reached := false
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			reached = true
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"ref":    "refs/tags/v1.0.0",
				"object": map[string]string{"sha": "abc123", "type": "commit"},
			})
		}))
		defer server.Close()

		GinkgoT().Setenv("GITHUB_API_BASE_URL", server.URL)

		client := githubreview.NewHTTPClient(
			"test-token",
			githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
		)
		sha, err := client.TagExists(ctx, "bborbe", "github-releaser-agent", "v1.0.0")

		Expect(err).NotTo(HaveOccurred())
		Expect(sha).To(Equal("abc123"))
		Expect(reached).To(BeTrue())
	})
})

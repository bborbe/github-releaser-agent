// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package githubcommits_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"

	"github.com/bborbe/github-releaser-agent/pkg/githubapimetrics"
	"github.com/bborbe/github-releaser-agent/pkg/githubcommits"
	"github.com/bborbe/github-releaser-agent/pkg/githubtags"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/prometheus/client_golang/prometheus"
)

var _ = Describe("from-commits fixture", func() {
	It(
		"decodes the recorded compare payload through the real client and builds the section",
		func() {
			fixture, err := os.ReadFile("testdata/compare-from-commits.json")
			Expect(err).NotTo(HaveOccurred())

			server := httptest.NewServer(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write(fixture)
				}),
			)
			defer server.Close()

			GinkgoT().Setenv("GITHUB_API_BASE_URL", server.URL)
			fetcher := githubtags.NewHTTPTagsFetcher(
				"test-token",
				githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"),
			)

			got, err := fetcher.CompareCommits(
				context.Background(),
				"owner",
				"repo",
				"v1.7.7",
				"master",
			)
			Expect(err).NotTo(HaveOccurred())

			Expect(got.Status).To(Equal("ahead"))
			Expect(got.TotalCommits).To(Equal(9))
			Expect(got.BaseCommitSHA).To(Equal("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"))
			Expect(got.Commits).To(HaveLen(9))
			Expect(got.Commits[0].Message).To(Equal("chore: bump deps"))
			Expect(got.Commits[6].Message).To(ContainSubstring("Changelog: skip"))

			section := githubcommits.Build(got.Commits)

			Expect(section.Bullets).To(Equal([]string{
				"**feat** — 3333333 add beta, 8888888 add epsilon",
				"**fix** — 4444444 correct gamma",
				"**perf** — 7777777 speed up",
				"**fix** — 6666666 breaking delta",
				"**feat** — 2222222 add alpha",
			}))
			Expect(section.Dropped).To(Equal([]string{"1111111 chore: bump deps"}))
			Expect(section.Entries).To(HaveLen(6))
			Expect(githubcommits.ClassifyBump(section.Entries)).To(Equal("major"))

			joined := strings.Join(section.Bullets, "\n")
			Expect(joined).NotTo(ContainSubstring("5555555"))
			Expect(joined).NotTo(ContainSubstring("9999999"))
			Expect(joined).NotTo(ContainSubstring("1111111"))
		},
	)
})

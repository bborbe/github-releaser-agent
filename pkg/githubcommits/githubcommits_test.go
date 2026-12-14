// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package githubcommits_test

import (
	"strings"

	"github.com/bborbe/github-releaser-agent/pkg/githubcommits"
	"github.com/bborbe/github-releaser-agent/pkg/githubtags"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

const (
	shaBase   = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	shaC1     = "1111111111111111111111111111111111111111"
	shaC2     = "2222222222222222222222222222222222222222"
	shaB1     = "3333333333333333333333333333333333333333"
	shaB2     = "4444444444444444444444444444444444444444"
	shaB3     = "8888888888888888888888888888888888888888"
	shaM      = "5555555555555555555555555555555555555555"
	shaC5     = "9999999999999999999999999999999999999999"
	shaC3     = "6666666666666666666666666666666666666666"
	shaC4     = "7777777777777777777777777777777777777777"
	shaOrphan = "cccccccccccccccccccccccccccccccccccccccc"
	shaLost   = "dddddddddddddddddddddddddddddddddddddddd"
)

func commit(sha string, parents []string, message string) githubtags.CompareCommit {
	return githubtags.CompareCommit{SHA: sha, Parents: parents, Message: message}
}

// graph returns the nine-commit first-parent graph from the prompt. The base
// commit is referenced as C1's parent but is not part of the range slice,
// matching GitHub's compare output which omits the base.
func graph() []githubtags.CompareCommit {
	return []githubtags.CompareCommit{
		commit(shaC1, []string{shaBase}, "chore: bump deps"),
		commit(shaC2, []string{shaC1}, "feat: add alpha"),
		commit(shaB1, []string{shaC2}, "feat(ui): add beta"),
		commit(shaB2, []string{shaB1}, "fix: correct gamma"),
		commit(shaB3, []string{shaB2}, "feat: add epsilon"),
		commit(shaM, []string{shaC2, shaB3}, "Merge pull request #12 from x/y"),
		commit(shaC5, []string{shaM}, "fix: skipped thing\n\nChangelog: skip"),
		commit(shaC3, []string{shaC5}, "fix!: breaking delta"),
		commit(shaC4, []string{shaC3}, "perf: speed up"),
	}
}

var _ = Describe("ParseSubject", func() {
	type testCase struct {
		subject  string
		ok       bool
		typ      string
		scope    string
		breaking bool
		rendered string
	}

	DescribeTable("parses conventional commit subjects",
		func(tc testCase) {
			entry, ok := githubcommits.ParseSubject(tc.subject)
			Expect(ok).To(Equal(tc.ok))
			if !tc.ok {
				return
			}
			Expect(entry.Type).To(Equal(tc.typ))
			Expect(entry.Scope).To(Equal(tc.scope))
			Expect(entry.Breaking).To(Equal(tc.breaking))
			Expect(entry.Subject).To(Equal(tc.rendered))
			Expect(entry.SHA).To(BeEmpty())
		},
		Entry("scoped feat", testCase{
			subject: "feat(scope): x", ok: true, typ: "feat", scope: "scope", rendered: "x",
		}),
		Entry("breaking fix", testCase{
			subject: "fix!: y", ok: true, typ: "fix", breaking: true, rendered: "y",
		}),
		Entry("chore is outside the set", testCase{subject: "chore: z", ok: false}),
		Entry("capitalised type rejected", testCase{subject: "Feat: z", ok: false}),
		Entry("missing space after colon rejected", testCase{subject: "feat:x", ok: false}),
		Entry("perf", testCase{
			subject: "perf: p", ok: true, typ: "perf", rendered: "p",
		}),
		Entry("revert", testCase{
			subject: "revert: r", ok: true, typ: "revert", rendered: "r",
		}),
		Entry("scoped breaking feat", testCase{
			subject: "feat(scope)!: z", ok: true, typ: "feat", scope: "scope",
			breaking: true, rendered: "z",
		}),
	)
})

var _ = Describe("HasSkipTrailer", func() {
	DescribeTable("detects the skip trailer",
		func(message string, expected bool) {
			Expect(githubcommits.HasSkipTrailer(message)).To(Equal(expected))
		},
		Entry("single value", "fix: x\n\nChangelog: skip", true),
		Entry("comma list", "fix: x\n\nChangelog: docs, skip", true),
		Entry("uppercase value", "fix: x\n\nChangelog: SKIP", true),
		Entry("lowercase key", "fix: x\n\nchangelog: skip", true),
		Entry("newline-separated value", "fix: x\n\nChangelog:\nskip", true),
		Entry("body line is not a trailer", "fix: x\n\nskip", false),
		Entry("non-skip value", "fix: x\n\nChangelog: docs", false),
		Entry("prefix value is not exact", "fix: x\n\nChangelog: skipping", false),
		Entry("other trailer after", "fix: x\n\nChangelog: docs\nReviewed-by: y", false),
	)
})

var _ = Describe("ClassifyBump", func() {
	DescribeTable(
		"maps admitted entries to a bump kind",
		func(entries []githubcommits.Entry, expected string) {
			Expect(githubcommits.ClassifyBump(entries)).To(Equal(expected))
		},
		Entry("feat → minor", []githubcommits.Entry{{Type: "feat"}}, "minor"),
		Entry("fix → patch", []githubcommits.Entry{{Type: "fix"}}, "patch"),
		Entry("perf → patch", []githubcommits.Entry{{Type: "perf"}}, "patch"),
		Entry("revert → patch", []githubcommits.Entry{{Type: "revert"}}, "patch"),
		Entry(
			"breaking fix → major",
			[]githubcommits.Entry{{Type: "fix", Breaking: true}},
			"major",
		),
		Entry("breaking wins over feat",
			[]githubcommits.Entry{{Type: "feat"}, {Type: "fix", Breaking: true}}, "major"),
		Entry("feat wins over fix",
			[]githubcommits.Entry{{Type: "feat"}, {Type: "fix"}}, "minor"),
		Entry("nil → none", nil, "none"),
		Entry("empty → none", []githubcommits.Entry{}, "none"),
	)
})

var _ = Describe("Build", func() {
	It("renders the nine-commit graph", func() {
		section := githubcommits.Build(graph())

		Expect(section.Bullets).To(Equal([]string{
			"**feat** — 3333333 add beta, 8888888 add epsilon",
			"**fix** — 4444444 correct gamma",
			"**perf** — 7777777 speed up",
			"**fix** — 6666666 breaking delta",
			"**feat** — 2222222 add alpha",
		}))
		Expect(section.Dropped).To(Equal([]string{"1111111 chore: bump deps"}))
		Expect(section.Entries).To(HaveLen(6))

		joined := strings.Join(section.Bullets, "\n")
		Expect(joined).NotTo(ContainSubstring("5555555"))
		Expect(joined).NotTo(ContainSubstring("9999999"))
		Expect(joined).NotTo(ContainSubstring("1111111"))
	})

	It("renders an unreachable orphan commit last", func() {
		commits := append(
			[]githubtags.CompareCommit{commit(shaOrphan, []string{shaLost}, "feat: orphan")},
			graph()...,
		)
		section := githubcommits.Build(commits)

		Expect(section.Bullets).To(HaveLen(6))
		Expect(section.Bullets[len(section.Bullets)-1]).To(Equal("**feat** — ccccccc orphan"))
	})

	It("does not drop a skip-suppressed commit", func() {
		section := githubcommits.Build(graph())
		Expect(strings.Join(section.Bullets, "\n")).NotTo(ContainSubstring("9999999"))
		Expect(strings.Join(section.Dropped, "\n")).NotTo(ContainSubstring("9999999"))
	})

	It("sanitises control characters in the subject", func() {
		commits := []githubtags.CompareCommit{
			commit(shaC1, nil, "feat: bad\tname\x00here"),
		}
		section := githubcommits.Build(commits)
		Expect(section.Bullets).To(Equal([]string{"**feat** — 1111111 bad name here"}))
	})

	It("caps a long subject at 200 runes", func() {
		commits := []githubtags.CompareCommit{
			commit(shaC1, nil, "feat: "+strings.Repeat("x", 300)),
		}
		section := githubcommits.Build(commits)
		Expect(section.Bullets).To(HaveLen(1))
		bullet := section.Bullets[0]
		Expect(bullet).NotTo(ContainSubstring("\n"))
		Expect(bullet).NotTo(MatchRegexp(`\p{Cc}`))
		subject := strings.TrimPrefix(bullet, "**feat** — 1111111 ")
		Expect([]rune(subject)).To(HaveLen(200))
	})

	It("keeps a leading dash inside the subject, not as a list marker", func() {
		commits := []githubtags.CompareCommit{
			commit(shaC1, nil, "fix: - evil"),
		}
		section := githubcommits.Build(commits)
		Expect(section.Bullets).To(Equal([]string{"**fix** — 1111111 - evil"}))
	})

	It("returns empty non-nil slices for empty input", func() {
		section := githubcommits.Build(nil)
		Expect(section.Bullets).NotTo(BeNil())
		Expect(section.Bullets).To(BeEmpty())
		Expect(section.Dropped).NotTo(BeNil())
		Expect(section.Dropped).To(BeEmpty())
		Expect(section.Entries).To(BeEmpty())
	})
})

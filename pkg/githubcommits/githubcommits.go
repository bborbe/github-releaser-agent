// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package githubcommits is the deterministic builder behind the
// "changelog: from-commits" release flow. Given the commit range GitHub's
// compare API returns, it admits conventional commit subjects, honours the
// `Changelog:` skip trailer, buckets commits per pull request along the
// first-parent line, and renders the release-section bullets plus the list
// of dropped commits.
//
// The package is a pure function of its input: no network, no filesystem,
// no clock, no LLM. It mirrors the behaviour of the reference script
// bborbe/coding scripts/changelog-from-commits.py.
package githubcommits

import (
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/bborbe/github-releaser-agent/pkg/githubtags"
)

// maxSubjectLen caps the rendered subject in runes, so an attacker-controlled
// commit subject cannot bloat a release note.
const maxSubjectLen = 200

// entryTypes is the closed, ordered set of admitted commit types.
var entryTypes = []string{"feat", "fix", "perf", "revert"}

// subjectRE is the exact conventional-commit admission pattern. The type set
// is closed and case-sensitive; a missing space after the colon is rejected.
var subjectRE = regexp.MustCompile(`^(feat|fix|perf|revert)(\(([^)]*)\))?(!)?:\s+(.*)$`)

// trailerRE matches a single Git trailer line: a key of letters, digits and
// dashes, a colon, then the value.
var trailerRE = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9-]*):\s*(.*)$`)

// Entry is one admitted commit. SHA is filled in by Build; ParseSubject
// leaves it empty because the subject alone does not carry it.
type Entry struct {
	SHA      string
	Type     string // "feat" | "fix" | "perf" | "revert"
	Scope    string // text inside the optional parentheses, without them
	Breaking bool   // the optional "!" before the colon
	Subject  string // the captured text after ": "
}

// Section is the built release section.
type Section struct {
	Bullets []string // unprefixed, newest bucket first, type order inside a bucket
	Dropped []string // "<shorthash> <subject>", input order
	Entries []Entry  // admitted entries, bucket order, oldest-first inside a bucket
}

// ParseSubject parses a conventional-commit subject. ok is false when the
// subject is outside the closed set (feat|fix|perf|revert), including a
// missing space after the colon and a capitalised type.
func ParseSubject(subject string) (Entry, bool) {
	m := subjectRE.FindStringSubmatch(subject)
	if m == nil {
		return Entry{}, false
	}
	return Entry{
		Type:     m[1],
		Scope:    m[3],
		Breaking: m[4] == "!",
		Subject:  m[5],
	}, true
}

// HasSkipTrailer reports whether message carries a Changelog: trailer whose
// comma- or newline-separated value list contains "skip". Only the message's
// last paragraph is a trailer block; a body line containing "skip" is ignored.
func HasSkipTrailer(message string) bool {
	normalized := strings.ReplaceAll(message, "\r\n", "\n")
	paragraphs := strings.Split(normalized, "\n\n")
	lines := strings.Split(paragraphs[len(paragraphs)-1], "\n")

	for i, line := range lines {
		m := trailerRE.FindStringSubmatch(line)
		if m == nil || !strings.EqualFold(m[1], "changelog") {
			continue
		}
		values := []string{m[2]}
		for j := i + 1; j < len(lines); j++ {
			if strings.TrimSpace(lines[j]) == "" || trailerRE.MatchString(lines[j]) {
				break
			}
			values = append(values, lines[j])
		}
		for _, value := range values {
			for _, part := range strings.Split(value, ",") {
				if strings.EqualFold(strings.TrimSpace(part), "skip") {
					return true
				}
			}
		}
	}
	return false
}

// Build turns a compare range into the release section. commits must be
// ordered oldest-first, as GitHub returns them; the last element is the head.
func Build(commits []githubtags.CompareCommit) Section {
	if len(commits) == 0 {
		return Section{Bullets: []string{}, Dropped: []string{}, Entries: []Entry{}}
	}

	bySHA := make(map[string]githubtags.CompareCommit, len(commits))
	for _, c := range commits {
		bySHA[c.SHA] = c
	}

	admitted, dropped := admit(commits)
	buckets := firstParentBuckets(commits, bySHA)
	if catchAll := catchAllBucket(commits, buckets); len(catchAll) > 0 {
		buckets = append(buckets, catchAll)
	}
	bullets, entries := render(buckets, admitted)

	return Section{Bullets: bullets, Dropped: dropped, Entries: entries}
}

// admit walks the commits in input order and records every admitted entry by
// SHA. Non-merge commits whose subject is not conventional are recorded as
// dropped; skip-suppressed commits are silently omitted.
func admit(commits []githubtags.CompareCommit) (map[string]Entry, []string) {
	admitted := map[string]Entry{}
	dropped := []string{}
	for _, c := range commits {
		if len(c.Parents) >= 2 {
			continue
		}
		subjectLine := firstLine(c.Message)
		entry, ok := ParseSubject(subjectLine)
		if !ok {
			dropped = append(dropped, shortSHA(c.SHA)+" "+sanitizeSubject(subjectLine))
			continue
		}
		if HasSkipTrailer(c.Message) {
			continue
		}
		entry.SHA = c.SHA
		admitted[c.SHA] = entry
	}
	return admitted, dropped
}

// firstParentBuckets walks the first-parent line from the range head toward
// the base, emitting one bucket per merge (the PR it closes) and one per
// non-merge commit directly on the line.
func firstParentBuckets(
	commits []githubtags.CompareCommit,
	bySHA map[string]githubtags.CompareCommit,
) [][]string {
	index := make(map[string]int, len(commits))
	for i, c := range commits {
		index[c.SHA] = i
	}

	merges := [][]string{}
	directs := [][]string{}
	walked := map[string]bool{}
	current := commits[len(commits)-1].SHA
	for !walked[current] {
		c, ok := bySHA[current]
		if !ok {
			break
		}
		walked[current] = true

		if len(c.Parents) >= 2 {
			merges = append(merges, mergeMembers(c, bySHA, index))
		} else {
			directs = append(directs, []string{current})
		}

		if len(c.Parents) == 0 {
			break
		}
		current = c.Parents[0]
	}
	// The reference emits every merge bucket first (newest-first), then the
	// direct first-parent commits (newest-first). Interleaving them in walk
	// order reads differently for any history with a direct commit between
	// two merges, and the two implementations are meant to be interchangeable
	// during migration.
	buckets := make([][]string, 0, len(merges)+len(directs))
	buckets = append(buckets, merges...)
	buckets = append(buckets, directs...)
	return buckets
}

// mergeMembers returns the non-merge commits reachable from the merge's second
// parent but not from its first parent, ordered oldest-first by input index.
func mergeMembers(
	c githubtags.CompareCommit,
	bySHA map[string]githubtags.CompareCommit,
	index map[string]int,
) []string {
	second := ancestors(bySHA, c.Parents[1])
	first := ancestors(bySHA, c.Parents[0])

	members := []string{}
	for sha := range second {
		if first[sha] {
			continue
		}
		if len(bySHA[sha].Parents) >= 2 {
			continue
		}
		members = append(members, sha)
	}
	sort.Slice(members, func(i, j int) bool {
		return index[members[i]] < index[members[j]]
	})
	return members
}

// catchAllBucket returns every non-merge commit in input order that no bucket
// covers. It is a defensive net so a truncated or oddly shaped range cannot
// silently lose a commit.
func catchAllBucket(
	commits []githubtags.CompareCommit,
	buckets [][]string,
) []string {
	covered := map[string]bool{}
	for _, bucket := range buckets {
		for _, sha := range bucket {
			covered[sha] = true
		}
	}

	result := []string{}
	for _, c := range commits {
		if len(c.Parents) >= 2 || covered[c.SHA] {
			continue
		}
		result = append(result, c.SHA)
	}
	return result
}

// render turns the ordered buckets into unprefixed bullets and the admitted
// entry list.
func render(buckets [][]string, admitted map[string]Entry) ([]string, []Entry) {
	bullets := make([]string, 0, len(buckets))
	entries := []Entry{}
	for _, bucket := range buckets {
		bullets = append(bullets, bucketBullets(bucket, admitted)...)
		for _, sha := range bucket {
			if entry, ok := admitted[sha]; ok {
				entries = append(entries, entry)
			}
		}
	}
	return bullets, entries
}

// bucketBullets renders one bullet per admitted type present in the bucket.
func bucketBullets(bucket []string, admitted map[string]Entry) []string {
	bullets := []string{}
	for _, typ := range entryTypes {
		parts := []string{}
		for _, sha := range bucket {
			entry, ok := admitted[sha]
			if !ok || entry.Type != typ {
				continue
			}
			parts = append(
				parts,
				strings.TrimSpace(shortSHA(entry.SHA)+" "+sanitizeSubject(entry.Subject)),
			)
		}
		if len(parts) > 0 {
			bullets = append(bullets, "**"+typ+"** — "+strings.Join(parts, ", "))
		}
	}
	return bullets
}

// ancestors returns every SHA reachable from start through the first-parent
// map, including start when it is present. Missing SHAs (the base or a
// truncated edge) terminate that branch.
func ancestors(
	bySHA map[string]githubtags.CompareCommit,
	start string,
) map[string]bool {
	result := map[string]bool{}
	stack := []string{start}
	for len(stack) > 0 {
		sha := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if result[sha] {
			continue
		}
		c, ok := bySHA[sha]
		if !ok {
			continue
		}
		result[sha] = true
		stack = append(stack, c.Parents...)
	}
	return result
}

// ClassifyBump maps admitted entries to a bump kind. A breaking entry wins
// (major); otherwise any feat makes it minor; otherwise any admitted entry
// makes it patch; no entries is "none". "none" is not a semver.BumpVersion
// argument — callers must short-circuit it before computing a version.
func ClassifyBump(entries []Entry) string {
	if len(entries) == 0 {
		return "none"
	}
	bump := "patch"
	for _, e := range entries {
		if e.Breaking {
			return "major"
		}
		if e.Type == "feat" {
			bump = "minor"
		}
	}
	return bump
}

// shortSHA returns the first seven characters of sha, or sha when shorter.
func shortSHA(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

// firstLine returns the first line of message, with a trailing carriage
// return removed.
func firstLine(message string) string {
	line := message
	if i := strings.IndexByte(message, '\n'); i >= 0 {
		line = message[:i]
	}
	return strings.TrimSuffix(line, "\r")
}

// sanitizeSubject replaces control runes with spaces, collapses whitespace,
// and caps the result at maxSubjectLen runes. It is what keeps an
// attacker-controlled subject from injecting a heading or a second list
// marker into the rendered section.
func sanitizeSubject(s string) string {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)

	joined := strings.Join(strings.Fields(cleaned), " ")
	runes := []rune(joined)
	if len(runes) > maxSubjectLen {
		runes = runes[:maxSubjectLen]
	}
	return string(runes)
}

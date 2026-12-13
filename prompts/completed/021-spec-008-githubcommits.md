---
status: completed
spec: [008-feat-changelog-from-commits]
summary: Added pure-Go pkg/githubcommits with conventional-commit parsing, Changelog skip-trailer handling, first-parent merge bucketing, catch-all, sanitized rendering, and full Ginkgo tests at 97.1% coverage; make precommit exits 0.
execution_id: github-releaser-agent-changelog-commits-exec-021-spec-008-githubcommits
dark-factory-version: v0.201.3
created: "2026-12-13T14:05:00Z"
queued: "2026-12-13T17:41:49Z"
started: "2026-12-13T18:39:15Z"
completed: "2026-12-13T18:46:48Z"
branch: dark-factory/feat-changelog-from-commits
---

<summary>
- A new pure-Go package turns a GitHub compare range into release-section bullets.
- Only conventional commit subjects are admitted: `feat`, `fix`, `perf`, `revert`, an optional `(scope)`, an optional breaking `!`, then a colon and whitespace.
- A commit whose `Changelog:` trailer lists `skip` is deliberately left out; the word `skip` in the body does not suppress anything.
- Entries are grouped per pull request (the merge commit on the first-parent line), not per commit, so a merged PR reads as one bullet per change type.
- Bullets are ordered newest PR first, oldest commit first inside a PR, and types in `feat`, `fix`, `perf`, `revert` order.
- Commits that do not parse are recorded separately so nothing is silently lost.
- Commit subjects are sanitized and length-capped before rendering, so an attacker-controlled subject cannot inject a heading, a list marker, or a control character.
- No network, no filesystem, no LLM: the package is a deterministic function of the compare payload.
</summary>

<objective>
Create `pkg/githubcommits`, a pure-Go package that parses conventional commit subjects, reads the `Changelog:` trailer, builds first-parent merge buckets, and renders the release-section bullets and dropped list from a `[]githubtags.CompareCommit`. This is the reference behaviour of `bborbe/coding` v0.71.0 `scripts/changelog-from-commits.py`, ported to Go; the reference script is not available at runtime, so its rules are inlined below.
</objective>

<context>
Read `CLAUDE.md` for project conventions.

Read these files fully before writing code:
- `pkg/githubtags/tags.go` — `CompareCommit` is `{SHA string; Parents []string; Message string}` (added by prompt 1). `commits` is oldest-first, so the last element is the range head.
- `pkg/semver/suite_test.go` — copy this suite shape for the new package (`package <pkg>_test`, `func TestSuite(t *testing.T)`).
- `pkg/semver/semver.go` — the package-doc, error, and file-header style to mirror.
- `pkg/changelog/changelog.go` — the pure-function style and the `## ` heading helpers you must NOT depend on (this package must not import `pkg/changelog`).

Reference docs (in-container paths):
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-patterns.md`
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-testing-guide.md`
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-precommit.md` (funlen 80 lines / 50 statements, gocognit, golines 100)

## Reference rules (inlined; do not read a script at runtime)

1. **Admission regex** (exact): `^(feat|fix|perf|revert)(\([^)]*\))?(!)?:\s+(.*)$`. The set is closed. `feat(scope): x` and `fix!: y` are admitted. `chore: z`, `Feat: z`, and `feat:x` (no whitespace after the colon) are not. The captured text after `: ` is the rendered subject; the type is the regex group, never the subject text.
2. **Skip trailer**: a `Changelog:` trailer whose comma- or newline-separated, case-insensitive, trimmed value list contains exactly `skip` suppresses the commit. A body line containing the word `skip` does not. Trailers live in the commit message's last paragraph (Git trailer convention): split the message on blank lines, take the last paragraph, find a line matching `^([A-Za-z][A-Za-z0-9-]*):\s*(.*)$` whose key is `Changelog` (case-insensitive), and treat the remainder plus any immediately following non-trailer lines as the value list.
3. **Bucketing** (per PR, not per commit): walk the first-parent line from the range head (the last element of `Commits`) toward the base. Each merge commit on that line (two or more parents) is one bucket containing every commit reachable from its second parent but not from its first parent, merges excluded (`--no-merges`). Each non-merge commit directly on the first-parent line is its own bucket. Then add one defensive catch-all bucket for any non-merge commit the walk did not cover.
4. **Ordering**: buckets newest-first (the first-parent walk order), the catch-all last; inside a bucket, admitted commits oldest-first (their order in the input slice); types grouped in `feat, fix, perf, revert` order.
5. **Render**: one unprefixed bullet per (bucket, type): `**<type>** — <shorthash> <subject>[, <shorthash> <subject>…]`, where `<shorthash>` is the first 7 characters of the SHA. The leading `- ` is added by the execution step, not here.
6. **Dropped**: every non-merge commit whose subject does not match the admission regex is recorded as `<shorthash> <full subject>` in input order. A merge commit is structural, never dropped. A skip-suppressed commit is an explicit opt-out, never dropped.
</context>

<requirements>

## 1. Create the package — `pkg/githubcommits/githubcommits.go`

Start with the project license header, a package doc explaining that this is the deterministic `changelog: from-commits` builder, and these types:

```go
package githubcommits

import (
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/bborbe/github-releaser-agent/pkg/githubtags"
)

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
```

## 2. `ParseSubject`

```go
var subjectRE = regexp.MustCompile(`^(feat|fix|perf|revert)(\(([^)]*)\))?(!)?:\s+(.*)$`)

// ParseSubject parses a conventional-commit subject. ok is false when the
// subject is outside the closed set (feat|fix|perf|revert), including a
// missing space after the colon and a capitalised type.
func ParseSubject(subject string) (Entry, bool)
```

Use `FindStringSubmatch`. Group 1 is the type, group 3 the scope (empty when absent), group 4 the `!`, group 5 the rendered subject. Do not trim or lowercase the subject before matching.

## 3. `HasSkipTrailer`

```go
var trailerRE = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9-]*):\s*(.*)$`)

// HasSkipTrailer reports whether message carries a Changelog: trailer whose
// comma- or newline-separated value list contains "skip". Only the message's
// last paragraph is a trailer block; a body line containing "skip" is ignored.
func HasSkipTrailer(message string) bool
```

Implementation: normalise `\r\n` to `\n`, split on `\n\n`, take the last paragraph, iterate its lines. On a line whose `trailerRE` key equals `changelog` case-insensitively, collect `m[2]` plus every following line until a blank line or another trailer line; split each collected value on `,`, trim, and compare case-insensitively to `skip`.

## 4. `Build`

```go
// Build turns a compare range into the release section. commits must be
// ordered oldest-first, as GitHub returns them; the last element is the head.
func Build(commits []githubtags.CompareCommit) Section
```

Implement in small unexported helpers so `Build` stays within the funlen/gocognit budgets. Required behaviour, in order:

1. **Admission pass.** Iterate `commits` in input order. Skip merges (`len(c.Parents) >= 2`). For a non-merge commit, take the first line of `Message` (split on `\n`, trim a trailing `\r`). If `ParseSubject` fails, append `shortSHA(c.SHA) + " " + sanitizeSubject(subjectLine)` to `Dropped` and continue. If `HasSkipTrailer(c.Message)` is true, continue without dropping. Otherwise set `entry.SHA = c.SHA` and store it in `admittedBySHA[c.SHA]`.
2. **Buckets.** If `commits` is empty return `Section{Bullets: []string{}, Dropped: []string{}, Entries: []Entry{}}`. Build a `map[string]githubtags.CompareCommit` by SHA. Start at `head := commits[len(commits)-1].SHA`. Walk first-parent:
   - If the current commit is missing from the map (the base or a truncated edge), stop.
   - If it has two or more parents: members are all SHAs reachable from `Parents[1]` in the map, minus all SHAs reachable from `Parents[0]`; keep only non-merge commits; sort members by their index in `commits` (oldest-first). Append that bucket, mark every member and the merge itself covered.
   - Otherwise append a one-element bucket and mark it covered.
   - Move to `Parents[0]`.
   - Guard against cycles with a covered/visited set.
3. **Catch-all.** One bucket of every non-merge commit in `commits` that is not covered, in input order; append it only when non-empty.
4. **Render.** For each bucket in order, for each type in `[]string{"feat", "fix", "perf", "revert"}`, collect the admitted entries of that type in bucket order and append `"**"+type+"** — "+strings.Join(parts, ", ")` where each part is `shortSHA(e.SHA)+" "+sanitizeSubject(e.Subject)` trimmed of surrounding space. Append every admitted entry, in bucket order, to `Entries`.
5. `Bullets` and `Dropped` are non-nil empty slices when there is nothing to report, so callers and tests can distinguish "empty" from "not built" without nil checks.

Helpers to define (names are suggestions; keep them unexported and single-purpose):

```go
func shortSHA(sha string) string // first 7 chars, or sha when shorter
func sanitizeSubject(s string) string
func firstLine(message string) string
func ancestors(bySHA map[string]githubtags.CompareCommit, start string) map[string]bool
```

## 5. Sanitization (security)

`sanitizeSubject` must:
- replace every `unicode.IsControl` rune with a space,
- collapse runs of whitespace with `strings.Fields` + `Join`,
- cap the result at 200 runes (`const maxSubjectLen = 200`), rune-safe.

The fixed rendering wrapper (`- **<type>** — `) is what prevents a subject from changing the entry type. Removing control characters and newlines is what prevents a subject from injecting a heading (`## `) or a second list marker; a `## ` that remains mid-line is not a heading.

## 6. Tests — `pkg/githubcommits/suite_test.go` and `pkg/githubcommits/githubcommits_test.go`

Create the suite exactly like `pkg/semver/suite_test.go` (`package githubcommits_test`, `func TestSuite`, `RunSpecs(t, "Githubcommits Suite", ...)`). Write tests in `package githubcommits_test`.

a. **`ParseSubject` table** (AC2 evidence) with exactly these five subjects and outcomes:
   - `"feat(scope): x"` → ok, Type `feat`, Scope `scope`, Breaking false, Subject `x`
   - `"fix!: y"` → ok, Type `fix`, Breaking true, Subject `y`
   - `"chore: z"` → not ok
   - `"Feat: z"` → not ok
   - `"feat:x"` → not ok (no whitespace after the colon)
   Add `"perf: p"` → ok, `"revert: r"` → ok, and `"feat(scope)!: z"` → ok + breaking.

b. **`HasSkipTrailer` table** (AC3 evidence):
   - `"fix: x\n\nChangelog: skip"` → true
   - `"fix: x\n\nChangelog: docs, skip"` → true
   - `"fix: x\n\nChangelog: SKIP"` → true (case-insensitive)
   - `"fix: x\n\nchangelog: skip"` → true (key case-insensitive)
   - `"fix: x\n\nChangelog:\nskip"` → true (newline-separated value)
   - `"fix: x\n\nskip"` → false (body line, not a trailer)
   - `"fix: x\n\nChangelog: docs"` → false
   - `"fix: x\n\nChangelog: skipping"` → false (not the exact value)
   - `"fix: x\n\nChangelog: docs\nReviewed-by: y"` → false

c. **`Build` on the nine-commit graph.** Build a `[]githubtags.CompareCommit` with these full 40-character SHAs, in this input order (oldest first):

```
base  aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
C1    1111111111111111111111111111111111111111  parents [base]                message "chore: bump deps"
C2    2222222222222222222222222222222222222222  parents [C1]                  message "feat: add alpha"
B1    3333333333333333333333333333333333333333  parents [C2]                  message "feat(ui): add beta"
B2    4444444444444444444444444444444444444444  parents [B1]                  message "fix: correct gamma"
B3    8888888888888888888888888888888888888888  parents [B2]                  message "feat: add epsilon"
M     5555555555555555555555555555555555555555  parents [C2, B3]              message "Merge pull request #12 from x/y"
C5    9999999999999999999999999999999999999999  parents [M]                   message "fix: skipped thing\n\nChangelog: skip"
C3    6666666666666666666666666666666666666666  parents [C5]                  message "fix!: breaking delta"
C4    7777777777777777777777777777777777777777  parents [C3]                  message "perf: speed up"
```

Assert `Build(commits).Bullets` equals exactly, in order:

```go
[]string{
	"**perf** — 7777777 speed up",
	"**fix** — 6666666 breaking delta",
	"**feat** — 3333333 add beta, 8888888 add epsilon",
	"**fix** — 4444444 correct gamma",
	"**feat** — 2222222 add alpha",
}
```

Assert `Dropped` equals `[]string{"1111111 chore: bump deps"}`, `len(Entries) == 6`, and the merge (`5555555`), the skip (`9999999`) and the chore (`1111111`) appear in no bullet. This test is the AC4 evidence: bucket newest-first, oldest-first inside a bucket, type order, and one bullet per (bucket, type).

d. **Catch-all.** Prepend an orphan `feat: orphan` commit whose parent SHA is not in the slice (and which is not reachable from the head). Assert it renders as the last bullet (`"**feat** — <short> orphan"`) — the defensive catch-all must not lose it. Keep the head (C4) last.

e. **Skip does not drop.** Assert the skip commit (`9999999`) is absent from both `Bullets` and `Dropped`.

f. **Sanitization.** A commit with a subject containing a tab/control character and a 300-character subject: the rendered bullet contains no control character, is a single line, and its subject part is at most 200 runes. A subject `- evil` renders as `<short> - evil` after the fixed `**type** — ` wrapper, not as a second list marker.

g. **Empty input** returns a `Section` with empty (non-nil) `Bullets` and `Dropped` and no entries.

</requirements>

<constraints>
- Pure package: no network, no filesystem, no clock, no LLM, no `pkg/changelog` import.
- The admission set is closed and case-sensitive; do not add types, do not accept a missing space after the colon.
- Merges are bucket boundaries, never entries and never dropped. Skip-suppressed commits are neither entries nor dropped.
- `Bullets` are unprefixed; exactly one `- ` is added by the execution step (prompt 5).
- Errors: this package returns values, not errors; if a helper needs to fail it must not exist. Use `github.com/bborbe/errors` only if an error is genuinely required (it is not expected here).
- New files carry the project license header.
- Do NOT touch `CHANGELOG.md` or `docs/` — prompt 6 owns them.
- Do NOT modify `pkg/githubtags` or `pkg/changelog`.
- Do NOT commit — dark-factory handles git.
</constraints>

<verification>
Run from the repo root:

```
make test
go test ./pkg/githubcommits/... -args -ginkgo.v
go test -coverprofile=/tmp/cover.out ./pkg/githubcommits/... && go tool cover -func=/tmp/cover.out | tail -20
make ensure format generate test addlicense lint vet
```

Every package's sole test entry is `func TestSuite`; use `-ginkgo.focus` rather than `-run`. Paste the `-ginkgo.v` output, the coverage summary (new code must be at least 80% statement coverage), and the final exit code of the last command. The network-dependent checks (`trivy`, `vulncheck`, `osv-scanner`) are not runnable in this container — they are verified on the host after merge. The command above must exit 0.
</verification>

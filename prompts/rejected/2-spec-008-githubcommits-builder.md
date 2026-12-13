---
status: rejected
originalStatus: draft
spec: [008-feat-changelog-from-commits]
created: "2026-12-13T18:50:00Z"
branch: dark-factory/bug-ai-review-infra-error-vs-content-failure
rejected: "2026-12-13T18:30:49Z"
rejectedReason: duplicate generation; superseded by the audited 020-025 set
---

# Build the deterministic commit-to-changelog builder in a new `pkg/githubcommits`

<summary>
- A new pure package turns a commit range into changelog bullets, dropped entries, and a bump verdict.
- Only conventional subjects (feat, fix, perf, revert, with optional scope and optional breaking `!`) become entries.
- A `Changelog: skip` trailer suppresses a commit; the word "skip" in an ordinary body line does not.
- Commits are bucketed per pull request, not per commit: each merge on the first-parent line is one bucket.
- Inside a bucket, commits are grouped by type and rendered as one bullet per type.
- Subjects are sanitized so a commit cannot inject a heading or a second list item.
- The bump verdict follows breaking→major, feat→minor, otherwise patch, zero admitted→none.
- Non-conventional, non-merge commits are surfaced as dropped, never silently lost.
- No I/O, no LLM, no context; the package is a deterministic leaf library.
</summary>

<objective>
Create `pkg/githubcommits` as a pure, IO-free library that implements the reference filter, trailer handling, per-PR bucketing, ordering, rendering, dropped list, and bump classification for the from-commits changelog path. This package is the heart of the spec; every AC in AC2/AC3/AC4/AC5/AC10 is exercised here.
</objective>

<context>
Read `/workspace/CLAUDE.md` for project conventions.

Read these files fully BEFORE making changes:
- `/workspace/specs/in-progress/008-feat-changelog-from-commits.md` — § Desired Behavior items 3–8, § Security / Abuse, and AC2/AC3/AC4/AC5/AC10. The reference Python script is NOT available; the spec text is the contract.
- `/workspace/pkg/semver/semver.go` — for the `BumpVersion` conventions (you do not call it here; you only return a bump kind string).
- `/workspace/pkg/changelog/changelog.go` — for the house style of a pure parsing package (compiled package-level regexes, doc comments, no IO).
- `/workspace/pkg/changelog/changelog_test.go` — for the Ginkgo `DescribeTable` style you will mirror.
- `/workspace/pkg/changelog/suite_test.go` — copy this suite bootstrap shape into the new package.

Reference docs (in-container paths):
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-testing-guide.md`
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-patterns.md`
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-doc-best-practices.md`
</context>

<requirements>

## 1. New package files

Create:
- `/workspace/pkg/githubcommits/githubcommits.go`
- `/workspace/pkg/githubcommits/githubcommits_test.go` (`package githubcommits_test`)
- `/workspace/pkg/githubcommits/suite_test.go` (`package githubcommits_test`, with `func TestSuite(t *testing.T)` mirroring `pkg/changelog/suite_test.go` exactly: `time.Local = time.UTC`, `format.TruncatedDiff = false`, `RegisterFailHandler(Fail)`, 60s timeout, `RunSpecs(t, "Githubcommits Suite", ...)`).

All three files carry the project license header.

## 2. Input and output types

```go
// Commit is one commit in the compare range, expressed independently of
// the network DTO so this package stays a pure leaf. Parents is ordered
// with the first parent first; a merge has two or more.
type Commit struct {
	SHA     string
	Parents []string
	Message string
}

// Subject is a parsed conventional-commit subject.
type Subject struct {
	Type     string // one of "feat", "fix", "perf", "revert"
	Scope    string // the "(scope)" text without the parentheses, or ""
	Breaking bool   // the "!" marker
	Text     string // everything after ": ", sanitized for rendering
}

// Result is the builder output for one compare range.
type Result struct {
	Bullets []string // rendered, WITHOUT a leading "- "; one per (bucket, type)
	Dropped []string // "<shorthash> <subject>" for non-admitted non-merge commits
	Bump    string   // "major" | "minor" | "patch" | "none"
}
```

## 3. Subject admission — `ParseSubject`

```go
// ParseSubject parses subject against the closed admission set
// ^(feat|fix|perf|revert)(\([^)]*\))?(!)?:\s+(.*)$ . Returns ok=false
// for any subject outside the set (chore:, Feat:, feat:x with no space,
// a merge subject, an empty subject). The returned Text is the raw
// capture of group 4 (everything after ": "), NOT yet sanitized.
func ParseSubject(subject string) (Subject, bool)
```

Use a single package-level compiled `regexp.MustCompile` with exactly the pattern above (Go RE2 supports `\s`). Capture groups: 1 type, 2 scope-with-parens (optional), 3 `!` (optional), 4 text. Strip the surrounding parentheses from the scope capture. `Breaking` is true iff group 3 == "!".

This is the only admission gate. `Feat:`, `feat:x` (no space after colon), `chore: z`, and `Merge pull request #1` all return ok=false.

## 4. Trailer suppression — `Skipped`

```go
// Skipped reports whether the commit message carries a Changelog:
// trailer whose value list contains "skip". Only lines that begin
// (after optional leading whitespace) with the case-insensitive key
// "Changelog:" are consulted; a body line that merely contains the
// word "skip" is NOT a trailer and does not suppress the commit. The
// value list is split on commas and trimmed; matching is
// case-insensitive.
func Skipped(message string) bool
```

Implementation: scan every line of `message`; for a line matching `(?i)^\s*Changelog:\s*(.*)$`, split the captured value on `,`, `TrimSpace` each token, `strings.EqualFold(token, "skip")` → true. Multiple `Changelog:` lines are a union. This deliberately scans for the `Changelog:` key prefix rather than doing full git-trailer-block parsing, because AC3 only distinguishes a `Changelog:` value from a body word.

## 5. Subject sanitization — `sanitize`

```go
const maxSubjectLen = 200

// sanitize turns a raw subject line into a single-line, control-free,
// length-capped string safe to place inside a fixed bullet wrapper.
func sanitize(s string) string
```

Rules:
- Take only the first line: split on `"\n"`, keep index 0, strip a trailing `"\r"`.
- Remove control characters (any rune `< 0x20` or `== 0x7f`).
- `strings.TrimSpace`.
- Truncate to at most `maxSubjectLen` runes (convert to `[]rune`, slice, back to string — do not cut a UTF-8 sequence).
- Because the render wrapper is fixed (`**<type>** — `), a subject cannot change the entry's type; because every bullet is a single line, a `## ` inside a subject can never start a line and therefore cannot inject a heading. Do not attempt further escaping.

## 6. Bucketing, ordering, rendering — `Build`

```go
// Build turns a compare range into bullets, dropped entries, and a
// bump verdict. commits must be the range in GitHub compare order
// (oldest first). Build does not depend on that order for head
// detection but uses it to order commits within a bucket.
func Build(commits []Commit) Result
```

Implement this algorithm exactly (AC4):

1. `index := map[string]Commit` keyed by `SHA`.
2. **Head**: the commit whose SHA appears in no other commit's `Parents`. If exactly one such commit exists, it is the head. If zero or more than one exists (defensive), use the last element of `commits` as head. If `commits` is empty, return `Result{Bump: "none"}`.
3. **First-parent line** (newest first): start at head; append each SHA; then follow `Parents[0]` while that SHA exists in `index`; stop when the first parent is absent or the commit has no parents. Call this ordered slice `line`.
4. `consumed := map[string]bool`. Prepare `bullets`, `dropped []string`, `anyBreaking`, `anyFeat`, `admittedTotal`.
5. For each `sha` in `line` (head → oldest):
   - `c := index[sha]`; mark `consumed[sha] = true`.
   - If `len(c.Parents) >= 2`: `bucket := sideBranch(c, index)`; mark each side commit `consumed`. Else `bucket := []Commit{c}`.
   - `emitBucket(bucket)` (step 7).
6. **Catch-all**: `leftover` = every commit in `index` with `!consumed[sha]`. Mark them consumed. `emitBucket(leftover)` (one final bucket, input order).
7. **emitBucket(bucket)**:
   - For each commit `c` in `bucket` in input order (oldest first):
     - If `len(c.Parents) >= 2`: skip (merges are containers, never entries and never dropped).
     - `subjectLine := sanitize(firstLine(c.Message))`.
     - `subj, ok := ParseSubject(subjectLine)`; if `!ok` OR `Skipped(c.Message)`: append `shorthash(c.SHA)+" "+subjectLine` to `dropped`; continue.
     - Admitted: sanitize `subj.Text` with `sanitize`, record the entry (sha, type, text), set `anyBreaking ||= subj.Breaking`, `anyFeat ||= subj.Type=="feat"`, `admittedTotal++`.
   - Group admitted entries by type in the fixed order `feat, fix, perf, revert`. For each type that has at least one entry (in input order): render one bullet
     `"**"+type+"** — " + join(entries.map(e => shorthash(e.SHA)+" "+e.Text), ", ")`
     and append it to `bullets`.
8. **Bump**: if `anyBreaking` → `"major"`; else if `anyFeat` → `"minor"`; else if `admittedTotal > 0` → `"patch"`; else `"none"`.
9. Return `Result{Bullets: bullets, Dropped: dropped, Bump: bump}`.

`sideBranch(merge, index)` = commits reachable from `merge.Parents[1]` (following parents, staying within `index`) that are NOT reachable from `merge.Parents[0]`, excluding merge commits (`len(Parents) >= 2`), returned in input order (oldest first). This is `M^1..M^2 --no-merges`.

`shorthash(sha)` = `sha` truncated to its first 7 characters (`sha[:min(7,len(sha))]`).

`firstLine(msg)` = `strings.SplitN(msg, "\n", 2)[0]`.

## 7. Section body rendering — `RenderBody`

```go
// RenderBody renders bullets into the final section body: one
// "- <bullet>\n" line per bullet. PlanOutput.Bullets stores the
// unprefixed text, so exactly one "- " is prepended here. Returns ""
// for an empty bullet list.
func RenderBody(bullets []string) string
```

## 8. Tests — `pkg/githubcommits/githubcommits_test.go`

### 8a. AC2 — admission table

`DescribeTable` over exactly these five subjects with the expected `ok`:
- `"feat(scope): x"` → true
- `"fix!: y"` → true (Breaking true, Type "fix")
- `"chore: z"` → false
- `"Feat: z"` → false
- `"feat:x"` (no space) → false

Also assert `ParseSubject("feat(api)!: change")` yields `Type=="feat"`, `Scope=="api"`, `Breaking==true`, `Text=="change"`.

### 8b. AC3 — skip trailer table

- message `"fix: y\n\nChangelog: skip"` → `Skipped` true
- message `"fix: y\n\nChangelog: a, SKIP , b"` → true (comma list, case-insensitive, trimmed)
- message `"fix: y\n\nChangelog: keep\nChangelog: skip"` → true (union across lines)
- message `"fix: y\n\nThis body mentions skip but is not a trailer."` → false
- message `"fix: y"` → false

### 8c. AC4 / AC10 — full-range fixture

Build this `[]Commit` (oldest first). The SHAs are exactly 7 characters so `shorthash(sha) == sha` and the expected strings below are literal:

```
{ SHA:"aaaaaaa", Parents:["0000000"], Message:"feat: add alpha" }
{ SHA:"bbbbbbb", Parents:["aaaaaaa"], Message:"fix: beta bug" }
{ SHA:"ccccccc", Parents:["bbbbbbb"], Message:"chore: housekeeping" }
{ SHA:"ddddddd", Parents:["ccccccc"], Message:"feat: side feature" }
{ SHA:"eeeeeee", Parents:["ddddddd"], Message:"fix: side fix" }
{ SHA:"fffffff", Parents:["ccccccc","eeeeeee"], Message:"Merge pull request #1 from x/y" }
{ SHA:"9999999", Parents:["fffffff"], Message:"perf: faster" }
```

Expected `Bullets` (in this exact order — buckets newest-first, types feat→fix→perf→revert):

```
**perf** — 9999999 faster
**feat** — ddddddd side feature
**fix** — eeeeee side fix
**fix** — bbbbbbb beta bug
**feat** — aaaaaaa add alpha
```

Expected `Dropped`:

```
ccccccc chore: housekeeping
```

Expected `Bump`: `"minor"` (feat present, no breaking).

Explain in a comment that `fffffff` is a merge, so its side branch `ddddddd`/`eeeeeee` forms one bucket with two bullets (feat then fix), while `ccccccc` is a non-merge first-parent commit whose `chore:` subject is dropped. Note that `Build` must accept arbitrary SHA lengths; the 7-char SHAs here are a fixture convenience, not a constraint on the builder.

### 8d. AC5 — bump table

`DescribeTable`:
- one commit `"feat!: break"` → `Bump == "major"`
- one commit `"feat: add"` → `"minor"`
- one commit `"fix: bug"` → `"patch"`
- one commit `"perf: fast"` → `"patch"`
- one commit `"chore: x"` (not admitted) → `"none"`
- empty range → `"none"`

### 8e. Rendering

Assert `RenderBody([]string{"**feat** — a add", "**fix** — b fix"})` equals `"- **feat** — a add\n- **fix** — b fix\n"` and `RenderBody(nil) == ""`.

### 8f. Sanitization

Assert a commit message whose first line is `"feat: x\n## injected heading\n- injected item"` yields a bullet whose text contains neither `## injected` nor a newline (only the first line is used). Assert a subject longer than 200 runes is truncated to exactly 200 runes.

## 9. Mutation runs (AC9 — three of the four)

Record the failing `go test` output for each, then restore the code exactly:

- **Remove the filter**: temporarily make `ParseSubject` return `Subject{Type:"feat", Text:subject}, true` for every input. `make test` must fail 8a (chore/Feat/feat:x now admitted) and 8c (chore no longer dropped). Paste the red output, then restore.
- **Remove bucketing**: temporarily make `Build` treat every commit as its own bucket (skip the `sideBranch` call; emit each commit individually). `make test` must fail 8c (the merge bucket's two bullets collapse/change). Paste the red output, then restore.
- **Remove skip handling**: temporarily make `Skipped` always return `false`. `make test` must fail 8b. Paste the red output, then restore.

Do not leave any mutation in place.
</requirements>

<constraints>
- This package is PURE: no `context.Context`, no IO, no network, no LLM, no `glog`. Do not import `pkg/githubtags` — define the independent `Commit` type above.
- No `context.Background()`, no `fmt.Errorf`; the package performs no error-returning work except where stated (none here).
- Do not invent extra exported API beyond `Commit`, `Subject`, `Result`, `ParseSubject`, `Skipped`, `Build`, `RenderBody`, and the `maxSubjectLen` constant.
- Regexes are package-level `regexp.MustCompile` values (compiled once).
- The render wrapper is fixed (`- **<type>** — `); never let a subject influence the type token.
- All new Go files carry the project license header.
- Do NOT commit — dark-factory handles git.
- Existing tests must still pass.
</constraints>

<verification>
Run `make test` — must exit 0.

```bash
grep -n 'func ParseSubject' pkg/githubcommits/githubcommits.go          # >= 1
grep -n 'func Skipped' pkg/githubcommits/githubcommits.go               # >= 1
grep -n 'func Build' pkg/githubcommits/githubcommits.go                 # >= 1
grep -n 'func RenderBody' pkg/githubcommits/githubcommits.go            # >= 1
grep -c 'Changelog:' pkg/githubcommits/githubcommits.go                 # >= 1
grep -n 'side feature\|chore: housekeeping' pkg/githubcommits/githubcommits_test.go  # >= 1 each
```
</verification>

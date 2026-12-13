---
status: rejected
originalStatus: draft
spec: [008-feat-changelog-from-commits]
created: "2026-12-13T18:50:00Z"
branch: dark-factory/bug-ai-review-infra-error-vs-content-failure
rejected: "2026-12-13T18:30:49Z"
rejectedReason: duplicate generation; superseded by the audited 020-025 set
---

# Execution: insert a new `## vX.Y.Z` section instead of renaming `## Unreleased`

<summary>
- A repo whose plan came from commits has no `## Unreleased` heading to rename.
- Execution now inserts a fresh `## vX.Y.Z` section above the newest existing `## v` heading.
- When the CHANGELOG has no `## v` heading at all, the section is inserted after the preamble.
- The inserted body is exactly the plan's bullets, each prefixed with one `- `.
- The hand-written path still renames `## Unreleased` and is untouched.
- The release commit stays CHANGELOG-only, so the existing diff guard still holds.
</summary>

<objective>
Add `changelog.InsertVersionSection` and wire the execution step to use it on the from-commits path (detected by `plan.FromCommit != ""`), inserting the generated `## vX.Y.Z` section above the newest version heading — or after the preamble when none exists — while the hand-written rename path stays unchanged.
</objective>

<context>
Read `/workspace/CLAUDE.md` for project conventions.

Read these files fully BEFORE making changes:
- `/workspace/specs/in-progress/008-feat-changelog-from-commits.md` — § Desired Behavior 9, AC7, § Failure Modes row 5, and `docs/dod.md:38` referenced there.
- `/workspace/pkg/steps_execution.go` — the whole file. The insert branch replaces the `rewritten := content` / `RewriteNeeded` / `RewriteUnreleasedHeader` block inside `executeLocalRelease`. Study `guardCommittedFiles`, the `changelogFileName` constant, and the `fail` helper.
- `/workspace/pkg/steps_execution_test.go` — the existing suite. Note how `fakeOps.CloneStub` creates the workdir and writes `CHANGELOG.md`, and how the `taskMD` / `## Plan` JSON fixtures are built.
- `/workspace/pkg/changelog/changelog.go` — the pure parser package; reuse `isHeading`, `isVersionHeader`, `parseHeading`, and follow the `RewriteUnreleasedHeader` / `ReplaceUnreleasedBody` doc-comment and error style.
- `/workspace/pkg/changelog/changelog_test.go` — the Ginkgo test style you will mirror.
- `/workspace/pkg/githubcommits/githubcommits.go` — `RenderBody(bullets []string) string`, which produces the exact section body.
- `/workspace/pkg/plan_output.go` — `PlanOutput.FromCommit` (the from-commits discriminator) and `Bullets` (unprefixed).
- `/workspace/docs/dod.md` — line 38: the CHANGELOG order is `# Changelog` → preamble → `## Unreleased` → `## vX.Y.Z` (newest first).
</context>

<requirements>

## 1. New function `changelog.InsertVersionSection`

In `/workspace/pkg/changelog/changelog.go` add:

```go
// InsertVersionSection returns content with a new version section
// inserted. header is the full heading line (e.g. "## v0.3.0"); body is
// the already-rendered section body (e.g. githubcommits.RenderBody
// output, each line ending in "\n"). The section is inserted ABOVE the
// newest existing "## vX.Y.Z" heading (the first "## " heading whose
// text is a version header). When content has no version heading, the
// section is inserted above the first "## " heading of any kind (i.e.
// after the preamble). When content has no "## " heading at all, the
// section is appended after the preamble at end of file.
//
// The inserted block is exactly header + "\n\n" + body with a blank
// line separating it from the following heading (or EOF). A trailing
// newline-less input keeps its shape. Returns a wrapped error for empty
// content.
func InsertVersionSection(ctx context.Context, content []byte, header, body string) ([]byte, error)
```

Implementation notes:
- Empty `content` → `errors.New(ctx, "insert version section: empty content")` (bborbe/errors).
- Scan lines with `bufio.NewScanner`. Track the index of the first heading line that is a version header (`isHeading(line) && isVersionHeader(parseHeading(line))`). If none, track the index of the first heading line of any kind (`isHeading(line)`). If none, the insertion index is EOF.
- The block is `header + "\n\n" + body`. `body` is expected to already end with `"\n"`; if it does not (or is empty), append `"\n"` so the section is followed by a blank line before the next heading. When appending at EOF and the content does not already end with a blank line, prepend one `"\n"` to the block so there is a blank line between the preamble and the new heading.
- Preserve every other line verbatim, including line endings.
- No IO, deterministic, safe for concurrent use.

## 2. Wire the execution branch in `executeLocalRelease`

In `/workspace/pkg/steps_execution.go`, inside `executeLocalRelease`, replace the current body-rewrite + header-rename block:

```go
	rewritten := content
	if plan.RewriteNeeded {
		rewritten, err = changelog.ReplaceUnreleasedBody(ctx, content, plan.RewrittenUnreleased)
		if err != nil { /* existing fail(...) */ }
	}
	rewritten, err = changelog.RewriteUnreleasedHeader(ctx, rewritten, plan.NextVersionHeader)
	if err != nil { /* existing fail(...) */ }
```

with a branch:

```go
	rewritten := content
	if plan.FromCommit != "" {
		// from-commits path: there is no ## Unreleased heading to rename;
		// insert a brand-new section built from the plan's bullets.
		body := githubcommits.RenderBody(plan.Bullets)
		rewritten, err = changelog.InsertVersionSection(ctx, content, plan.NextVersionHeader, body)
		if err != nil {
			result, _ := s.fail(ctx, md, git.ErrorCategoryUnknown,
				errors.Wrap(ctx, err, "insert version section"),
				taskID, tag, authedURL, ref)
			return "", "", result
		}
	} else {
		if plan.RewriteNeeded {
			rewritten, err = changelog.ReplaceUnreleasedBody(ctx, content, plan.RewrittenUnreleased)
			if err != nil {
				result, _ := s.fail(ctx, md, git.ErrorCategoryUnreleasedNotFound,
					errors.Wrap(ctx, err, "replace ## Unreleased body"),
					taskID, tag, authedURL, ref)
				return "", "", result
			}
		}
		rewritten, err = changelog.RewriteUnreleasedHeader(ctx, rewritten, plan.NextVersionHeader)
		if err != nil {
			result, _ := s.fail(ctx, md, git.ErrorCategoryUnreleasedNotFound,
				errors.Wrap(ctx, err, "rewrite ## Unreleased"),
				taskID, tag, authedURL, ref)
			return "", "", result
		}
	}
```

Add the import `"github.com/bborbe/github-releaser-agent/pkg/githubcommits"` to `steps_execution.go`. Everything after this block (write file, plugin manifests, commit, `guardCommittedFiles`, tag) stays unchanged — the release commit remains CHANGELOG(+manifests)-only.

The discriminator is `plan.FromCommit != ""`. Do not add a new PlanOutput field for this.

## 3. Tests — `pkg/changelog/changelog_test.go`

Add a `Describe("InsertVersionSection", ...)` block with at least these two fixtures (AC7):

### 3a. Insert above the newest `## v` heading

Input:
```
# Changelog

preamble

## v0.2.0

- fix: old
```
Call with `header = "## v0.3.0"`, `body = "- **feat** — abc1234 add thing\n"`. Expected output:
```
# Changelog

preamble

## v0.3.0

- **feat** — abc1234 add thing

## v0.2.0

- fix: old
```

### 3b. Insert after the preamble when no `## v` heading exists

Input:
```
# Changelog

All notable changes.
```
Expected output:
```
# Changelog

All notable changes.

## v0.3.0

- **feat** — abc1234 add thing
```

Add a third case: empty content → error. Assert the error is non-nil and its message contains `insert version section`.

## 4. Test — `pkg/steps_execution_test.go`

Add a `Context` (or `It`) under the existing `Describe("ExecutionStep")` that drives the from-commits insert end-to-end through `executeLocalRelease`'s caller (`Run`):

- Build a `## Plan` with `"outcome":"ready"`, `"bump":"minor"`, `"next_version":"0.3.0"`, `"next_version_header":"## v0.3.0"`, `"header_prefix_style":"v"`, `"bullets":["**feat** — abc1234 add thing"]`, `"from_commit":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"`, `"to_commit":"cccccccccccccccccccccccccccccccccccccccc"`.
- `fakeOps.CloneStub` writes a `CHANGELOG.md` containing `# Changelog\n\npreamble\n\n## v0.2.0\n\n- fix: old\n` into the workdir (no `## Unreleased`).
- Stub `CommittedFilesReturns([]string{"CHANGELOG.md"}, nil)`, `CommitReturns("abc1234", nil)`, `TagReturns(nil)`, and `LsRemoteReturns("", nil)` (or whatever the existing post-check fixtures use) so the step reaches the write.
- Run the step, then read `<workdir>/CHANGELOG.md` and assert it contains `## v0.3.0` above `## v0.2.0`, contains the bullet line `- **feat** — abc1234 add thing`, and does NOT contain `## Unreleased`.
- Assert the result is `AgentStatusDone` with `NextPhase == "ai_review"`.

Reuse the existing suite's helpers and mock wiring; do not invent a new GitOps mock.

## 5. Final validation

Run `make precommit` once, at the end, and confirm it exits 0 (AC11). Paste the exit code and the tail of the output.
</requirements>

<constraints>
- The hand-written path (`plan.FromCommit == ""`) must behave exactly as before: `ReplaceUnreleasedBody` when `RewriteNeeded`, then `RewriteUnreleasedHeader`.
- The release commit stays CHANGELOG-only (plus detected plugin manifests); `guardCommittedFiles` and `isSubsetIncludingChangelog` are unchanged.
- `InsertVersionSection` is pure (no IO) and reuses the existing heading helpers; do not duplicate heading-detection logic.
- `plan.Bullets` are unprefixed; exactly one `- ` is prepended (via `githubcommits.RenderBody`) at render.
- Errors use `github.com/bborbe/errors` with context wrapping; logging uses `glog` with `V(n)` gating.
- Never let a commit subject or token reach the file/log beyond the sanitized bullet text.
- All new Go code carries the project license header.
- Do NOT commit — dark-factory handles git.
- Existing tests must still pass.
</constraints>

<verification>
Run `make test` — must exit 0.

```bash
grep -n 'func InsertVersionSection' pkg/changelog/changelog.go            # >= 1
grep -n 'plan.FromCommit != ""' pkg/steps_execution.go                    # >= 1
grep -n 'InsertVersionSection' pkg/steps_execution.go                     # >= 1
grep -n 'githubcommits.RenderBody' pkg/steps_execution.go                 # >= 1
grep -n 'InsertVersionSection' pkg/changelog/changelog_test.go            # >= 1
grep -n 'from_commit' pkg/steps_execution_test.go                         # >= 1
```

Then run `make precommit` once and confirm exit 0 (AC11).
</verification>

---
status: completed
spec: [008-feat-changelog-from-commits]
summary: Added changelog.InsertVersionSection and branched executeLocalRelease on plan.FromCommit to insert a new version section for from-commits plans, with unit and integration tests.
execution_id: github-releaser-agent-changelog-commits-exec-024-spec-008-execution-insert
dark-factory-version: v0.201.3
created: "2026-12-13T14:20:00Z"
queued: "2026-12-13T17:41:49Z"
started: "2026-12-13T20:23:40Z"
completed: "2026-12-13T20:26:26Z"
branch: dark-factory/feat-changelog-from-commits
---

<summary>
- Execution can now add a brand-new version section instead of renaming `## Unreleased`.
- The new section goes above the newest existing version heading, which is the normal newest-first CHANGELOG shape.
- When the file has no version heading at all, the section is appended after the preamble, per the project's ordering rule.
- The section renders the plan's unprefixed bullets with exactly one `- ` each.
- The hand-written path still rewrites the body (when requested) and renames `## Unreleased`; it is untouched.
- Execution chooses the branch from the plan itself, so a plan built from commits always inserts.
- The release commit still touches `CHANGELOG.md` only; the existing committed-files guard stays in force.
</summary>

<objective>
Add `changelog.InsertVersionSection` and wire it into the execution step so a `changelog: from-commits` plan (identified by a non-empty `FromCommit`) inserts a new `## vX.Y.Z` section above the newest version heading, or after the preamble when there is none. The hand-written `## Unreleased` path is unchanged.
</objective>

<context>
Read `CLAUDE.md` for project conventions.

Read these files fully before changing anything:
- `pkg/steps_execution.go` — `executeLocalRelease` is the function you change. The body-rewrite + header-rename block sits between the `CHANGELOG.md` read and the manifest bump. `s.fail` writes `## Result(outcome=failed)` with an error category and returns a failed result.
- `pkg/changelog/changelog.go` — `RewriteUnreleasedHeader`, `ReplaceUnreleasedBody`, `isHeading`, `parseHeading`, `isVersionHeader`, and the line-ending/trailing-newline conventions. `InsertVersionSection` reuses `isHeading`/`isVersionHeader`.
- `pkg/changelog/changelog_test.go` — the table-test style (`package changelog_test`).
- `pkg/plan_output.go` — `FromCommit`, `ToCommit`, `Dropped` (prompt 3). `FromCommit` is the path marker: non-empty means the plan was built from commits.
- `pkg/steps_execution_test.go` — the harness you extend. `writeChangelog(workdir)` writes a fixture in `CloneStub`; `CommitStub` reads the file before the workdir is cleaned; `CommittedFilesReturns([]string{"CHANGELOG.md"}, nil)` satisfies the pre-push guard.
- `docs/dod.md` — the ordering rule: `# Changelog` → preamble → `## Unreleased` → `## vX.Y.Z` (newest first). A first version section with no version heading goes after the preamble.

Reference docs (in-container paths):
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-patterns.md`
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-testing-guide.md`
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-error-wrapping-guide.md`
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-precommit.md`

## Render contract (inlined; the reference script is not available at runtime)

`PlanOutput.Bullets` holds unprefixed text such as `**feat** — abc1234 add x` (one bullet per (bucket, type), newest bucket first). Execution prepends exactly one `- ` per bullet. The inserted section is:

```
## v2.0.0

- **feat** — abc1234 add x
- **fix** — def5678 fix y

## v1.7.7
```

`header` is the full heading (`"## v2.0.0"`), matching `RewriteUnreleasedHeader`'s parameter convention.
</context>

<requirements>

## 1. `changelog.InsertVersionSection` — `pkg/changelog/changelog.go`

Add:

```go
// InsertVersionSection returns content with a new version section inserted
// above the newest existing version heading (the first "## vX.Y.Z" or
// "## X.Y.Z" line, since CHANGELOGs are newest-first). When no version
// heading exists, the section is appended after the preamble (end of file).
// header is the full heading, e.g. "## v2.0.0". bullets are unprefixed and
// each is rendered with exactly one "- " prefix. Line endings are normalized
// to '\n' and the result ends with exactly one newline. Returns a wrapped
// error when bullets is empty.
func InsertVersionSection(
	ctx context.Context,
	content []byte,
	header string,
	bullets []string,
) ([]byte, error)
```

Implementation:
- `if len(bullets) == 0 { return nil, bborbeerrors.New(ctx, "insert version section: no bullets") }`.
- Build the block: `header + "\n\n"` + for each bullet `"- " + bullet + "\n"` + one final `"\n"`.
- Scan `content` line by line (the package's existing `bufio.Scanner` style). Before writing the first line that satisfies `isHeading(line) && isVersionHeader(parseHeading(line))`, ensure the output ends with a blank line (append `"\n"` when it does not), write the block, then continue with the target line and the rest.
- If no version heading is found, ensure the output ends with a blank line (append `"\n"` when it does not), then append the block.
- Return the output with line endings normalized to `\n` and trailing newlines collapsed to exactly one (`strings.TrimRight(result, "\n") + "\n"`).

Do not change `RewriteUnreleasedHeader`, `ReplaceUnreleasedBody`, `ExtractUnreleasedBody`, or `HasUnreleasedSection`.

## 2. Execution branch — `pkg/steps_execution.go`

In `executeLocalRelease`, replace the unconditional rewrite/rename sequence with a two-branch block. Keep `rewritten := content` and the existing `RewriteNeeded` / `RewriteUnreleasedHeader` code exactly as it is inside the else branch:

```go
	rewritten := content
	if plan.FromCommit != "" {
		// From-commits plan: there is no ## Unreleased to rename. Insert a
		// new section; the plan's bullets are unprefixed (spec 008).
		rewritten, err = changelog.InsertVersionSection(
			ctx,
			content,
			plan.NextVersionHeader,
			plan.Bullets,
		)
		if err != nil {
			result, _ := s.fail(ctx, md, git.ErrorCategoryUnknown,
				errors.Wrap(ctx, err, "insert version section"),
				taskID, tag, authedURL, ref)
			return "", "", result
		}
	} else {
		// Hand-written path: optional body rewrite, then header rename.
		if plan.RewriteNeeded {
			// existing ReplaceUnreleasedBody block, unchanged
		}
		rewritten, err = changelog.RewriteUnreleasedHeader(
			ctx,
			rewritten,
			plan.NextVersionHeader,
		)
		if err != nil {
			// existing unreleased_not_found failure, unchanged
		}
	}
```

The branch key is `plan.FromCommit != ""`, not a filesystem check: the plan records which path produced it, and a hand-written plan always leaves `FromCommit` empty. Keep the rest of `executeLocalRelease` (manifest bump, commit, committed-files guard, tag) unchanged. The release commit still touches `CHANGELOG.md` only.

## 3. Tests — `pkg/changelog/changelog_test.go` and `pkg/steps_execution_test.go`

### 3a. `InsertVersionSection` table — `pkg/changelog/changelog_test.go`

Add a `Describe("InsertVersionSection")` with a `DescribeTable`:

a. **Above the newest version heading.** Input:

```
# Changelog

All notable changes.

## v1.7.7

- old
```

`header "## v2.0.0"`, bullets `[]string{"**feat** — abc1234 add x", "**fix** — def5678 fix y"}`. Assert the exact output:

```
# Changelog

All notable changes.

## v2.0.0

- **feat** — abc1234 add x
- **fix** — def5678 fix y

## v1.7.7

- old
```

b. **After the preamble when no version heading exists.** Input `# Changelog\n\nAll notable changes.\n`; same header/bullets; assert the output ends with the preamble, a blank line, the header, a blank line, the two `- ` bullets, and one trailing newline.

c. **`## 1.2.3` (no `v`) is a version heading.** The new section goes above it.

d. **Empty bullets returns a wrapped error.** `InsertVersionSection(ctx, content, header, nil)` returns a non-nil error and does not panic.

e. **A file with no `## ` heading at all** appends after the preamble (end of file).

### 3b. Execution integration — `pkg/steps_execution_test.go`

Add a `Context("from-commits insert (spec 008)")` inside the existing `Describe("ExecutionStep")`. Use a task fixture whose `## Plan` JSON is ready and carries `"from_commit": "<40 hex chars>"` and `"bullets": ["**feat** — abc1234 add x", "**fix** — def5678 fix y"]`, with `"next_version": "1.2.8"` and `"next_version_header": "## v1.2.8"`.

1. **Insert above the newest version heading.** `CloneStub` writes a CHANGELOG with no `## Unreleased` and a `## v1.2.7` section. `CommitStub` reads the file and asserts: it contains `## v1.2.8`; it contains `- **feat** — abc1234 add x` and `- **fix** — def5678 fix y`; `## v1.2.8` appears before `## v1.2.7`; it does not contain `## Unreleased`. `CommittedFilesReturns([]string{"CHANGELOG.md"}, nil)`, `TagReturns(nil)`. Assert `result.Status == Done`, `result.NextPhase == "ai_review"`, and `TagCallCount() == 1`.
2. **Insert after the preamble when no version heading exists.** Same plan, CHANGELOG `# Changelog\n\nAll notable changes.\n`. `CommitStub` asserts the file contains the preamble followed by `## v1.2.8` and the bullets, and that the inserted section is after the preamble text.
3. **The hand-written path still renames.** Keep an assertion that the existing `## Unreleased` fixture (the file's current `writeChangelog`) still produces `## v1.2.8` and no `## Unreleased`, proving the else branch was not disturbed. The existing happy-path test already covers this; do not delete or weaken it.

</requirements>

<constraints>
- The from-commits branch is selected by `plan.FromCommit != ""`; do not inspect the CHANGELOG to choose the path.
- `PlanOutput.Bullets` are unprefixed; exactly one `- ` is prepended at render. Do not add `- ` in planning.
- The inserted section goes above the newest existing version heading; with no version heading, after the preamble (end of file), per `docs/dod.md`.
- The release commit must still touch `CHANGELOG.md` only; `guardCommittedFiles` stays in force.
- Insert failure fails the execution step closed with a `## Result(outcome=failed)` block; it never falls through to the rename path.
- Do not change `RewriteUnreleasedHeader`, `ReplaceUnreleasedBody`, `ExtractUnreleasedBody`, `HasUnreleasedSection`, or the manifest bump.
- Errors use `github.com/bborbe/errors` with context wrapping; logging is `glog`.
- New code carries the project license header where a new file is created.
- Do NOT touch `CHANGELOG.md` or `docs/` — prompt 6 owns them.
- Do NOT touch `pkg/steps_planning.go`.
- Do NOT commit — dark-factory handles git.
- Existing tests must still pass.
</constraints>

<verification>
Run from the repo root:

Do **not** run `make precommit`: Trivy cannot reach ghcr.io from this container, so it hangs and then exits non-zero. Run only the network-free chain below.

```
make test
go test ./pkg/ ./pkg/changelog/... -args -ginkgo.focus='InsertVersionSection|from-commits insert' -ginkgo.v
make ensure format generate test addlicense lint vet
```

Every package's sole test entry is `func TestSuite`; use `-ginkgo.focus`, not `-run`. Paste the focused output (both the `InsertVersionSection` table and the execution integration) and the final exit code of the last command. The network-dependent checks (`trivy`, `vulncheck`, `osv-scanner`) are not runnable in this container — they are verified on the host after merge. The command above must exit 0.
</verification>

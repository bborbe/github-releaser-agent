---
status: completed
spec: [008-feat-changelog-from-commits]
summary: Added from_commit/to_commit/dropped PlanOutput fields, major_bump_not_allowed precondition, and deterministic ClassifyBump with table + JSON-contract tests
execution_id: github-releaser-agent-changelog-commits-exec-022-spec-008-bump-plan-output
dark-factory-version: v0.201.3
created: "2026-12-13T14:10:00Z"
queued: "2026-12-13T17:41:49Z"
started: "2026-12-13T18:46:51Z"
completed: "2026-12-13T18:51:29Z"
branch: dark-factory/feat-changelog-from-commits
---

<summary>
- The plan contract gains the two commit-range endpoints and the list of commits that were left out.
- The endpoints are full 40-character SHAs, so a reader can audit exactly which range produced the section.
- Dropped commits are recorded as `<shorthash> <subject>`, so a non-conventional commit is visible rather than lost.
- All three fields are absent from the hand-written `## Unreleased` plan, so existing task pages are unchanged.
- A deterministic bump function maps admitted commits to `major`, `minor`, `patch`, or `none`.
- A breaking `!` wins over every other type; a `feat` wins over `fix`/`perf`/`revert`; nothing admitted is `none`.
- A breaking commit on a repo that has not opted into major bumps gets its own precondition name, so the operator can act on it.
</summary>

<objective>
Add the from-commits plan fields to `PlanOutput`, add the `major_bump_not_allowed` precondition constant, and add the deterministic bump classifier to `pkg/githubcommits`. Planning (prompt 4) consumes all three; execution (prompt 5) branches on `FromCommit`.
</objective>

<context>
Read `CLAUDE.md` for project conventions.

Read these files fully before changing anything:
- `pkg/plan_output.go` — the `PlanOutput` struct, the `PlanOutcome*` constants, and the `Precondition*` block. The file's doc comment says future fields require a spec amendment; spec 008 is that amendment.
- `pkg/plan_output_test.go` — the JSON-contract test you extend.
- `pkg/githubcommits/githubcommits.go` — the package and `Entry`/`Section` types created by prompt 2. You add `ClassifyBump` here.
- `pkg/githubcommits/githubcommits_test.go` — the test file you extend.
- `pkg/semver/semver.go` — `BumpVersion` accepts only `patch|minor|major` and errors on anything else, including `none`. The zero-admitted case must therefore short-circuit before calling it.

Reference docs (in-container paths):
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-patterns.md`
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-testing-guide.md`
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-error-wrapping-guide.md`
</context>

<requirements>

## 1. New `PlanOutput` fields — `pkg/plan_output.go`

Add these three fields immediately after `Bullets`:

```go
	// FromCommit and ToCommit are the full 40-character SHAs of the
	// `changelog: from-commits` compare range's base and head (spec 008).
	// Both empty on the hand-written `## Unreleased` path. Execution branches
	// on FromCommit to choose insert-vs-rename.
	FromCommit string `json:"from_commit,omitempty"`
	ToCommit   string `json:"to_commit,omitempty"`

	// Dropped lists non-conventional, non-merge commit subjects from the
	// from-commits path as "<shorthash> <subject>" (spec 008 AC10), so a
	// commit that produced no bullet is still visible on the task page.
	// Empty on the hand-written path.
	Dropped []string `json:"dropped,omitempty"`
```

Do not rename or re-tag any existing field. Keep the `omitempty` on all three: the hand-written plan must not grow new JSON tokens.

## 2. New precondition constant — `pkg/plan_output.go`

Add to the `Precondition*` const block:

```go
	// PreconditionMajorBumpNotAllowed is the from-commits guard: a breaking
	// commit (`!`) was found but release.allowMajorBump is not true and the
	// per-run --allow-major flag is not set. Planning escalates rather than
	// silently cutting a minor (spec 008 § Failure Modes).
	PreconditionMajorBumpNotAllowed = "major_bump_not_allowed"
```

## 3. Bump classifier — `pkg/githubcommits/githubcommits.go`

```go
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
```

`revert`, `perf`, and `fix` are all `patch`. `feat!` is `major` (breaking wins). Do not consult `Scope` or `Subject`.

## 4. Tests

### 4a. `ClassifyBump` table — `pkg/githubcommits/githubcommits_test.go`

Add a `DescribeTable` (AC5 evidence) with one entry per branch:
- `[]Entry{{Type: "feat"}}` → `"minor"`
- `[]Entry{{Type: "fix"}}` → `"patch"`
- `[]Entry{{Type: "perf"}}` → `"patch"`
- `[]Entry{{Type: "revert"}}` → `"patch"`
- `[]Entry{{Type: "fix", Breaking: true}}` → `"major"`
- `[]Entry{{Type: "feat"}, {Type: "fix", Breaking: true}}` → `"major"` (breaking wins over feat)
- `[]Entry{{Type: "feat"}, {Type: "fix"}}` → `"minor"` (feat wins over fix)
- `nil` / `[]Entry{}` → `"none"`

### 4b. `PlanOutput` JSON contract — `pkg/plan_output_test.go`

Extend the existing `Describe("PlanOutput JSON contract")` block with two cases:

a. **From-commits fields round-trip.** Marshal a `PlanOutput` with `FromCommit: "aaaa..."` (40 chars), `ToCommit: "bbbb..."` (40 chars), and `Dropped: []string{"1111111 chore: bump deps"}`. Assert the JSON contains `"from_commit"`, `"to_commit"`, and `"dropped"`, and unmarshals back to the same values.

b. **Hand-written plan omits them.** Marshal a `PlanOutput` without the three fields; assert the JSON contains none of `"from_commit"`, `"to_commit"`, or `"dropped"`. This is the regression that keeps existing task pages byte-stable.

</requirements>

<constraints>
- Do NOT change any existing `PlanOutput` field name, JSON tag, or constant value.
- The three new fields use `omitempty`; an empty hand-written plan must not emit them.
- `ClassifyBump` is deterministic and pure; no I/O, no LLM, no `semver` import.
- `"none"` must never be passed to `semver.BumpVersion`; that short-circuit belongs to planning (prompt 4).
- New code carries the project license header where a new file is created.
- Do NOT touch `CHANGELOG.md` or `docs/` — prompt 6 owns them.
- Do NOT touch `pkg/steps_planning.go` or `pkg/steps_execution.go` — prompts 4 and 5 own them.
- Do NOT commit — dark-factory handles git.
- Existing tests must still pass.
</constraints>

<verification>
Run from the repo root:

```
make test
go test ./pkg/githubcommits/... ./pkg/ -args -ginkgo.focus='ClassifyBump|PlanOutput JSON' -ginkgo.v
grep -c 'from_commit\|to_commit' pkg/plan_output.go   # expect 2
make ensure format generate test addlicense lint vet
```

Every package's sole test entry is `func TestSuite`; use `-ginkgo.focus`, not `-run`. Paste the focused output and the final exit code of the last command. The `grep -c` must print `2`. The network-dependent checks (`trivy`, `vulncheck`, `osv-scanner`) are not runnable in this container — they are verified on the host after merge. The command above must exit 0.
</verification>

---
status: rejected
originalStatus: draft
spec: [008-feat-changelog-from-commits]
created: "2026-12-13T18:50:00Z"
branch: dark-factory/bug-ai-review-infra-error-vs-content-failure
rejected: "2026-12-13T18:30:48Z"
rejectedReason: duplicate generation; superseded by the audited 020-025 set
---

# Add the plan's commit-range fields and the major-bump precondition

<summary>
- The plan record gains two fields naming the commit range's base and head full SHAs.
- The plan record gains a field listing the commits that were not admitted as changelog entries.
- A named plan precondition is introduced for a disallowed major bump on the commit path.
- The three new fields are omitted from the JSON when empty, so hand-written plans are unchanged.
- The already-present compare seam is confirmed, not reimplemented.
</summary>

<objective>
Add `FromCommit`, `ToCommit`, and `Dropped` to `PlanOutput`, plus the `PreconditionMajorBumpNotAllowed` constant, so the from-commits planning path in a later prompt can record the range it built from. This is the only data-contract work left before the builder and the planning/execution wiring.
</objective>

<context>
Read `/workspace/CLAUDE.md` for project conventions.

Read these files fully BEFORE making changes:
- `/workspace/pkg/plan_output.go` — the `PlanOutput` struct and the `Precondition*` constants block. This is the only file you change (plus its test).
- `/workspace/pkg/plan_output_test.go` — the existing round-trip / JSON assertions; mirror their style.
- `/workspace/pkg/githubtags/tags.go` — READ ONLY to confirm the seam is already present: `CompareCommit{SHA string; Parents []string; Message string}` and `CompareResult{Status, AheadBy, BehindBy, TotalCommits int, BaseCommitSHA string, Commits []CompareCommit}`. Do NOT reimplement it; the tests in `pkg/githubtags/tags_test.go` already cover it.
- `/workspace/specs/in-progress/008-feat-changelog-from-commits.md` — § Constraints (the `pkg/plan_output.go:17-18` amendment) and AC6.

Reference docs (in-container paths):
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-doc-best-practices.md`
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-testing-guide.md`
</context>

<requirements>

## 1. Confirm the compare seam (do not reimplement)

`pkg/githubtags/tags.go` already exposes, and `pkg/githubtags/tags_test.go` already tests:
- `type CompareCommit struct { SHA string; Parents []string; Message string }`
- `CompareResult.Commits []CompareCommit`
- `CompareResult.BaseCommitSHA string` (the full 40-char base commit SHA)
- `CompareResult.TotalCommits int` (GitHub's whole-range count; `len(Commits)` may be capped)

Run `grep -n 'type CompareCommit\|BaseCommitSHA\|TotalCommits' pkg/githubtags/tags.go` to confirm. Do NOT add a second commit type or rename these fields — later prompts consume them.

## 2. New `PlanOutput` fields — `pkg/plan_output.go`

Add three fields to the `PlanOutput` struct (place them after the `Bullets` field; keep every existing field and JSON tag unchanged):

```go
	// FromCommit is the full 40-char SHA of the compare range's base
	// commit (the released tag's commit) on the from-commits path.
	// Empty on the hand-written path.
	FromCommit string `json:"from_commit,omitempty"`

	// ToCommit is the full 40-char SHA of the compare range's head
	// commit (the task ref's tip) on the from-commits path. Empty on
	// the hand-written path.
	ToCommit string `json:"to_commit,omitempty"`

	// Dropped lists every non-merge commit in the range whose subject
	// is not an admitted changelog entry type, as "<shorthash>
	// <subject>". Never silently lost. Empty on the hand-written path.
	Dropped []string `json:"dropped,omitempty"`
```

Do not change the struct's doc comment contract beyond what these fields add; the four `Outcome` shapes stay as documented.

## 3. New precondition constant — `pkg/plan_output.go`

Add to the `Precondition*` const block:

```go
	// PreconditionMajorBumpNotAllowed is the from-commits path's
	// escalation precondition: a breaking (`!`) commit requires a major
	// bump while `release.allowMajorBump` is false. The hand-written
	// path clamps major→minor instead; the from-commits path fails
	// closed, per spec 008 § Failure Modes row 7.
	PreconditionMajorBumpNotAllowed = "major_bump_not_allowed"
```

## 4. Tests — `pkg/plan_output_test.go`

Add assertions (matching the file's existing style) that:
- A `PlanOutput` carrying `FromCommit`, `ToCommit`, and `Dropped: []string{"abc1234 chore: x"}` round-trips those exact values through marshal→unmarshal.
- An empty `PlanOutput` marshals to JSON that omits the substrings `from_commit`, `to_commit`, and `dropped` (the `omitempty` contract).
- A `PlanOutput` with the three fields set marshals to JSON that contains `"from_commit":`, `"to_commit":`, and `"dropped":`.
</requirements>

<constraints>
- Do NOT reimplement or rename the compare seam in `pkg/githubtags`; it is already present and tested.
- Do NOT remove or repurpose any existing `PlanOutput` field or JSON tag.
- The new fields are `omitempty` so a hand-written plan's JSON is byte-for-byte unchanged.
- Errors use `github.com/bborbe/errors` where relevant; this prompt adds no error paths.
- All new Go code carries the project license header.
- Do NOT commit — dark-factory handles git.
- Existing tests must still pass.
</constraints>

<verification>
Run `make test` — must exit 0.

```bash
grep -c 'from_commit\|to_commit' pkg/plan_output.go              # 2
grep -n 'Dropped \[\]string' pkg/plan_output.go                  # >= 1
grep -n 'PreconditionMajorBumpNotAllowed' pkg/plan_output.go     # >= 1
grep -n 'type CompareCommit' pkg/githubtags/tags.go              # >= 1 (pre-existing)
grep -n 'BaseCommitSHA' pkg/githubtags/tags.go                   # >= 1 (pre-existing)
```
</verification>

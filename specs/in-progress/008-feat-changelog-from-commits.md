---
status: draft
generating: "2026-12-13T12:20:00Z"
---

## Summary

- The releaser builds a release's version section from the repo's commit subjects when the target repo declares `changelog: from-commits` in `.maintainer.yaml`, instead of renaming a hand-written `## Unreleased`.
- Today it only knows the `## Unreleased` shape: `pkg/changelog` returns `false, "Unreleased section not found."` for an opted-in repo, and planning stops at `P1_unreleased_not_first` / `P2_unreleased_empty`. An `autoRelease` repo that opts in therefore releases nothing at all.
- The behavioural reference is `bborbe/coding` v0.71.0 `scripts/changelog-from-commits.py` (263 lines): filter, bucketing, `Changelog: skip` trailer, bump classification. This spec ports it to Go against the GitHub compare API, where the plugin's script reads local `git log`.
- The marker is readable because `bborbe/maintainer` v0.55.0 declares `Changelog string` on `MaintainerConfig`; before it, `ParseStrict` dropped the key as an unknown namespace.

## Problem

`pkg/steps_planning.go` reads `current_version` from the task frontmatter, resolves the remote latest tag via `resolveCurrentVersion`, and then requires a `## Unreleased` heading to exist and be non-empty. Both guards are correct for the hand-written path and wrong for a commit-built one: an opted-in repo has no `## Unreleased` heading by design (`commands/commit.md:349-352` skips the append when the marker is present), so the release ends `nothing_to_release` or a precondition failure.

The reference script's two non-obvious rules are the ones a naive port drops:

1. **Bucketing is per-PR, not per-commit.** Each merge commit on the first-parent line is one bucket, its entries being `M^1..M^2 --no-merges`; a non-merge commit directly on the first-parent line is its own bucket. A flat commit list produces one entry per commit and reads as noise.
2. **The filter is a closed set.** `ENTRY_TYPES = ("feat", "fix", "perf", "revert")`; a `Changelog: skip` trailer suppresses an otherwise-eligible commit; a breaking `!` subject (`feat!:`, `fix(scope)!:`) forces a major bump, and otherwise `feat` → minor, everything else → patch.

## Goal

When the target repo declares `changelog: from-commits`:

- Fetch the commit range from the GitHub compare API: base = `effectiveVersion` from `resolveCurrentVersion` (the remote latest tag — **not** the frontmatter `current_version` snapshot, which spec 001 removed as a stale-snapshot class), head = the task's `ref`.
- Build the version section with the reference script's filter and bucketing.
- Planning records the range on `PlanOutput` as `from_commit` / `to_commit`; execution inserts a new `## vX.Y.Z` section above the newest existing `## v` heading.
- The hand-written path is unchanged for repos without the marker.

## Non-goals

- Backfilling historical sections.
- Teaching `github-release-watcher` to emit a release task without `## Unreleased` (`EmptyUnreleasedFilter` stays; an opted-in repo is driven by a directly-filed task until that lands).
- The plugin-side generator and `commands/commit.md` (shipped in `bborbe/coding` v0.70.0 / v0.71.0).

## Acceptance Criteria

1. A repo declaring `changelog: from-commits` plans a release whose `Bullets` come from the commit range, with no `## Unreleased` heading present.
2. The filter admits only `feat` / `fix` / `perf` / `revert` subjects, and a `Changelog: skip` trailer suppresses an otherwise-eligible commit.
3. Bucketing matches the reference: one bullet per **(bucket, type)** — a PR carrying a `feat` and a `fix` yields two — rendered `- **<type>** — <shorthash> <subject>[, <shorthash> <subject>…]`, oldest-first inside the bucket, types in `ENTRY_TYPES` order; one bucket per merge commit and per direct first-parent commit, and no commit lost (the defensive catch-all).
4. The bump follows the reference: a breaking `!` subject → major (subject to the existing `allowMajorBump` guard), else any `feat` → minor, else patch.
5. Planning records `from_commit` / `to_commit` on `PlanOutput` (a spec amendment — `pkg/plan_output.go:17-18` requires one for a new field).
6. Execution inserts the section above the newest existing `## v` heading when no `## Unreleased` exists, and renames `## Unreleased` as before when it does.
7. A repo without the marker behaves exactly as today.

## Verification

- The unit test drives the builder against a recorded compare-API fixture; the capture command and its `base` are pasted with the generated section.
- A test asserts the insertion point above the newest `## v` heading.
- Four mutation runs: remove the filter, the bucketing, the `Changelog: skip` handling, and the no-`## Unreleased` branch in turn; each must fail, with the failing output pasted.
- The real-environment proof is the dev canary and the prod release in the parent task, not this spec.

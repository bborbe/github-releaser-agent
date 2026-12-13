---
status: verifying
approved: "2026-12-13T13:14:48Z"
generating: "2026-12-13T18:30:53Z"
prompted: "2026-12-13T18:32:04Z"
verifying: "2026-12-13T20:29:07Z"
branch: dark-factory/feat-changelog-from-commits
---

## Summary

- The releaser builds a release's version section from the repo's commit subjects when the target repo declares `changelog: from-commits` in `.maintainer.yaml`, instead of renaming a hand-written `## Unreleased`.
- Today it only knows the hand-written shape: `pkg/changelog` returns `false, "Unreleased section not found."`, and planning stops at `P1_unreleased_not_first` / `P2_unreleased_empty`. An `autoRelease` repo that opts in therefore releases nothing at all.
- The behavioural reference is `bborbe/coding` v0.71.0 `scripts/changelog-from-commits.py`, whose rules are inlined in `## Desired Behavior` because the YOLO container mounts only this repo.
- The marker is readable because `bborbe/maintainer` v0.55.0 declares `Changelog string` on `MaintainerConfig`; before it, `ParseStrict` dropped the key as an unknown namespace.

## Problem

`pkg/steps_planning.go` resolves the remote latest tag via `resolveCurrentVersion` (`effectiveVersion`) and then requires a `## Unreleased` heading to exist and be non-empty. Both guards are correct for the hand-written path and wrong for a commit-built one: an opted-in repo has no `## Unreleased` heading by design (`bborbe/coding` `commands/commit.md:349-352` skips the append when the marker is present), so the release ends `nothing_to_release` or a precondition failure.

Two rules in the reference are the ones a naive port drops, and they are the difference between a readable section and a git-log dump:

1. **Bucketing is per-PR, not per-commit.** Each merge commit on the first-parent line is one bucket, its entries being `M^1..M^2 --no-merges`; a non-merge commit directly on the first-parent line is its own bucket.
2. **The filter is a closed set with a regex, not a prefix test.** `feat` / `fix` / `perf` / `revert`, optional `(scope)`, optional breaking `!`, then `: `.

## Goal

When the target repo declares `changelog: from-commits`, the releaser fetches the commit range from the GitHub compare API, builds the version section with the reference's filter, bucketing, ordering and bump rules, records the range on `PlanOutput`, and inserts a new `## vX.Y.Z` section. The hand-written path is unchanged for every other repo.

## Non-goals

- Backfilling historical sections.
- Teaching `github-release-watcher` to emit a release task without `## Unreleased` — `EmptyUnreleasedFilter` stays; an opted-in repo is driven by a directly-filed task until that lands.
- The plugin-side generator and `commands/commit.md` (shipped in `bborbe/coding` v0.70.0 / v0.71.0).
- Any LLM classification on this path. The existing `ClaudeRunner` flow is untouched; this path is deterministic.

## Acceptance Criteria

- [ ] **AC1** — A repo declaring `changelog: from-commits` with no `## Unreleased` heading plans a release whose `Bullets` come from the commit range. *Evidence: a test driving the builder over a recorded compare fixture, its generated section pasted.*
- [ ] **AC2** — Admission is the reference regex `^(feat|fix|perf|revert)(\([^)]*\))?(!)?:\s+(.*)$`. `feat(scope): x` and `fix!: y` are admitted; `chore: z`, `Feat: z` and `feat:x` (no space) are not. *Evidence: a table test over those five subjects, pasted.*
- [ ] **AC3** — A `Changelog:` trailer whose value list — comma- or newline-separated, case-insensitive, trimmed — contains `skip` suppresses the commit; a body line containing the word `skip` does not. *Evidence: a table test with both shapes, pasted.*
- [ ] **AC4** — Bucketing: one bullet per **(bucket, type)** — a PR carrying a `feat` and a `fix` yields two — rendered `- **<type>** — <shorthash> <subject>[, <shorthash> <subject>…]`, oldest-first inside a bucket, types in `feat, fix, perf, revert` order, buckets newest-first. *Evidence: the fixture's generated section pasted beside its expected text.*
- [ ] **AC5** — Bump: any breaking `!` → `major` subject to the existing `allowMajorBump` guard; else any `feat` → `minor`; else `patch`; zero admitted commits → `none`. *Evidence: a table test per branch, pasted.*
- [ ] **AC6** — Planning sets `PlanOutput.FromCommit` and `ToCommit` to the full 40-char SHAs of the compare range's base and head. *Evidence: the fixture test asserts both values exactly.*
- [ ] **AC7** — Execution inserts `## vX.Y.Z` above the newest existing `## v` heading when no `## Unreleased` exists; with no `## v` heading at all it inserts after the preamble, per `docs/dod.md:38`. *Evidence: two fixture tests, pasted.*
- [ ] **AC8** — A repo whose marker is absent or `hand-written` takes today's path unchanged, and a repo carrying the marker **and** a `## Unreleased` heading also takes it, with no compare fetch in either case. *Evidence: the existing planning test still passes unchanged, and `tagsFetcher.CompareCommitsCallCount() == 0` for both shapes, pasted.*
- [ ] **AC9** — Each of the four mutation runs — remove the filter, the bucketing, the `Changelog: skip` handling, the no-`## Unreleased` branch — fails, with the failing output pasted. *Evidence: four `go test` outputs, each red, each naming the removed behaviour.*
- [ ] **AC10** — A commit whose subject is not an entry type appears in `PlanOutput.Dropped` as `<shorthash> <subject>` and in no bullet. *Evidence: a fixture test asserting both, pasted.*
- [ ] **AC11** — `make precommit` exits 0. *Evidence: exit code plus the tail of the output.*

## Verification

### Container-executable (runs inside the YOLO container at prompt time)

```bash
cd /workspace && make precommit; echo "precommit exit=$?"
go test ./pkg/... -args -ginkgo.focus='Changelog|Compare|Plan' -ginkgo.v 2>&1 | tail -40
grep -c 'from_commit\|to_commit' pkg/plan_output.go   # expect 2
```

Every package's sole test entry is `func TestSuite`, so a `-run` filter selects nothing and exits 0 — the `-ginkgo.focus` form is the one that can fail.

Each AC's evidence is pasted into the prompt's result section. The four mutation runs — remove the filter, the bucketing, the `Changelog: skip` handling, and the no-`## Unreleased` branch in turn — must each fail, with the failing output pasted.

### Operator-executable (runs on the host after PR merge)

The real-environment proof is the parent task's dev canary and prod release, not this spec.

## Desired Behavior

1. Planning reads `MaintainerConfig.Changelog` from the target repo's `.maintainer.yaml`.
2. When it equals `from-commits`, planning fetches the compare range: base = `effectiveVersion` from `resolveCurrentVersion`, head = the task's `ref`.
3. Every non-merge commit in the range is admitted iff its subject matches `^(feat|fix|perf|revert)(\([^)]*\))?(!)?:\s+(.*)$` and its `Changelog` trailer does not list `skip`.
4. Buckets are built in this order: merge commits on the first-parent line, newest first, each contributing `M^1..M^2 --no-merges`; then non-merge commits directly on the first-parent line; then a defensive catch-all over any commit the first two walks missed.
5. Inside a bucket, admitted commits are ordered oldest-first and grouped by type in `feat, fix, perf, revert` order; one bullet per (bucket, type).
6. `PlanOutput.Bullets` stores the unprefixed text (`**feat** — abc1234 subject`), because `ExtractUnreleasedBullets` strips a leading `- `; exactly one `- ` is prepended at render.
7. Bump: breaking `!` → `major` subject to `allowMajorBump`; else `feat` → `minor`; else `patch`; zero admitted → `none` and the release ends `nothing_to_release`.
8. Non-conventional, non-merge commits are surfaced as `PlanOutput.Dropped []string` (each entry `<shorthash> <subject>`), never silently lost.
9. Execution inserts `## vX.Y.Z` above the newest `## v` heading; with no heading, after the preamble.
10. When the marker is present **and** a `## Unreleased` heading also exists, the hand-written path wins and no compare fetch happens.

## Constraints

- `pkg/githubtags.CompareCommits` currently returns only `Status`/`AheadBy`/`BehindBy`. It must return the commits (sha, parents, message) as well; its counterfeiter mock is regenerated.
- `pkg/maintainerconfig.Parse` aliases `libmaintainerconfig.ParseStrict`; the `Changelog` field comes from the pinned library, not a local struct.
- Git writes stay deterministic and CHANGELOG-only — the same posture as the hand-written path. No LLM call on this path, and `Reasoning` is left empty.
- `pkg/plan_output.go:17-18` requires a spec amendment for the new fields; this spec is that amendment.
- The reference script must be inlined, not read at runtime: the YOLO container mounts only this repo.

## Assumptions

- The GitHub compare API returns at most 250 commits per page; a larger range is truncated by the API, not by us. Ranges past that are out of scope and surface as a warning.
- `effectiveVersion` is non-empty for a repo with at least one tag. A repo with no tags is out of scope.

## Failure Modes

| Failure | Behaviour | Recovery |
|---|---|---|
| Compare API errors or 404s | Fail closed: the release fails with the error, never silently falls back to the hand-written path | Operator re-delegates the task with a corrected tag; the marker can be removed to revert the repo to the hand-written path |
| Zero admitted commits | `bump: none`, empty bullets, release ends `nothing_to_release` — not a `patch` | Land a `feat:`/`fix:` commit and re-file the release task |
| Base tag unresolvable | Fail closed with the tag named in the error | Operator corrects `current_version` in the task frontmatter and re-delegates |
| Compare range > 250 commits (API truncation) | Emit a warning naming the truncation; do not silently build a partial section | Split the range by cutting an intermediate tag, or accept the warning and review the section by hand |
| No `## v` heading in CHANGELOG | Insert after the preamble (`docs/dod.md:38`) | None needed — this is the correct shape for a first section |
| Marker present **and** `## Unreleased` present | Hand-written path wins; no fetch | Remove the marker once the section is cut, or remove `## Unreleased` to opt in |
| Breaking subject with `allowMajorBump: false` | Do not bump major; fail closed with a message naming the setting | Operator sets `allowMajorBump: true` for that repo, or rewrites the subject |

## Security / Abuse

- Commit subjects are attacker-influenced (anyone who can open a PR) and land verbatim in `CHANGELOG.md`. Strip control characters and cap each subject's length before rendering; never let a subject inject a heading (`## `) or a list marker of its own.
- The rendering wrapper is fixed (`- **<type>** — `), so a subject cannot change the entry's type.
- The GitHub token must never appear in an error message, a log line, or the generated section.

## Suggested Decomposition

| # | Change | Covers ACs | Depends on |
|---|---|---|---|
| 1 | Extend `pkg/githubtags.CompareCommits` to return commits; regenerate the mock | AC1 | — |
| 2 | `pkg/githubcommits`: subject regex, trailer parse, bucketing, ordering | AC2, AC3, AC4 | 1 |
| 3 | Bump classification + `PlanOutput.FromCommit`/`ToCommit` | AC5, AC6 | 2 |
| 4 | Planning fallback: marker read, compare fetch, `nothing_to_release` | AC1, AC5, AC8 | 2, 3 |
| 5 | Execution insert above the newest `## v` heading | AC7 | 4 |
| 6 | Fixture capture + tests + mutation runs | AC1–AC9 | 1–5 |

## Do-Nothing Option

An `autoRelease` repo that declares `changelog: from-commits` releases nothing today: the releaser finds no `## Unreleased` heading and stops at a precondition failure. Every repo that migrates is therefore blocked until this lands, and the plugin's `commands/commit.md` must keep appending the shared `## Unreleased` line for every `autoRelease` repo in the meantime — the conflict class this migration exists to remove.

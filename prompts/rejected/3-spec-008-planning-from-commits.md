---
status: rejected
originalStatus: draft
spec: [008-feat-changelog-from-commits]
created: "2026-12-13T18:50:00Z"
branch: dark-factory/bug-ai-review-infra-error-vs-content-failure
rejected: "2026-12-13T18:30:49Z"
rejectedReason: duplicate generation; superseded by the audited 020-025 set
---

# Planning: read the `changelog` marker and build the section from commits

<summary>
- Planning reads the target repo's `changelog` marker from `.maintainer.yaml`.
- When the marker is `from-commits` and the CHANGELOG has no Unreleased heading, planning fetches the commit range instead of requiring `## Unreleased`.
- The commit range is the released tag's commit up to the task ref; its base and head full SHAs are recorded on the plan.
- Bullets come from the deterministic builder; a `feat` yields a minor bump, a breaking `!` a major, otherwise patch.
- A range with no admitted commits ends the task as nothing-to-release, not as a patch.
- A breaking commit with major bumps disallowed fails closed, naming the setting.
- The plan body is pre-rendered so the existing review-faithfulness step compares the section to itself and passes.
- The hand-written path is unchanged for every repo without the marker, and for a marker that still carries `## Unreleased`; neither fetches the commit range.
- The compare range's API truncation is surfaced as a warning, never a silent partial section.
</summary>

<objective>
Wire the from-commits path into the planning step: read the marker, branch before the `## Unreleased` validation, fetch and bucket the commit range via `pkg/githubcommits`, and publish a ready plan with bullets, bump, `FromCommit`/`ToCommit`, and `Dropped` — while leaving the hand-written path byte-for-byte unchanged.
</objective>

<context>
Read `/workspace/CLAUDE.md` for project conventions.

Read these files fully BEFORE making changes:
- `/workspace/specs/in-progress/008-feat-changelog-from-commits.md` — § Desired Behavior 1–8, § Failure Modes, § Security, AC1/AC5/AC6/AC8/AC10.
- `/workspace/pkg/steps_planning.go` — the whole file. You are restructuring `Run`, extending `resolveMaintainerConfig`, and adding a `runFromCommits` method. Study `escalate`, `escalation`, `publishNothingToRelease`, `failInvalidConfig`, `publishPlan`, `resolveCurrentVersion`, `readCachedBump`, `closeIfReleased`, `joinWarnings`.
- `/workspace/pkg/steps_planning_test.go` — the existing suite. Note `withChangelogRewriteTrue`, `withNoRemoteTags`, `intPtr`, and how `pkg.NewPlanningStep(...)` is constructed with `mocks.ClaudeRunnerMock`, `mocks.Fetcher`, `mocks.MaintainerConfigFetcher`, `mocks.TagsFetcher`. Your new fixtures follow this style.
- `/workspace/pkg/changelog/changelog.go` — `ValidateUnreleased`, `InferHeaderPrefixStyle`, `ExtractUnreleasedBody`, and the unexported `isHeading`/`isVersionHeader`/`parseHeading` helpers you will reuse for the new `HasUnreleasedHeading`.
- `/workspace/pkg/githubcommits/githubcommits.go` — the builder you consume (`Commit`, `Build`, `Result`, `RenderBody`), delivered by the previous prompt.
- `/workspace/pkg/githubtags/tags.go` — the ALREADY-IMPLEMENTED seam: `CompareResult{Status, AheadBy, BehindBy, TotalCommits int, BaseCommitSHA string, Commits []CompareCommit}` and `CompareCommit{SHA string; Parents []string; Message string}`. Use these exact names — `BaseCommitSHA`, `TotalCommits`, `Commits`, `CompareCommit`. Do not rename them.
- `/workspace/pkg/maintainerconfig/fetcher.go` — `Parse`, `Config`, and the `Changelog` field (from the pinned lib).
- `/workspace/pkg/plan_output.go` — `PlanOutput` (now has `FromCommit`/`ToCommit`/`Dropped`), the `PlanOutcome*` and `Precondition*` constants including `PreconditionMajorBumpNotAllowed`.
- `/workspace/pkg/steps_ai_review.go` — read `checkFaithfulness` (around `plan.OriginalUnreleased` and `ExtractSectionBody`) to understand why the plan body must be pre-rendered.
- `/workspace/pkg/semver/semver.go` — `BumpVersion`.

Reference docs (in-container paths):
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-testing-guide.md`
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-error-wrapping-guide.md`
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-composition.md`

<!--
REVIEWER NOTE (for /dark-factory:audit-prompt, not an operator instruction):

Two deliberate decisions this prompt makes where the spec is silent or internally
tensioned — confirm both at audit time:

1. `OriginalUnreleased` is set to the pre-rendered body on the from-commits path.
   `ai_review.checkFaithfulness` compares `plan.OriginalUnreleased` against the
   on-disk `## vX.Y.Z` body. If it were empty, every generated bullet would read as
   `hallucinated` and the release would be rejected at review. The spec's Non-goals
   say the LLM flow is untouched, so we do NOT change ai_review; instead planning
   sets `OriginalUnreleased = githubcommits.RenderBody(bullets)`, which is exactly
   the body execution will insert. The comparison is then faithful by construction.

2. A breaking commit with `allowMajorBump: false` ESCALATES (needs_input,
   `precondition_failed=major_bump_not_allowed`) rather than clamping major→minor
   as the hand-written path does. This follows spec 008 § Failure Modes row 7
   ("fail closed with a message naming the setting") over the looser AC5 phrase
   "subject to the existing allowMajorBump guard". If the reviewer prefers the
   hand-written clamp semantics, change the `runFromCommits` guard branch and its
   test accordingly.
-->

<requirements>

## 1. New helper `changelog.HasUnreleasedHeading`

In `/workspace/pkg/changelog/changelog.go` add:

```go
// HasUnreleasedHeading reports whether content contains a "## " heading
// that is not a version header (the lenient unreleased-section rule: it
// matches ## Unreleased, ## unreleased, ## WIP, ## Next, etc.). Returns
// false for empty content or a file whose headings are all version
// headers. Pure, no IO.
func HasUnreleasedHeading(content []byte) bool
```

Implement by scanning lines with `bufio.NewScanner`, returning true on the first `isHeading(line) && !isVersionHeader(parseHeading(line))`. Add a small `DescribeTable` in `/workspace/pkg/changelog/changelog_test.go`: content with `## Unreleased` → true; content with only `## v1.0.0` → false; empty → false.

## 2. Extend `resolveMaintainerConfig` to return the marker

Change the signature in `pkg/steps_planning.go`:

```go
func (s *planningStep) resolveMaintainerConfig(
	ctx context.Context,
	owner, name, ref string,
) (changelogRewrite bool, allowMajorBump bool, changelogMode string, fetchWarning string, err error)
```

Return values:
- File absent (`maintainerconfig.ErrFileNotFound`) → `(false, false, "", "", nil)` (unchanged defaults, empty marker).
- Transport/other fetch error → `(false, false, "", "<warning>", nil)` (unchanged warning text; empty marker).
- Parse error → `(false, false, "", "", errors.Wrapf(...))` (unchanged fail-closed).
- Success → `(cfg.Release.ChangelogRewrite, cfg.Release.AllowMajorBump, cfg.Changelog, "", nil)`.

Update the single call site in `Run`. The marker is `cfg.Changelog`: `"from-commits"` selects the commit path; empty or `"hand-written"` (or any other value) keeps the hand-written path.

## 3. Restructure `Run` — resolve config before the Unreleased validation

Current order: fetch CHANGELOG → `ValidateUnreleased` → extract bullets/prefix/body → `resolveMaintainerConfig`. New order:

1. `readRequired`, `parseOwnerRepo`, `resolveCurrentVersion`, `readCachedBump`, `closeIfReleased` — unchanged, in place.
2. `changelogBytes, err := s.fetcher.Fetch(ctx, owner, name, ref)` — unchanged error handling.
3. `changelogRewrite, allowMajorBump, changelogMode, configWarning, err := s.resolveMaintainerConfig(ctx, owner, name, ref)`; on error `return s.failInvalidConfig(ctx, md, currentVersion, "release.changelogRewrite", err)` (unchanged).
4. `hasUnreleased := changelog.HasUnreleasedHeading(changelogBytes)`.
5. If `changelogMode == "from-commits" && !hasUnreleased`:
   `return s.runFromCommits(ctx, md, owner, name, ref, effectiveVersion, changelogBytes, configWarning, tagWarning, allowMajorBump)`.
6. Otherwise fall through to the UNCHANGED hand-written sequence: `ValidateUnreleased`, `handleValidationFailure`, `ExtractUnreleasedBullets`, `InferHeaderPrefixStyle`, `ExtractUnreleasedBody`, then `runClassification` with `joinWarnings(configWarning, tagWarning)`.

This ordering keeps the hand-written path identical in outcome (the config fetch succeeds for every existing fixture — an unstubbed `MaintainerConfigFetcher` returns `(nil, nil)`, which parses to a zero config with empty marker). Do not change `runClassification`, `publishPlan`, `escalate`, or `publishNothingToRelease`.

## 4. New method `runFromCommits`

```go
func (s *planningStep) runFromCommits(
	ctx context.Context,
	md *agentlib.Markdown,
	owner, name, ref, effectiveVersion string,
	changelogBytes []byte,
	configWarning, tagWarning string,
	allowMajorBump bool,
) (*agentlib.Result, error)
```

Behavior, in order:

1. **Base tag required.** If `effectiveVersion == ""`, return a `Status: agentlib.AgentStatusFailed` result with `Message: "from-commits: current_version could not be resolved (no tag on remote)"`. (Spec assumption: a repo with no tag is out of scope.)
2. **Fetch the range.** `cmp, err := s.tagsFetcher.CompareCommits(ctx, owner, name, effectiveVersion, ref)`. On error return a `Status: agentlib.AgentStatusFailed` result with `Message: "compare commits: " + err.Error()`. This is fail-closed — never fall back to the hand-written path (spec § Failure Modes row 1). Do not include the token in any message (the fetcher already redacts; do not re-add it).
3. **Truncation warning.** Build `warning := joinWarnings(configWarning, tagWarning)`. If `cmp.TotalCommits > len(cmp.Commits)`, set `warning = joinWarnings(warning, fmt.Sprintf("compare range truncated: GitHub reports %d commits, payload carried %d (base=%s head=%s) — review the section by hand", cmp.TotalCommits, len(cmp.Commits), effectiveVersion, ref))`. Do not fail; the spec accepts the warning. (`TotalCommits` is the whole-range count; the `commits` array is capped, so a larger total is the truncation signal.)
4. **Map and build.** Convert `cmp.Commits` to `[]githubcommits.Commit`. Both types expose `SHA`, `Parents []string`, and `Message`, so this is a direct field copy:

```go
	commits := make([]githubcommits.Commit, 0, len(cmp.Commits))
	for _, c := range cmp.Commits {
		commits = append(commits, githubcommits.Commit{
			SHA:     c.SHA,
			Parents: c.Parents,
			Message: c.Message,
		})
	}
	res := githubcommits.Build(commits)
```

5. **Zero admitted → nothing to release.** If `res.Bump == "none"`: `headSHA := ""`; if `len(cmp.Commits) > 0` then `headSHA = cmp.Commits[len(cmp.Commits)-1].SHA`. Return `s.publishNothingToRelease(ctx, md, effectiveVersion, headSHA, "nothing to release: no conventional (feat/fix/perf/revert) commits in range "+effectiveVersion+"..."+ref)`. That helper already writes outcome=nothing_to_release, status=completed, phase=done, and returns Done/done.
6. **Major guard (fail closed).** `majorAllowed := allowMajorBump || s.allowMajor`. If `res.Bump == "major" && !majorAllowed`: return `s.escalate(ctx, md, escalation{ reason: "breaking commit requires a major bump but release.allowMajorBump is false; set release.allowMajorBump: true in .maintainer.yaml or rewrite the subject", preconditionFailed: PreconditionMajorBumpNotAllowed, currentVersion: effectiveVersion })`.
7. **Compute the next version.** `nextNumeric, err := semver.BumpVersion(ctx, effectiveVersion, res.Bump)`. On error return `s.escalate(ctx, md, escalation{reason: err.Error(), preconditionFailed: PreconditionBadCurrentVersion, currentVersion: effectiveVersion})` (mirror the hand-written bad-version branch).
8. **Prefix style.** `prefixStyle := changelog.InferHeaderPrefixStyle(changelogBytes)`.
9. **Publish the ready plan.** Build and marshal exactly:

```go
	crValue := false
	headSHA := ""
	if len(cmp.Commits) > 0 {
		headSHA = cmp.Commits[len(cmp.Commits)-1].SHA
	}
	body := githubcommits.RenderBody(res.Bullets)
	output := PlanOutput{
		Outcome:            PlanOutcomeReady,
		Bump:               res.Bump,
		Reasoning:          "", // deterministic path — no LLM, no reasoning (spec § Constraints)
		CurrentVersion:     effectiveVersion,
		NextVersion:        nextNumeric,
		NextVersionHeader:  "## " + prefixStyle + nextNumeric,
		HeaderPrefixStyle:  prefixStyle,
		Bullets:            res.Bullets,
		OriginalUnreleased: body, // pre-rendered: ai_review compares this to the inserted section
		RewriteNeeded:      false,
		ChangelogRewrite:   &crValue,
		FromCommit:         cmp.BaseCommitSHA,
		ToCommit:           headSHA,
		Dropped:            res.Dropped,
		ConfigFetchWarning: warning,
	}
```

Marshal via `agentlib.MarshalSectionTyped(ctx, "## Plan", output)`, `md.ReplaceSection(section)`, and return `&agentlib.Result{Status: agentlib.AgentStatusDone, NextPhase: string(domain.TaskPhaseExecution)}`.

`FromCommit` MUST be `cmp.BaseCommitSHA` and `ToCommit` MUST be the last commit's SHA — both full 40-char values (AC6). Do not substitute the tag name or the ref string.

Keep `runFromCommits` under the funlen budget by extracting small helpers if needed (e.g. a `toGithubCommits(cmp githubtags.CompareResult) []githubcommits.Commit` and a `lastCommitSHA(cmp githubtags.CompareResult) string`). Do not add a new file unless `steps_planning.go` would exceed ~2000 lines.

## 5. Tests — `pkg/steps_planning_test.go`

Add a new top-level `Describe`/`Context` block `"from-commits planning (spec 008)"` using the existing mock helpers. Construct the step with `pkg.NewPlanningStep(runner, fetcher, maintainerConfig, tagsFetcher, allowMajor)`.

Common fixture builder (a local helper in the test file):
- `runner := &mocks.ClaudeRunnerMock{}` (from-commits must never call it — assert `runner.RunCallCount() == 0`).
- `fetcher := &mocks.Fetcher{}`; `fetcher.FetchReturns([]byte("# Changelog\n\n## v0.1.0\n\n- initial\n"), nil)` (no Unreleased heading).
- `maintainerConfig := &mocks.MaintainerConfigFetcher{}`; `FetchReturns([]byte("changelog: from-commits\n"), nil)`.
- `tagsFetcher := &mocks.TagsFetcher{}`; `LatestSemverTagReturns("v0.1.0", nil)`; `CompareCommitsReturns(<fixture>, nil)` where the fixture is `githubtags.CompareResult{Status:"ahead", BaseCommitSHA:"aaaa...a", TotalCommits: 2, Commits: []githubtags.CompareCommit{{SHA:"bbbb...b", Parents:[]string{"aaaa...a"}, Message:"feat: add alpha"}, {SHA:"cccc...c", Parents:[]string{"bbbb...b"}, Message:"fix: beta bug"}}}`. Leave `CommitSHAForTag` unstubbed so the containment guard makes no compare call (it returns `("", nil)` → `releaseTagCommit` returns "" → no compare), keeping `CompareCommitsCallCount` meaningful.
- A task markdown with frontmatter `repo`, `clone_url`, `ref`, `current_version`, `task_identifier` (reuse whatever helper the existing suite uses to build one).

Fixtures and assertions:

- **AC1/AC6/AC10 happy path.** The two-commit fixture above. Assert the returned result is `AgentStatusDone`/`NextPhase=="execution"`; extract `## Plan` and assert `Outcome=="ready"`, `Bump=="minor"`, `FromCommit=="aaaa...a"`, `ToCommit=="cccc...c"`, `Bullets` equals the two expected bullets (feat then fix per type order), `Dropped` empty, and `CompareCommitsCallCount()==1`, `runner.RunCallCount()==0`. Paste the generated `## Plan` JSON in your report.
- **AC10 dropped.** A range with a `chore: housekeeping` non-merge commit and one `feat:`. Assert `Dropped == []string{"<short> chore: housekeeping"}` and the chore appears in no bullet.
- **AC5 zero admitted → nothing to release.** A CompareResult whose only commits are `chore:` subjects. Assert `## Plan` `Outcome=="nothing_to_release"`, `md.Frontmatter["status"]=="completed"`, `md.Frontmatter["phase"]=="done"`, and `Bump` empty.
- **AC5 major guard fail-closed.** One `feat!: break` commit, `allowMajor=false`. Assert `Outcome=="needs_input"`, `PreconditionFailed==pkg.PreconditionMajorBumpNotAllowed`, and the reason mentions `allowMajorBump`. Add a second case with `allowMajor=true` (pass `true` to `NewPlanningStep`) and assert `Outcome=="ready"`, `Bump=="major"`.
- **AC8 marker absent → hand-written, no fetch.** `maintainerConfig.FetchReturns([]byte("release:\n  autoRelease: true\n"), nil)` (no `changelog` key); CHANGELOG has `## Unreleased` with a bullet. Assert the plan is ready via the hand-written path and `tagsFetcher.CompareCommitsCallCount() == 0`.
- **AC8 marker present + Unreleased present → hand-written, no fetch.** `FetchReturns([]byte("changelog: from-commits\n"), nil)` AND the CHANGELOG carries `## Unreleased`. Assert ready via hand-written path and `CompareCommitsCallCount() == 0`.
- **Truncation warning.** A CompareResult with `TotalCommits: 500` but only two `Commits`. Assert the plan is ready and `ConfigFetchWarning` contains `truncated`.
- **Fail-closed compare error.** `CompareCommitsReturns(githubtags.CompareResult{}, stderrors.New("boom"))` (the suite imports `stderrors "errors"`). Assert the result is `AgentStatusFailed` and the plan is not written as ready.

## 6. Mutation run (AC9 — the fourth mutation)

Temporarily force the hand-written path by changing the branch condition in `Run` to `if false && changelogMode == "from-commits" && !hasUnreleased`. `make test` must fail the AC1 happy-path test (planning now stops at the missing-`## Unreleased` precondition). Paste the red output, then restore the condition exactly and re-run to confirm green.
</requirements>

<constraints>
- The hand-written path must be unchanged in outcome for every existing fixture: marker absent/`hand-written` → no compare fetch; marker present + `## Unreleased` present → no compare fetch. `CompareCommitsCallCount() == 0` for both (AC8).
- The from-commits path performs NO LLM call: `Reasoning` stays empty and `runner.RunCallCount() == 0`.
- Fail closed on any compare error, unresolvable base tag, or disallowed major bump — never silently fall back to the hand-written path (spec § Failure Modes).
- Use the existing seam names exactly: `cmp.BaseCommitSHA`, `cmp.TotalCommits`, `cmp.Commits`, `githubtags.CompareCommit`. Do not rename or re-add them.
- Git writes stay deterministic and CHANGELOG-only; this prompt writes no files, only the plan section.
- Never let the GitHub token appear in any error message, log line, or plan field.
- `FromCommit`/`ToCommit` are full 40-char SHAs from the compare payload, never the tag name or ref string (AC6).
- `OriginalUnreleased` on this path is the pre-rendered body (see the reviewer note) so `ai_review` faithfulness passes.
- Errors use `github.com/bborbe/errors` with context wrapping; logging uses `glog` with `V(n)` gating.
- Do NOT change `runClassification`, `publishPlan`, `escalate`, `publishNothingToRelease`, or `ai_review`.
- All new Go code carries the project license header.
- Do NOT commit — dark-factory handles git.
- Existing tests must still pass.
</constraints>

<verification>
Run `make test` — must exit 0.

```bash
grep -n 'func (s \*planningStep) runFromCommits' pkg/steps_planning.go         # >= 1
grep -n 'changelogMode' pkg/steps_planning.go                                  # >= 2
grep -n 'HasUnreleasedHeading' pkg/changelog/changelog.go                      # >= 1
grep -n 'PreconditionMajorBumpNotAllowed' pkg/steps_planning.go                # >= 1
grep -n 'cmp.BaseCommitSHA' pkg/steps_planning.go                              # >= 1
grep -n 'from-commits planning (spec 008)' pkg/steps_planning_test.go          # >= 1
grep -n 'CompareCommitsCallCount' pkg/steps_planning_test.go                   # >= 2
```
</verification>

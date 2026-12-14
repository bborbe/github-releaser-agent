---
status: completed
spec: [008-feat-changelog-from-commits]
summary: 'Verified and completed the from-commits planning path: HasUnreleasedSection, marker-first config read, planFromCommits with fail-closed compare, zero-commit nothing_to_release, major guard, truncation warning, and all 10 tests pass'
execution_id: github-releaser-agent-changelog-commits-exec-023-spec-008-planning-from-commits
dark-factory-version: v0.201.3
created: "2026-12-13T14:15:00Z"
queued: "2026-12-13T17:41:49Z"
started: "2026-12-13T20:22:39Z"
completed: "2026-12-13T20:23:38Z"
branch: dark-factory/feat-changelog-from-commits
---

<summary>
- A repo that declares `changelog: from-commits` and has no `## Unreleased` heading now plans a release from its commit range.
- Planning fetches GitHub's compare of the effective current version (base) to the task ref (head) and builds the section from the returned commits.
- The plan records the full base and head SHAs and every commit that produced no bullet.
- A range with no admitted commits closes as `nothing_to_release` with bump `none`, never a silent patch.
- A breaking commit on a repo without `allowMajorBump` escalates with a precondition that names the setting, instead of silently cutting a minor.
- A compare failure fails the release closed; it never falls back to the hand-written path.
- A truncated range (GitHub caps the commit array) is surfaced as a warning, not silently accepted.
- The hand-written path is unchanged: a repo with no marker, a `hand-written` marker, or a marker plus a `## Unreleased` heading makes no compare fetch and runs today's LLM classification.
- No LLM call happens on the from-commits path; `Reasoning` stays empty.
</summary>

<objective>
Wire the `changelog: from-commits` branch into `pkg/steps_planning.go`: read the marker from `.maintainer.yaml`, fetch the compare range, build bullets/bump/dropped with `pkg/githubcommits`, and publish a ready plan (or `nothing_to_release`, or an escalation) with `FromCommit`/`ToCommit`. The hand-written `## Unreleased` path keeps its current behaviour and makes no compare call.
</objective>

<context>
Read `CLAUDE.md` for project conventions.

Read these files fully before changing anything:
- `pkg/steps_planning.go` — the file you are changing. Read `Run`, `resolveMaintainerConfig`, `resolveCurrentVersion`, `closeIfReleased`, `runClassification`, `escalate`, `publishNothingToRelease`, `failInvalidConfig`, and `handleValidationFailure`. `escalate` is the `needs_input` path: it clears `assignee`, sets `previous_assignee: github-releaser-agent`, and returns `AgentStatusNeedsInput`.
- `pkg/plan_output.go` — `PlanOutput` now carries `FromCommit`, `ToCommit`, `Dropped`; `PreconditionMajorBumpNotAllowed` exists (prompt 3).
- `pkg/githubcommits/githubcommits.go` — `Build(commits) Section` and `ClassifyBump(entries)` (prompts 2 and 3). `Section` has `Bullets`, `Dropped`, `Entries`.
- `pkg/changelog/changelog.go` — `InferHeaderPrefixStyle`, the lenient unreleased-section rule (`isVersionHeader`, `isHeading`), and `ValidateUnreleased`. You add `HasUnreleasedSection` here.
- `pkg/maintainerconfig/fetcher.go` — `Config` is an alias for `libmaintainerconfig.MaintainerConfig`; `Parse` aliases `ParseStrict`. The marker is `Config.Changelog` (`yaml:"changelog"`), a scalar; `"from-commits"` opts in, empty and `"hand-written"` mean the hand-written path.
- `pkg/githubtags/tags.go` — `CompareCommits(ctx, owner, repo, base, head)` now returns `Commits`, `BaseCommitSHA`, and `TotalCommits` (prompt 1).
- `pkg/semver/semver.go` — `BumpVersion` rejects `"none"`; short-circuit zero admitted commits before calling it.
- `pkg/steps_planning_test.go` — the test harness you extend: `withNoRemoteTags()`, `intPtr`, `pkg.NewPlanningStep`, `agentlib.ParseMarkdown`, `agentlib.ExtractSection[pkg.PlanOutput](ctx, md, "## Plan")`, and the `mocks.TagsFetcher` / `mocks.Fetcher` / `mocks.MaintainerConfigFetcher` fakes.
- `pkg/changelog/changelog_test.go` — the table-test style for `HasUnreleasedSection`.
- `docs/dod.md` — the CHANGELOG preamble/version-section ordering rule (line 38) that prompt 5's insert follows.

Reference docs (in-container paths):
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-patterns.md`
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-testing-guide.md`
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-error-wrapping-guide.md`
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-precommit.md`

## Inlined reference rules (the reference script is not available at runtime)

- Admission regex: `^(feat|fix|perf|revert)(\([^)]*\))?(!)?:\s+(.*)$` (closed set, case-sensitive, whitespace required after the colon).
- A `Changelog:` trailer whose comma/newline-separated, case-insensitive, trimmed value list contains exactly `skip` suppresses the commit; a body line containing `skip` does not.
- Bucketing is per PR: each merge commit on the first-parent line is one bucket of `M^1..M^2 --no-merges`; a non-merge commit directly on the first-parent line is its own bucket; a defensive catch-all catches leftovers. Buckets newest-first, commits oldest-first, types in `feat, fix, perf, revert` order, one bullet per (bucket, type).
- Bump: breaking `!` → `major` (subject to `allowMajorBump`); else any `feat` → `minor`; else `patch`; zero admitted → `none`.
- Rendering: `**<type>** — <shorthash> <subject>[, <shorthash> <subject>…]`, unprefixed in `PlanOutput.Bullets`; execution prepends exactly one `- `.
</context>

<requirements>

## 1. `changelog.HasUnreleasedSection` — `pkg/changelog/changelog.go`

Add an exported predicate that reuses the package's existing lenient heading rule:

```go
// HasUnreleasedSection reports whether content contains a "## " heading that
// is not a version header, using the same lenient rule as
// ExtractUnreleasedBullets (so ## Unreleased, ## WIP and ## Next all count).
// An empty file has none.
func HasUnreleasedSection(content []byte) bool {
	scanner := bufio.NewScanner(bytes.NewReader(content))
	for scanner.Scan() {
		line := scanner.Text()
		if isHeading(line) && !isVersionHeader(parseHeading(line)) {
			return true
		}
	}
	return false
}
```

Add table tests to `pkg/changelog/changelog_test.go` (`package changelog_test`): `## Unreleased` → true; `## WIP` → true; a preamble plus only `## v1.0.0` → false; `## 1.0.0` → false; an empty byte slice → false; a preamble-only file → false.

## 2. Read the marker — `pkg/steps_planning.go`

Change `resolveMaintainerConfig` to return the parsed config, so the caller can read `cfg.Changelog`:

```go
func (s *planningStep) resolveMaintainerConfig(
	ctx context.Context,
	owner, name, ref string,
) (cfg maintainerconfig.Config, fetchWarning string, err error)
```

Behaviour is otherwise unchanged:
- `ErrFileNotFound` → `(maintainerconfig.Config{}, "", nil)` (legitimate absent file, no warning).
- Any other fetch error → `(maintainerconfig.Config{}, "<warning>", nil)` (transport flakes degrade to defaults, as today).
- Parse error (including a non-boolean `release.changelogRewrite`) → `(maintainerconfig.Config{}, "", errors.Wrapf(ctx, err, "parse .maintainer.yaml"))`.

Update the doc comment's return description. Add a package constant:

```go
// changelogFromCommits is the .maintainer.yaml marker value that selects the
// commit-built release section instead of the hand-written ## Unreleased path.
const changelogFromCommits = "from-commits"
```

## 3. Reorder `Run` and select the path — `pkg/steps_planning.go`

The marker must be read before the changelog is validated (an opted-in repo has no `## Unreleased`). Move the `resolveMaintainerConfig` call to immediately after the `closeIfReleased` guard and before `s.fetcher.Fetch`, then:

```go
	cfg, configWarning, err := s.resolveMaintainerConfig(ctx, owner, name, ref)
	if err != nil {
		return s.failInvalidConfig(ctx, md, currentVersion, "release.changelogRewrite", err)
	}

	changelogBytes, err := s.fetcher.Fetch(ctx, owner, name, ref)
	// ... unchanged fetch-error handling ...

	fetchWarning := joinWarnings(configWarning, tagWarning)

	if cfg.Changelog == changelogFromCommits && !changelog.HasUnreleasedSection(changelogBytes) {
		return s.planFromCommits(
			ctx, md, owner, name, ref, effectiveVersion, changelogBytes, cfg, fetchWarning,
		)
	}

	// hand-written path, unchanged except that the flags now come from cfg:
	valid, reason, _ := changelog.ValidateUnreleased(changelogBytes)
	// ... unchanged ...
	changelogRewrite := cfg.Release.ChangelogRewrite
	allowMajorBump := cfg.Release.AllowMajorBump
	return s.runClassification(
		ctx, md, effectiveVersion, bullets, prefixStyle, originalBody,
		changelogRewrite, allowMajorBump, cachedBump, cachedReasoning, fetchWarning,
	)
```

Do NOT call the compare endpoint on the hand-written path. The condition is exactly `marker == "from-commits" && no non-version ## heading`: a marker plus an existing `## Unreleased` heading takes the hand-written path (and may escalate as P1 if it is not first).

Update `Run`'s doc comment to list the from-commits branch.

## 4. The from-commits planner — `pkg/steps_planning.go`

Add:

```go
func (s *planningStep) planFromCommits(
	ctx context.Context,
	md *agentlib.Markdown,
	owner, name, ref, currentVersion string,
	changelogBytes []byte,
	cfg maintainerconfig.Config,
	fetchWarning string,
) (*agentlib.Result, error)
```

Exact behaviour:

1. `cmp, err := s.tagsFetcher.CompareCommits(ctx, owner, name, currentVersion, ref)` — base is the effective current version, head is the task ref. On error return `&agentlib.Result{Status: agentlib.AgentStatusFailed, Message: fmt.Sprintf("compare commits %s...%s: %v", currentVersion, ref, err)}`. This is fail-closed; never fall through to the hand-written path.
2. If `cmp.BaseCommitSHA == ""`, return a failed result whose message names the missing `base_commit` SHA. Do not build a plan with an empty `FromCommit`.
3. `from := cmp.BaseCommitSHA`; `to := from`; if `len(cmp.Commits) > 0` then `to = cmp.Commits[len(cmp.Commits)-1].SHA` (the compare list is oldest-first).
4. If `cmp.TotalCommits > len(cmp.Commits)`, append to `fetchWarning` (via `joinWarnings`) the message `compare range truncated: total_commits=<n> returned_commits=<m>` and emit a `glog.Warningf`. Continue building the section from the returned commits.
5. `section := githubcommits.Build(cmp.Commits)`.
6. If `len(section.Entries) == 0`, publish `PlanOutput{Outcome: PlanOutcomeNothingToRelease, Bump: "none", CurrentVersion: currentVersion, Reason: "nothing to release: no releasable commits in range <from>...<to>", Bullets: section.Bullets, Dropped: section.Dropped, FromCommit: from, ToCommit: to}` through the shared terminal writer (requirement 5). Never call `semver.BumpVersion` with `"none"`.
7. `bump := githubcommits.ClassifyBump(section.Entries)`.
8. `majorAllowed := cfg.Release.AllowMajorBump || s.allowMajor`. If `bump == "major" && !majorAllowed`, return `s.escalate(ctx, md, escalation{reason: "breaking change requires release.allowMajorBump: true (or --allow-major) to cut a major release", preconditionFailed: PreconditionMajorBumpNotAllowed, currentVersion: currentVersion})`. Do not clamp to minor on this path.
9. `nextNumeric, err := semver.BumpVersion(ctx, currentVersion, bump)`. On error escalate with `PreconditionBadCurrentVersion`, mirroring `runClassification`.
10. `prefixStyle := changelog.InferHeaderPrefixStyle(changelogBytes)`.
11. Publish `PlanOutput{Outcome: PlanOutcomeReady, Bump: bump, CurrentVersion: currentVersion, NextVersion: nextNumeric, NextVersionHeader: "## " + prefixStyle + nextNumeric, HeaderPrefixStyle: prefixStyle, Bullets: section.Bullets, FromCommit: from, ToCommit: to, Dropped: section.Dropped, ChangelogRewrite: &cfg.Release.ChangelogRewrite, ConfigFetchWarning: fetchWarning}`. `Reasoning`, `OriginalUnreleased`, `RewriteNeeded` and `RewrittenUnreleased` stay at their zero values. Marshal with `agentlib.MarshalSectionTyped(ctx, "## Plan", output)`, `md.ReplaceSection(section)`, and return `Status: Done`, `NextPhase: string(domain.TaskPhaseExecution)`.

Do not call `s.runner` anywhere on this path. If `funlen` or `gocognit` trips, extract the output assembly into an unexported helper rather than adding a `//nolint`.

## 5. Shared terminal writer — `pkg/steps_planning.go`

Extract the `nothing_to_release` write so both the existing paths and the new one share one marshal/frontmatter site:

```go
func (s *planningStep) writeNothingToRelease(
	ctx context.Context,
	md *agentlib.Markdown,
	output PlanOutput,
) (*agentlib.Result, error) {
	section, err := agentlib.MarshalSectionTyped(ctx, "## Plan", output)
	if err != nil {
		return nil, errors.Wrap(ctx, err, "marshal ## Plan section (nothing_to_release)")
	}
	md.ReplaceSection(section)
	md.Frontmatter["status"] = "completed"
	md.Frontmatter["phase"] = "done"
	glog.V(2).Infof("planning: nothing to release — current=%s reason=%s", output.CurrentVersion, output.Reason)
	return &agentlib.Result{
		Status:    agentlib.AgentStatusDone,
		NextPhase: "done",
		Message:   output.Reason,
	}, nil
}
```

`publishNothingToRelease` keeps its signature and builds `PlanOutput{Outcome: PlanOutcomeNothingToRelease, Reason: reason, CurrentVersion: tag}` before delegating. Both existing callers (`closeIfReleased`, `handleValidationFailure`) keep their wording and behaviour; add the existing tag/commit `glog.V(2)` line in `publishNothingToRelease` before the delegate.

## 6. Tests — append to `pkg/steps_planning_test.go` (`package pkg_test`)

Add one top-level block `Describe("steps_planning changelog from-commits (spec 008)", func() { ... })`. Declare closure-local helpers:

```go
const baseSHA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

fromCommitsCommits := func() []githubtags.CompareCommit { /* the nine-commit graph below */ }

fromCommitsConfig := func(allowMajor bool) *mocks.MaintainerConfigFetcher {
	m := &mocks.MaintainerConfigFetcher{}
	val := "false"
	if allowMajor {
		val = "true"
	}
	m.FetchReturns([]byte("changelog: from-commits\nrelease:\n  allowMajorBump: "+val+"\n"), nil)
	return m
}

noUnreleasedChangelog := []byte("# Changelog\n\nAll notable changes.\n\n## v1.7.7\n\n- old\n")
```

The nine-commit graph (full 40-character SHAs, oldest-first):

| Commit | Full SHA | Parents | Message |
|---|---|---|---|
| C1 | `1111…` (40 ones) | `[baseSHA]` | `chore: bump deps` |
| C2 | `2222…` (40 twos) | `[C1]` | `feat: add alpha` |
| B1 | `3333…` (40 threes) | `[C2]` | `feat(ui): add beta` |
| B2 | `4444…` (40 fours) | `[B1]` | `fix: correct gamma` |
| B3 | `8888…` (40 eights) | `[B2]` | `feat: add epsilon` |
| M | `5555…` (40 fives) | `[C2, B3]` | `Merge pull request #12 from x/y` |
| C5 | `9999…` (40 nines) | `[M]` | `fix: skipped thing\n\nChangelog: skip` |
| C3 | `6666…` (40 sixes) | `[C5]` | `fix!: breaking delta` |
| C4 | `7777…` (40 sevens) | `[C3]` | `perf: speed up` |

`TotalCommits: 9`, `Status: "ahead"`, `BehindBy: intPtr(0)`, `BaseCommitSHA: baseSHA`.

Every from-commits test sets `fakeFetcher.FetchReturns(noUnreleasedChangelog, nil)` (the tests that exercise the hand-written path substitute a valid `## Unreleased` fixture). Every from-commits test uses `LatestSemverTagReturns("v1.7.7", nil)` (so the compare base is `v1.7.7`) and leaves `CommitSHAForTag` at its default `("", nil)`, which makes `closeIfReleased` skip its compare. Task `ref: master`.

1. **AC1 + AC4 + AC6 + AC10 — the happy path.** Config `fromCommitsConfig(true)`, compare returns the graph. Assert:
   - `plan.Outcome == pkg.PlanOutcomeReady`, `plan.Bump == "major"`, `plan.NextVersion == "2.0.0"`, `plan.NextVersionHeader == "## v2.0.0"`, `plan.HeaderPrefixStyle == "v"`.
   - `plan.Bullets` equals exactly:
     ```go
     []string{
         "**perf** — 7777777 speed up",
         "**fix** — 6666666 breaking delta",
         "**feat** — 3333333 add beta, 8888888 add epsilon",
         "**fix** — 4444444 correct gamma",
         "**feat** — 2222222 add alpha",
     }
     ```
   - `plan.Dropped == []string{"1111111 chore: bump deps"}`; no bullet contains `"chore"`, `"skipped thing"`, or `"Merge pull request"`.
   - `plan.FromCommit == baseSHA` and `plan.ToCommit == strings.Repeat("7", 40)` (C4's full SHA); assert both are exactly 40 characters.
   - `plan.Reasoning` is empty and `fakeRunner.RunCallCount() == 0`.
   - `tagsFetcher.CompareCommitsCallCount() == 1`; `_, _, _, base, head := tagsFetcher.CompareCommitsArgsForCall(0)`; `base == "v1.7.7"`, `head == "master"`.
   - `result.Status == agentlib.AgentStatusDone`, `result.NextPhase == "execution"`.
2. **AC8a — marker absent makes no compare.** Config `release:\n  autoRelease: true\n`, a valid `## Unreleased` changelog, LLM returns `minor`. Assert `plan.Outcome == ready`, `plan.FromCommit == ""`, `fakeRunner.RunCallCount() == 1`, `tagsFetcher.CompareCommitsCallCount() == 0`.
3. **AC8b — `hand-written` marker makes no compare.** Same as 2 with `changelog: hand-written`.
4. **AC8c — marker plus `## Unreleased` makes no compare.** Config `fromCommitsConfig(true)` but a valid `## Unreleased` changelog; assert `plan.Outcome == ready`, `plan.FromCommit == ""`, `fakeRunner.RunCallCount() == 1`, `tagsFetcher.CompareCommitsCallCount() == 0`.
5. **Zero admitted commits.** Compare returns only C1 (chore), `TotalCommits: 1`. Assert `plan.Outcome == pkg.PlanOutcomeNothingToRelease`, `plan.Bump == "none"`, `plan.Bullets` empty, `plan.Dropped == []string{"1111111 chore: bump deps"}`, `FromCommit`/`ToCommit` set, `result.Status == Done`, `result.NextPhase == "done"`, `md.Frontmatter["status"] == "completed"`, `md.Frontmatter["phase"] == "done"`, `fakeRunner.RunCallCount() == 0`.
6. **Major guard fails closed.** Config `fromCommitsConfig(false)`, breaking graph. Assert `plan.Outcome == pkg.PlanOutcomeNeedsInput`, `plan.PreconditionFailed == pkg.PreconditionMajorBumpNotAllowed`, `plan.Reason` contains `"allowMajorBump"`, `result.Status == agentlib.AgentStatusNeedsInput`, `assignee` is `""`, `previous_assignee == "github-releaser-agent"`, and `fakeRunner.RunCallCount() == 0`.
7. **Compare failure is fail-closed.** `CompareCommitsReturns(githubtags.CompareResult{}, stderrors.New("compare commits: status 404"))`. Assert `result.Status == agentlib.AgentStatusFailed`, `result.Message` contains `"v1.7.7"` and `"master"`, and the plan does not become `ready` (no `## Plan` ready block). `fakeRunner.RunCallCount() == 0`.
8. **Missing base_commit is fail-closed.** Compare returns the graph with `BaseCommitSHA: ""`. Assert `result.Status == Failed` and the message contains `"base_commit"`.
9. **Truncation is a warning, not a silent partial.** Compare returns two admitted commits with `TotalCommits: 300`. Assert `plan.Outcome == ready`, `plan.ConfigFetchWarning` contains `"truncated"` and both counts.
10. **ChangelogRewrite is the resolved config value.** With `release:\n  changelogRewrite: true\n` plus the marker, assert `plan.ChangelogRewrite != nil` and `*plan.ChangelogRewrite == true`, proving the field is carried even though the rewrite LLM never runs on this path.

Every existing test in `pkg/steps_planning_test.go` must still pass unchanged. The P1 escalation test's inline comment ("maintainerConfigFetcher ... never reached on P1 escalation") is now false because the config fetch moved earlier; update only that comment, not the assertions.

</requirements>

<constraints>
- The hand-written path must make no compare fetch. Its classification, rewrite, and escalation behaviour is unchanged; only the config fetch moved earlier so the marker can be read.
- The from-commits path is deterministic: no `s.runner` call, `Reasoning` empty.
- Compare failure and a missing `base_commit` fail closed; never fall back to the hand-written path.
- Zero admitted commits → `nothing_to_release` with `Bump: "none"`; never call `semver.BumpVersion` with `"none"`.
- `PlanOutput.Bullets` stays unprefixed; exactly one `- ` is added at execution render (prompt 5).
- Commit subjects are attacker-influenced: the render path must go through `githubcommits.Build`'s sanitizer; do not render raw messages here.
- The GitHub token must never appear in an error, a log line, or the section. `CompareCommits` errors carry the URL, not the header.
- Errors use `github.com/bborbe/errors` with context wrapping; logging is `glog` with `V(n)`-gated `Info` and `Warningf` for truncation/transport degradation.
- Keep `Run` and `planFromCommits` within the funlen budget (80 lines / 50 statements) and gocognit limit; extract helpers rather than adding `//nolint`.
- Do NOT touch `CHANGELOG.md` or `docs/` — prompt 6 owns them.
- Do NOT touch `pkg/steps_execution.go` — prompt 5 owns it.
- Do NOT commit — dark-factory handles git.
</constraints>

<verification>
Run from the repo root:

Do **not** run `make precommit`: Trivy cannot reach ghcr.io from this container, so it hangs and then exits non-zero. Run only the network-free chain below.

```
make test
go test ./pkg/ ./pkg/changelog/... -args -ginkgo.focus='from-commits|HasUnreleasedSection' -ginkgo.v
go test ./pkg/... -args -ginkgo.focus='Changelog|Compare|Plan' -ginkgo.v 2>&1 | tail -40
make ensure format generate test addlicense lint vet
```

Every package's sole test entry is `func TestSuite`; use `-ginkgo.focus`, not `-run`. Paste the focused output (the from-commits block plus the `HasUnreleasedSection` table), the tail of the broad focus run, and the final exit code of the last command. The network-dependent checks (`trivy`, `vulncheck`, `osv-scanner`) are not runnable in this container — they are verified on the host after merge. The command above must exit 0.
</verification>

<!-- Reviewer note (open question, not an executor step): the hand-written path clamps a disallowed major to minor in `runClassification`, while spec 008 § Failure Modes row 7 requires the from-commits path to fail closed. This prompt implements fail-closed for from-commits and leaves the hand-written clamp untouched. If the reviewer wants one policy for both paths, that is a separate change. -->

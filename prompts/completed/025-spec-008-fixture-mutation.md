---
status: completed
spec: [008-feat-changelog-from-commits]
summary: Added the recorded compare fixture and decode-plus-build golden test for the from-commits path, proved the four required mutations turn the suite red then restored the tree, and landed the single CHANGELOG entry plus README/CLAUDE.md documentation.
execution_id: github-releaser-agent-changelog-commits-exec-025-spec-008-fixture-mutation
dark-factory-version: v0.201.3
created: "2026-12-13T14:25:00Z"
queued: "2026-12-13T17:41:49Z"
started: "2026-12-13T20:26:29Z"
completed: "2026-12-13T20:29:07Z"
branch: dark-factory/feat-changelog-from-commits
---

<summary>
- A recorded GitHub compare payload becomes the end-to-end fixture for the new release path.
- One test decodes that payload through the real HTTP client and builds the section, so a JSON-tag or endpoint drift is caught.
- The test pins the exact generated section beside its expected text, which is the feature's primary evidence.
- Four deliberate mutations must each turn the suite red: removing the filter, the bucketing, the `Changelog: skip` handling, and the no-`## Unreleased` branch.
- The mutation evidence proves the tests would catch a regression in each of the four rules, not just pass on the happy path.
- The feature gets one CHANGELOG entry and a short documentation update so the new release mode is discoverable.
- The final `make ensure format generate test addlicense lint vet` is the acceptance gate.
</summary>

<objective>
Add the recorded compare fixture and a decode-plus-build golden test for the `changelog: from-commits` path, run the four required mutation checks, and land the single CHANGELOG entry and documentation update. This prompt closes the spec's evidence requirements (AC1, AC4, AC9, AC11) and is the last prompt in the sequence.
</objective>

<context>
Read `CLAUDE.md` for project conventions.

Read these files fully before starting:
- `pkg/githubcommits/githubcommits.go` — `Build`, `ParseSubject`, `HasSkipTrailer`, `ClassifyBump`, `Section`.
- `pkg/githubcommits/githubcommits_test.go` — the existing `Build` test and its nine-commit graph; the fixture test must agree with it.
- `pkg/githubtags/tags.go` — `CompareCommits`, `CompareCommit`, `CompareResult` (prompt 1).
- `pkg/githubtags/tags.go` — `NewHTTPTagsFetcher` reads `GITHUB_API_BASE_URL`, which is how this test points the real client at the `httptest` server. (`export_test.go`'s `NewHTTPTagsFetcherForTest` is not visible from `package githubcommits_test`.)
- `pkg/githubtags/tags_test.go` — the `httptest` + `githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster")` construction.
- `pkg/steps_planning.go` — the `cfg.Changelog == changelogFromCommits && !changelog.HasUnreleasedSection(...)` branch (mutation 4).
- `CHANGELOG.md` — the preamble and the newest `## v0.13.0` heading; `## Unreleased` does not exist yet.
- `README.md` — the `## How it works` list (steps 1-6).
- `CLAUDE.md` — the `## Architecture` list and `## Key Design Decisions`.
- `docs/dod.md` — the `## Unreleased` placement rule and the changelog-entry format.

Reference docs (in-container paths):
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-testing-guide.md`
- `/home/node/.claude/plugins/marketplaces/coding/docs/changelog-guide.md`
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-precommit.md`

## Inlined reference rules (the reference script is not available at runtime)

- Admission regex: `^(feat|fix|perf|revert)(\([^)]*\))?(!)?:\s+(.*)$` (closed set, case-sensitive, whitespace required after the colon).
- `Changelog:` trailer with a comma/newline-separated, case-insensitive, trimmed value `skip` suppresses the commit; a body line containing `skip` does not.
- Bucketing per PR: merge commits on the first-parent line contribute `M^1..M^2 --no-merges`; a non-merge commit directly on the line is its own bucket; a catch-all catches leftovers. Buckets newest-first, commits oldest-first, types `feat, fix, perf, revert`, one bullet per (bucket, type).
- Render: `- **<type>** — <shorthash> <subject>[, <shorthash> <subject>…]`.
</context>

<requirements>

## 1. Recorded fixture — `pkg/githubcommits/testdata/compare-from-commits.json`

Create the directory and file with exactly this payload (the nine-commit graph used by the unit tests; `commits` is oldest-first, the last element is the head):

```json
{
  "status": "ahead",
  "ahead_by": 9,
  "behind_by": 0,
  "total_commits": 9,
  "base_commit": {"sha": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
  "commits": [
    {
      "sha": "1111111111111111111111111111111111111111",
      "parents": [{"sha": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}],
      "commit": {"message": "chore: bump deps"}
    },
    {
      "sha": "2222222222222222222222222222222222222222",
      "parents": [{"sha": "1111111111111111111111111111111111111111"}],
      "commit": {"message": "feat: add alpha"}
    },
    {
      "sha": "3333333333333333333333333333333333333333",
      "parents": [{"sha": "2222222222222222222222222222222222222222"}],
      "commit": {"message": "feat(ui): add beta"}
    },
    {
      "sha": "4444444444444444444444444444444444444444",
      "parents": [{"sha": "3333333333333333333333333333333333333333"}],
      "commit": {"message": "fix: correct gamma"}
    },
    {
      "sha": "8888888888888888888888888888888888888888",
      "parents": [{"sha": "4444444444444444444444444444444444444444"}],
      "commit": {"message": "feat: add epsilon"}
    },
    {
      "sha": "5555555555555555555555555555555555555555",
      "parents": [
        {"sha": "2222222222222222222222222222222222222222"},
        {"sha": "8888888888888888888888888888888888888888"}
      ],
      "commit": {"message": "Merge pull request #12 from x/y"}
    },
    {
      "sha": "9999999999999999999999999999999999999999",
      "parents": [{"sha": "5555555555555555555555555555555555555555"}],
      "commit": {"message": "fix: skipped thing\n\nChangelog: skip"}
    },
    {
      "sha": "6666666666666666666666666666666666666666",
      "parents": [{"sha": "9999999999999999999999999999999999999999"}],
      "commit": {"message": "fix!: breaking delta"}
    },
    {
      "sha": "7777777777777777777777777777777777777777",
      "parents": [{"sha": "6666666666666666666666666666666666666666"}],
      "commit": {"message": "perf: speed up"}
    }
  ]
}
```

Do not reformat the messages; the `\n\nChangelog: skip` trailer must survive decoding.

## 2. Decode-plus-build golden test — `pkg/githubcommits/from_commits_fixture_test.go`

Create `package githubcommits_test`. Read the fixture with `os.ReadFile("testdata/compare-from-commits.json")`, serve it from an `httptest.NewServer` whose handler writes `Content-Type: application/json`, set `GITHUB_API_BASE_URL` to `server.URL` for the duration of the test (`GinkgoT().Setenv("GITHUB_API_BASE_URL", server.URL)`), then construct the fetcher with `githubtags.NewHTTPTagsFetcher("test-token", githubapimetrics.New(prometheus.NewRegistry(), "test", "test-cluster"))` — `NewHTTPTagsFetcher` reads the base URL from `GITHUB_API_BASE_URL` at construction (`pkg/githubtags/tags.go:113`, `apiBaseFromEnv`). Call `fetcher.CompareCommits(ctx, "owner", "repo", "v1.7.7", "master")`, then `githubcommits.Build(got.Commits)`.

Assert:
- `got.Status == "ahead"`, `got.TotalCommits == 9`, `got.BaseCommitSHA == "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"`, `len(got.Commits) == 9`.
- `got.Commits[0].Message == "chore: bump deps"` and `got.Commits[6].Message` contains `"Changelog: skip"` (the nested message decoded, not just the subject).
- `section.Bullets` equals exactly:

```go
[]string{
	"**perf** — 7777777 speed up",
	"**fix** — 6666666 breaking delta",
	"**feat** — 3333333 add beta, 8888888 add epsilon",
	"**fix** — 4444444 correct gamma",
	"**feat** — 2222222 add alpha",
}
```

- `section.Dropped == []string{"1111111 chore: bump deps"}`.
- `len(section.Entries) == 6` and `githubcommits.ClassifyBump(section.Entries) == "major"`.
- The merge (`5555555`), the skip (`9999999`) and the chore (`1111111`) appear in no bullet.

Name the test so `-ginkgo.focus='from-commits fixture'` selects it.

This is the AC1/AC4 evidence: paste the generated section beside the expected text in the result.

## 3. Mutation runs (AC9)

Each mutation must make the focused test fail. Before each mutation, copy the target file to `/tmp` (`cp <file> /tmp/<name>.bak`); after recording the failure, restore it (`cp /tmp/<name>.bak <file>`) and confirm with `cmp <file> /tmp/<name>.bak`. Do all four in sequence, restoring each before the next.

⚠️ If a focused run prints `Ran 0 of N Specs`, the focus no longer matches the spec text — that is a green run that proves nothing. Never record it as mutation evidence; fix the focus and re-run.

1. **Remove the filter.** In `pkg/githubcommits/githubcommits.go`, make `ParseSubject` return `(Entry{Type: "feat", Subject: subject}, true)` before the regex check. Run `go test ./pkg/githubcommits/... -args -ginkgo.focus='ParseSubject'`. The `chore`/`Feat`/`feat:x` table entries must fail. Paste the red output.
2. **Remove the bucketing.** In `Build`, render every non-merge commit in a single bucket instead of walking the first-parent line (e.g. replace the bucket computation with one slice of all non-merge commits). Run `go test ./pkg/githubcommits/... -args -ginkgo.focus='from-commits fixture'`. The expected five-bullet section must fail. Paste the red output.
3. **Remove the skip handling.** Make `HasSkipTrailer` return `false` immediately. Run `go test ./pkg/githubcommits/... -args -ginkgo.focus='HasSkipTrailer|skip|from-commits fixture'`. The skip table entries and the golden section must fail. Paste the red output.
4. **Remove the no-`## Unreleased` branch.** In `pkg/steps_planning.go`, change the condition to `cfg.Changelog == changelogFromCommits` (drop `&& !changelog.HasUnreleasedSection(changelogBytes)`). Run `go test ./pkg/ -args -ginkgo.focus='marker plus'`. Both `plan.Outcome == ready` and `CompareCommitsCallCount() == 0` must turn red — the default mock returns an empty `BaseCommitSHA`, so the plan fails before the call count is reached. Paste the red output.

After all four are restored, run `make test` to prove the tree is green again.

## 4. CHANGELOG — `CHANGELOG.md`

`## Unreleased` does not exist. Create it below the preamble block (after the "adheres to Semantic Versioning" line) and above `## v0.13.0`, per `docs/dod.md`. Exactly one bullet:

```
- feat(planning): a repo declaring `changelog: from-commits` in `.maintainer.yaml` now builds its release section from the commit range when no `## Unreleased` heading exists. Planning fetches GitHub's compare range, admits only conventional `feat`/`fix`/`perf`/`revert` subjects (suppressing a `Changelog: skip` trailer), buckets entries per merged PR, and records the full `from_commit`/`to_commit` SHAs and any dropped subjects on the plan. Execution inserts the new `## vX.Y.Z` section above the newest version heading, or after the preamble when none exists. The hand-written `## Unreleased` path is unchanged and makes no compare fetch
```

Do not add a second bullet. Do not rename an existing heading.

## 5. Documentation — `README.md` and `CLAUDE.md`

- `README.md`: after the `## How it works` numbered list (before the protected-branch paragraph), add one paragraph:

  `A repo that declares `changelog: from-commits` in `.maintainer.yaml` and has no `## Unreleased` heading instead builds the release section from the commit range: conventional `feat`/`fix`/`perf`/`revert` subjects, bucketed per merged PR, with `Changelog: skip` respected. Planning is deterministic on this path and makes no LLM call; the section is inserted above the newest version heading.`

- `CLAUDE.md` `## Architecture`: add one line after the `pkg/changelog/` line:

  `- `pkg/githubcommits/` — the deterministic `changelog: from-commits` builder (subject filter, `Changelog:` trailer, first-parent merge buckets, bullet rendering).`

- `CLAUDE.md` `## Key Design Decisions`: add one bullet after the containment-closure bullet:

  `- **From-commits changelogs** — a repo declaring `changelog: from-commits` with no `## Unreleased` heading builds its section from GitHub's compare range. Planning is deterministic on this path (no LLM call); a breaking commit without `release.allowMajorBump` escalates instead of silently cutting a minor; execution inserts the section above the newest version heading.`

Do not edit the existing `Major-bump guard` bullet in this prompt.

## 6. Final gate

Run the full suite and `make ensure format generate test addlicense lint vet` after the mutations are restored and the docs/changelog are written. The network-dependent checks (`trivy`, `vulncheck`, `osv-scanner`) are not runnable in this container — they are verified on the host after merge. The command above must exit 0.

</requirements>

<constraints>
- The fixture is data, not code; it carries no license header.
- The golden test must traverse the real decode path (`CompareCommits` over `httptest`), not hand-construct `CompareResult`.
- The four mutations are temporary and must be restored; `cmp` proves each restore. Do not leave a mutation in the tree.
- CHANGELOG: exactly one bullet under `## Unreleased`; the prefix is `feat:`, which is a minor bump.
- The `## Unreleased` section goes below the preamble and above `## v0.13.0`, never between `# Changelog` and the preamble.
- Do not restructure unrelated README/CLAUDE.md content.
- Errors use `github.com/bborbe/errors` with context wrapping; logging is `glog`.
- Do NOT commit — dark-factory handles git.
- Existing tests must still pass.
</constraints>

<verification>
Run from the repo root:

Do **not** run `make precommit`: Trivy cannot reach ghcr.io from this container, so it hangs and then exits non-zero. Run only the network-free chain below.

```
go test ./pkg/githubcommits/... -args -ginkgo.focus='from-commits fixture' -ginkgo.v
make test
grep -c 'from_commit\|to_commit' pkg/plan_output.go   # expect 2
make ensure format generate test addlicense lint vet
```

Every package's sole test entry is `func TestSuite`; use `-ginkgo.focus`, not `-run`. Paste, in this order:
1. the four red mutation outputs (each naming the removed behaviour),
2. the restored `make test` result,
3. the fixture golden test output with the generated section and its expected text,
4. the `grep -c` result (must print `2`),
5. the final exit code of the last command and the tail of its output.

`make ensure format generate test addlicense lint vet` must exit 0 (AC11).
</verification>

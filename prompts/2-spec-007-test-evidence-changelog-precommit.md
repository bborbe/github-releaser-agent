---
status: draft
spec: [007-bug-ai-review-infra-error-vs-content-failure]
created: "2026-12-13T19:50:00Z"
branch: dark-factory/bug-ai-review-infra-error-vs-content-failure
---

<summary>
- The pre-existing fail-closed test is confirmed gone; no fixture still asserts the old `UnexpectedFileChange = true` behaviour.
- The changelog is left untouched: the fix is already recorded under the released `v0.12.4` section, so a new `## Unreleased` block would duplicate it and cut a spurious patch release.
- The full precommit gate is green.
- Every spec evidence grep returns its expected value.
- No production or test behaviour changes in this prompt; it is the verification tail of the spec.
</summary>

<objective>
Close out the spec: confirm the old fail-closed fixture is absent (AC (e)), record and verify the changelog decision (AC (f) — see the open question below), and prove `make precommit` exits 0 (AC (g)). This prompt changes no behaviour; it is the gate that certifies the work from prompt 1.
</objective>

<context>
Read `CLAUDE.md` for project conventions.

Read these files fully before changing anything:
- `pkg/steps_ai_review_test.go` — confirm the `Context("infra-error vs content-failure (spec 007)")` fixtures from prompt 1 are present and the old fail-closed fixture is gone.
- `CHANGELOG.md` — read the top through `## v0.12.4`. The fix is already recorded under `## v0.12.4` (released), not under an `## Unreleased` heading.
- `.maintainer.yaml` — note `release.autoRelease: true`. Any `## Unreleased` block this repo carries is cut into a release by an instance of itself post-merge.

Reference docs (in-container paths):
- `/home/node/.claude/plugins/marketplaces/coding/docs/changelog-guide.md`
- `/home/node/.claude/plugins/marketplaces/coding/docs/definition-of-done.md`
- `/home/node/.claude/plugins/marketplaces/coding/docs/git-workflow.md`
- `/workspace/docs/dod.md`
</context>

<requirements>

## 1. Confirm the old fail-closed fixture is gone (AC (e))

Run:

```
grep -c 'CommittedFiles error sets UnexpectedFileChange=true' pkg/steps_ai_review_test.go
```

It MUST print `0`. The old fixture asserted the behaviour this spec removes; prompt 1 replaced it with `CommittedFilesErrorYieldsInfraError`. If the count is not `0`, delete the stale `It` block (and its `Expect(review.Checks.UnexpectedFileChange).To(BeTrue())` assertion) and re-run the focused spec from prompt 1 to confirm the replacement still passes.

## 2. Changelog decision (AC (f))

<!-- OPEN QUESTION for the human auditor: spec AC (f) asks for a new `## Unreleased` entry, but this fix is already recorded under the released `## v0.12.4` section, and `.maintainer.yaml` sets `release.autoRelease: true`. Adding a duplicate `## Unreleased` bullet for an already-released fix would cut a spurious patch release. This prompt therefore does NOT add `## Unreleased` and treats AC (f) as satisfied by the existing v0.12.4 entry. If the auditor requires a literal `## Unreleased` heading, this is the line to revisit. -->

Do NOT add a `## Unreleased` section and do NOT edit `CHANGELOG.md`. The fix is already recorded under `## v0.12.4`:

```
- fix: report an unreadable `ai_review` evidence source (missing workdir, `git diff-tree` failure, unreadable CHANGELOG) as `overall: "infra_error"` with an `infra_error` field and an empty `failed_checks`, instead of a content verdict (`UnexpectedFileChange` / `Faithfulness`); an infra error outranks a content failure, and the LLM-unreachable path stays `unknown`
```

Verify that entry is present and names the infra distinction:

```
grep -A 1 '^## v0.12.4' CHANGELOG.md | grep -ci 'infra'     # >= 1
grep -n '^## Unreleased' CHANGELOG.md                        # no output (0 lines)
grep -n '^## ' CHANGELOG.md | head -1                        # prints `## v0.13.0`
```

If any of these disagree with the statement above (for example an `## Unreleased` block already exists), STOP and report the discrepancy in your summary rather than inventing a changelog change.

## 3. Full gate (AC (g))

Run `make precommit` from the repo root and confirm exit code 0. If a target fails, fix only that target and re-run only it, then run `make precommit` once more. Per `CLAUDE.md`, a non-zero `make precommit` exit means the prompt is failed — never report success on a non-zero exit.

## 4. Final evidence sweep

Run every spec evidence grep and confirm the expected value (all git-free; the environment masks `.git`):

```
grep -n 'CommittedFilesErrorYieldsInfraError' pkg/steps_ai_review_test.go           # >= 1
grep -n 'UnreadableChangelogYieldsInfraError' pkg/steps_ai_review_test.go           # >= 1
grep -n 'LLMUnreachableStaysUnknown' pkg/steps_ai_review_test.go                    # >= 1
grep -n 'InfraErrorWinsOverContentFailure' pkg/steps_ai_review_test.go              # >= 1
grep -c 'CommittedFiles error sets UnexpectedFileChange=true' pkg/steps_ai_review_test.go   # 0
grep -n '^## Unreleased' CHANGELOG.md                                               # no output
```

</requirements>

<constraints>
- Do NOT add or modify `CHANGELOG.md`. The fix is already released under `## v0.12.4`; a duplicate entry would cut a spurious patch.
- Do NOT change production behaviour or any fixture in this prompt — prompt 1 owns all of that. This prompt verifies and gates only.
- Do NOT commit — dark-factory handles git.
- Do NOT run any bare `git` command; the container's `.git` is masked.
- Do NOT run `docker`, `kubectl`, `gh`, `dark-factory`, or `scripts/*.sh`; the container has none of them.
- Errors use `github.com/bborbe/errors` with context wrapping; logging is `glog` `V(n)`.
- Existing tests must still pass.
</constraints>

<verification>
Run from the repo root:

```
make precommit
grep -c 'CommittedFiles error sets UnexpectedFileChange=true' pkg/steps_ai_review_test.go
grep -n 'CommittedFilesErrorYieldsInfraError' pkg/steps_ai_review_test.go
grep -n 'UnreadableChangelogYieldsInfraError' pkg/steps_ai_review_test.go
grep -n 'LLMUnreachableStaysUnknown' pkg/steps_ai_review_test.go
grep -n 'InfraErrorWinsOverContentFailure' pkg/steps_ai_review_test.go
grep -A 1 '^## v0.12.4' CHANGELOG.md | grep -ci 'infra'
```

`make precommit` must exit 0. The old-test count must be `0`; the four fixture greps must each return a line; the changelog grep must return `>= 1`. Paste the exit code and the grep output in your summary.
</verification>

---
status: prompted
approved: "2026-12-09T22:01:59Z"
generating: "2026-12-13T18:33:59Z"
prompted: "2026-12-13T18:54:09Z"
branch: dark-factory/bug-ai-review-infra-error-vs-content-failure
---

## Summary

- `ai_review` reports "I could not read the evidence" as "the evidence is bad". A missing/unreadable workdir makes `git diff-tree HEAD` exit 128 and the CHANGELOG read hit ENOENT, and both failures are written into **content** fields: `unexpected_file_change: true` and `failed_checks: [UnexpectedFileChange, Faithfulness]`.
- The written `## Review` JSON already carries `overall: "unknown"`, but `notesFor` renders the same `failed checks: UnexpectedFileChange, Faithfulness` string a genuine content rejection gets, so the operator is told the agent made unexpected file changes and its CHANGELOG bullets misrepresent the diff — neither is true.
- The `CommittedFiles` error path fails **closed to `true`** (`UnexpectedFileChange = true` plus `CheckUnexpectedFileChange` in `failed_checks`), a deliberate Spec 059 prompt 4 guard against a git blip hiding an unexpected file. That guard conflates "the diff could not be read" with "the diff contains unexpected files".
- Fix: introduce an **infrastructure-error** outcome distinct from a content-check failure. An unreadable evidence source produces `overall: "infra_error"` with an `infra_error` field naming what could not be read, an empty `failed_checks`, and `unexpected_file_change: false`. A content-check failure keeps today's shape exactly.
- Scope: the **classification** half only. Recovering from a missing workdir (reading the evidence from the remote) is a separate spec; this one makes the failure honest.

## Problem

The review step's two evidence-reading checks — the unexpected-file-change diff and the faithfulness CHANGELOG read — depend on a local checkout at `/tmp/github-releaser-<task-uuid>/`. When that checkout is absent (a cross-pod hop: each phase is a separate K8s Job, so `/tmp` does not survive), `git diff-tree HEAD` exits 128 and `os.ReadFile` hits ENOENT. Both checks then record a **content** verdict: `checkUnexpectedFileChange` fails closed to `UnexpectedFileChange = true` and appends `CheckUnexpectedFileChange`; `checkFaithfulness` returns `OverallUnknown` but still appends `CheckFaithfulness`; `rollupVerdict` sets `approved: false`; and `notesFor` renders `failed checks: UnexpectedFileChange, Faithfulness`. The operator reads a quality rejection where the truth is an infrastructure fault. This is the same class as [[Releaser Reports Success Without Verifying the Remote Tag]]: a pipeline that misreports its own result cannot be promoted to fully autonomous.

## Reproduction

Read-only source probe plus the recorded incident. The source is the evidence for the mechanism; the incident log is the evidence for the shape.

```bash
# Source, at origin/master (8b87b26, v0.12.3):
grep -n 'func (s \*aiReviewStep) checkUnexpectedFileChange' pkg/steps_ai_review.go   # 1319
grep -n 'CommittedFiles error' pkg/steps_ai_review.go                                # 1333
grep -n 'func rollupVerdict' pkg/steps_ai_review.go                                  # 1477
grep -n 'func (s \*aiReviewStep) notesFor' pkg/steps_ai_review.go                    # 1465
```

Verbatim incident log, 2026-09-18, `bborbe/notification-controller` merge `73172dae`, release task id `7df1f06f-…`:

```
I0918 09:07:35 steps_ai_review.go:757] ai_review: check=UnexpectedFileChange result=false: CommittedFiles error: git diff-tree HEAD: exit status 128
W0918 09:07:35 steps_ai_review.go:826] ai_review: read CHANGELOG failed: open /tmp/github-releaser-7df1f06f-7423-54b4-96e4-60b68b49e902/CHANGELOG.md: no such file or directory
{"Status":"failed","NextPhase":"human_review","Message":"failed checks: UnexpectedFileChange, Faithfulness"}
```

The written `## Review` on that task: `approved: false`, `overall: "unknown"`, `checks.unexpected_file_change: true`, `checks.faithfulness_ok: false`, `failed_checks: [UnexpectedFileChange, Faithfulness]`.

`overall: "unknown"` is already correct in the artifact — the defect is that `notesFor` and `failed_checks` render the infra cause as content-check names, and that `UnexpectedFileChange` is set to `true` when the diff could not be read at all.

## Expected vs Actual

| | |
|---|---|
| **Expected** | When the evidence cannot be read, the review reports an **infrastructure error**: `overall: "infra_error"`, an `infra_error` field naming the unreadable input, `failed_checks` empty, `unexpected_file_change: false`, and `notes` reading `infra error: <what was unreadable>`. A genuine content failure is unchanged. |
| **Actual** | `checkUnexpectedFileChange` (`pkg/steps_ai_review.go:1319-1336`) sets `checks.UnexpectedFileChange = true` and appends `CheckUnexpectedFileChange` on any `CommittedFiles` error; `checkFaithfulness` (`:1382`) appends `CheckFaithfulness` on an unreadable workdir or CHANGELOG; `rollupVerdict` (`:1477`) sets `OverallFail`/`approved: false` whenever `failed_checks` is non-empty, overriding to `OverallUnknown` only when faithfulness is unknown; `notesFor` (`:1465`) renders `"failed checks: " + join(failed_checks)` unconditionally. |

## Why this is a bug

The review block's own vocabulary says the commit touched unexpected files and the CHANGELOG bullets misrepresent the diff. On a run whose workdir was absent, neither statement was ever evaluated — the step could not read the diff or the CHANGELOG. That is not a missing feature; it is a report that contradicts the evidence the step actually had. The Spec 059 guard ("fail closed so a git blip cannot hide an unexpected file") is a legitimate safety choice for a **content** verdict, but it is applied to a condition in which no diff exists to judge, so the guard's own purpose — alerting a human to a real file change — is defeated by the noise it generates.

## Goal

An unreadable-evidence condition produces a verdict class distinct from a content-check failure: the `## Review` records `overall: "infra_error"`, names the unreadable input in a dedicated field, leaves `failed_checks` empty, and never sets `unexpected_file_change: true`. A genuine content failure — an actually unexpected file, a real faithfulness drift — produces exactly today's verdict. The operator-facing message for the infra case names the missing evidence, never `failed checks: UnexpectedFileChange, Faithfulness`.

## Non-goals

- **Do NOT recover from a missing workdir.** Reading the evidence from the remote (fix shape (b)) is a separate spec. This spec makes the failure honest; it does not make it rare.
- **Do NOT re-enable the structural checks** (`TagExists`, `TagAtExpectedSHA`, `ChangelogHeaderRewritten`) on the pre-push path — disabled deliberately (`pkg/steps_ai_review.go:229-237`), untouched.
- **Do NOT change the LLM-unreachable semantics.** An unreachable faithfulness LLM stays `OverallUnknown`; this spec adds a sibling infra class for unreadable *evidence*, not a replacement for the LLM class.
- **Do NOT add a new result outcome or error-category value.** The `## Result` contract is unchanged; only `## Review` gains an optional field.
- **Do NOT touch the shared agent library.** The fix is in this repo's review step only.
- **Do NOT add a retry, a second read, or a new timeout.**

## Acceptance Criteria

- [ ] **(a) A `CommittedFiles` error yields the infra-error outcome, not a content verdict.** A Ginkgo spec named `CommittedFilesErrorYieldsInfraError` runs the review step with a real on-disk workdir and `fakeOps.CommittedFilesReturns(nil, err)`, and asserts `review.Overall == pkg.OverallInfraError`, `review.InfraError` is non-empty and names the unreadable diff, `review.Checks.UnexpectedFileChange == false`, `review.FailedChecks` does not contain `pkg.CheckUnexpectedFileChange`, and `review.Notes` contains `infra error`. Evidence: file content (grep + assertion) plus a recorded red run — all parts required. (i) `grep -c 'CommittedFilesErrorYieldsInfraError' pkg/steps_ai_review_test.go` returns ≥1. (ii) The named block carries the assertions: `grep -A 15 'CommittedFilesErrorYieldsInfraError' pkg/steps_ai_review_test.go | grep -c 'UnexpectedFileChange'` returns ≥1 and those lines contain `BeFalse`, and `grep -A 15 'CommittedFilesErrorYieldsInfraError' pkg/steps_ai_review_test.go | grep -c 'InfraError'` returns ≥1, so a named-but-empty `It` fails this AC. (iii) **Revert probe**: restoring the fail-closed `checks.UnexpectedFileChange = true` line makes exactly that named spec fail; record the failing output in the prompt's final summary (`.dark-factory.yaml` sets `pr: false`) and carry it into the parent task's `# Progress`. The existing fixture at `pkg/steps_ai_review_test.go:861` asserts the opposite today (`UnexpectedFileChange == true`, line 908), so the new assertion cannot pass pre-fix. `make test` exits 0.
- [ ] **(b) The operator-facing message names the missing evidence, never the content checks.** The same named spec asserts `review.Notes` contains `infra error` and does **not** contain `UnexpectedFileChange` or `Faithfulness`. Evidence: file content (grep + assertion, discriminating) — `grep -A 15 'CommittedFilesErrorYieldsInfraError' pkg/steps_ai_review_test.go | grep -c 'infra error'` returns ≥1, and `grep -A 15 'CommittedFilesErrorYieldsInfraError' pkg/steps_ai_review_test.go | grep -c 'failed checks'` returns 0. Today the rendered note is exactly `failed checks: UnexpectedFileChange, Faithfulness`, so both clauses discriminate.
- [ ] **(c) An unreadable CHANGELOG yields the infra-error outcome.** A Ginkgo spec named `UnreadableChangelogYieldsInfraError` runs the review step with a workdir that exists but whose `CHANGELOG.md` is absent, and asserts `review.Overall == pkg.OverallInfraError` and `review.FailedChecks` does not contain `pkg.CheckFaithfulness`. Evidence: file content (grep + assertion) — the name is absent from the tree today; `grep -A 15 'UnreadableChangelogYieldsInfraError' pkg/steps_ai_review_test.go | grep -c 'CheckFaithfulness'` returns ≥1 and those lines contain `NotTo`. `make test` exits 0.
- [ ] **(d) Control — an unreachable faithfulness LLM still reports `OverallUnknown`, not the infra class.** A Ginkgo spec named `LLMUnreachableStaysUnknown` runs the review step with a readable workdir and `fakeRunner.RunReturns(nil, err)`, and asserts `review.Overall == pkg.OverallUnknown`. Evidence: file content (grep + assertion) — the name is absent today; the assertion stops the laziest implementation ("treat every error as infra") from collapsing the LLM-unreachable class into the new one. `make test` exits 0.
- [ ] **(e) The pre-existing fail-closed test is rewritten, not preserved.** `pkg/steps_ai_review_test.go:861` (`"CommittedFiles error sets UnexpectedFileChange=true and appends CheckUnexpectedFileChange"`) is replaced by AC (a)'s fixture; the old assertion `Expect(review.Checks.UnexpectedFileChange).To(BeTrue())` at line 908 no longer exists. Evidence: file content (grep) — `grep -c 'CommittedFiles error sets UnexpectedFileChange=true' pkg/steps_ai_review_test.go` returns 0 after the change (1 today).
- [ ] **(f) `CHANGELOG.md` gains a `## Unreleased` entry.** One bullet naming the infra-vs-content distinction. Evidence: file content (grep) — `grep -n '^## Unreleased' CHANGELOG.md` returns exactly one line, `grep -n '^## ' CHANGELOG.md | head -1` prints that same line number, and `grep -A 3 '^## Unreleased' CHANGELOG.md | grep -ci 'infra'` returns ≥1 (an empty heading fails).
- [ ] **(g) `make precommit` exits 0.** Evidence: exit code.
- [ ] **(h) Precedence — an infra error outranks a content failure.** A Ginkgo spec named `InfraErrorWinsOverContentFailure` runs the review step where the diff is readable and shows an unexpected file (a genuine content failure) while the CHANGELOG is unreadable (an infra error), and asserts `review.Overall == pkg.OverallInfraError`. Evidence: file content (grep + assertion) — the name is absent today; `grep -A 15 'InfraErrorWinsOverContentFailure' pkg/steps_ai_review_test.go | grep -c 'OverallInfraError'` returns ≥1. `make test` exits 0.

Scenario coverage: none added. The behaviour is reached at the step boundary with the git ops and Claude runner faked — in-process, no cluster, no network. The runtime proof (an induced missing-workdir run on dev) is the parent task's Definition of Done, not this spec's.

## Verification

### Container-executable (runs inside the YOLO container at prompt time)

```bash
make precommit                                                                     # exit 0
make test                                                                          # exit 0

grep -n 'CommittedFilesErrorYieldsInfraError' pkg/steps_ai_review_test.go          # ≥1
grep -n 'UnreadableChangelogYieldsInfraError' pkg/steps_ai_review_test.go          # ≥1
grep -n 'LLMUnreachableStaysUnknown' pkg/steps_ai_review_test.go                   # ≥1
grep -n 'InfraErrorWinsOverContentFailure' pkg/steps_ai_review_test.go             # ≥1
grep -c 'CommittedFiles error sets UnexpectedFileChange=true' pkg/steps_ai_review_test.go   # 0
grep -n '^## Unreleased' CHANGELOG.md                                              # exactly one line
grep -n '^## ' CHANGELOG.md | head -1                                              # the same line
```

### Operator-executable (runs on the host after PR merge, spec verification ladder)

```bash
# After the induced missing-workdir run, read the release task page the step wrote:
grep -n '"overall"' "<release task file>"                # "overall": "infra_error"
grep -n 'infra error' "<release task file>"              # notes name the unreadable input
grep -n '"unexpected_file_change"' "<release task file>" # false
```

Deployment and the induced run are the parent task's Definition of Done, matching spec 004's split.

## Desired Behavior

1. **A new verdict class exists.** `ReviewOutput.Overall` may be `OverallInfraError = "infra_error"`, distinct from `pass`, `fail`, and `unknown`. `ReviewOutput` gains an optional `InfraError string` (`json:"infra_error,omitempty"`) naming what could not be read.
2. **`checkUnexpectedFileChange` reports an unreadable diff as an error, never as a content verdict.** On a `CommittedFiles` error it returns the error and leaves `checks.UnexpectedFileChange` at its initial value (`false`), appending nothing to `failed_checks`.
3. **`checkFaithfulness` distinguishes unreadable evidence from an unreachable LLM.** An **empty** `result.Workdir` keeps today's `OverallUnknown` (unchanged). A **non-empty** workdir whose CHANGELOG is missing or unextractable returns the infra error. An LLM call or parse failure still returns `OverallUnknown`. On the infra path `checks.FaithfulnessOK` stays `false` — the check genuinely could not verify — but the verdict class is infra, not content, and `failed_checks` carries no content-check name.
4. **`rollupVerdict` rolls the infra class up to `OverallInfraError`.** The precedence is explicit: `infra_error > unknown > fail > pass`. When an infra error is present, `overall = OverallInfraError` and `approved = false`, **regardless of `failed_checks`** — an infra error outranks a content failure recorded by a check that did run. The existing `OverallFail`/`OverallUnknown` branches are otherwise unchanged.
5. **`notesFor` renders the infra cause, not the content checks.** With an infra error, `notes` reads `infra error: <the underlying error>`; with `failed_checks` only, it keeps today's `failed checks: <names>`.
6. **A content failure is unchanged.** An actually unexpected file still sets `unexpected_file_change: true` and appends `CheckUnexpectedFileChange`; a real faithfulness drift still fails; `overall: "fail"` and `approved: false` are unchanged.
7. **The task message names the missing evidence.** Because `finishNotApproved` writes `output.Notes` into `## Result`, the operator-facing message for the infra case is the `infra error: ...` text, not the content-check list.
8. **The changelog records the fix** under a newly created `## Unreleased` section.

## Constraints

- **The stable check-name literals are frozen.** `CheckFaithfulness`, `CheckUnexpectedFileChange`, `CheckPush`, `CheckImage`, `CheckRelease` are asserted verbatim by spec AC 15 (`pkg/steps_ai_review.go:53-60`); do not rename them.
- **The `## Review` JSON is extended, never broken.** The new `infra_error` field is optional (`omitempty`); every existing consumer of `## Review` keeps working. No existing field is removed or repurposed.
- **The `ReviewOutput.Overall` doc comment is updated** (`pkg/steps_ai_review.go:207-218`) to list `OverallInfraError` alongside `pass`/`fail`/`unknown`, per `docs/dod.md`'s exported-type doc-comment rule.
- **The structural checks stay disabled on the pre-push path.** Their comment block (`pkg/steps_ai_review.go:229-237`) is untouched.
- **The LLM-unreachable path stays `OverallUnknown`.** This spec adds a sibling class; it does not replace or reclassify `OverallUnknown`.
- **One infra error per run.** The first unreadable evidence wins; no accumulation, no retry, no second read.
- **The existing fail-closed test is rewritten, not preserved.** `pkg/steps_ai_review_test.go:860` asserts exactly the behaviour this spec removes; leaving it untouched makes `make test` fail, which is the intended signal.
- **Existing test conventions hold.** Ginkgo v2 / Gomega, Counterfeiter fakes, no live network, no live Claude calls.
- **Errors** use `github.com/bborbe/errors` with context wrapping; **logging** is `glog` `V(n)`; no token reaches a log line (`git.RedactToken`).

## Assumptions

- **`result.Workdir` is non-empty but nonexistent on the incident path.** The path is deterministic (`filepath.Join(os.TempDir(), "github-releaser-"+taskID)`), so the empty-string short-circuit does not fire; `CommittedFiles` errors on the nonexistent path. Verified from source (`pkg/steps_execution.go:230`, `pkg/steps_ai_review.go:1325-1336`) and the incident log.
- **`overall: "unknown"` is already written on the incident artifact.** The fix keys off the same data model rather than adding new state; `OverallUnknown` stays reachable through the LLM path.
- **No consumer in this repo enumerates the `Overall` set exhaustively.** The only `switch` on an `overall` value is `pkg/prompts/prompts.go:415`, and it validates the LLM response type, not `ReviewOutput`. The external task-page consumer is unverified, but it already receives `unknown` on incident artifacts. A new value is additive.
- **`finishNotApproved` writes `output.Notes` into `## Result`.** Verified at `pkg/steps_ai_review.go:469-473` (`notApprovedFailureMessage` returns `output.Notes` for the non-superseded row).

## Failure Modes

| Trigger | Expected behavior | Detection / Recovery |
|---|---|---|
| Workdir absent (cross-pod hop) → `CommittedFiles` errors | `overall: "infra_error"`, `infra_error` names the unreadable diff, `unexpected_file_change: false`, `failed_checks` empty, notes `infra error: ...` | Detection: `grep -n '"overall"' <task file>` shows `infra_error`; `grep -n 'infra error' <task file>` names the input. Recovery: re-trigger the task; the re-run writes a fresh `## Review` (the recovery-from-remote fix is the follow-up spec) |
| Workdir present, CHANGELOG unreadable → `os.ReadFile` ENOENT | Same infra class; `infra_error` names the CHANGELOG | Detection: notes text. Recovery: re-run |
| Faithfulness LLM unreachable | `overall: "unknown"` unchanged; no infra field | Detection: `overall: unknown` with empty `per_entry`. Recovery: re-run |
| Genuine unexpected file in the diff | `unexpected_file_change: true`, `failed_checks` contains `CheckUnexpectedFileChange`, `overall: "fail"` | Detection: `UnexpectedFiles` lists the path. Recovery: the task parks at `human_review` as today; the operator reviews the listed path |
| Genuine faithfulness drift | `overall: "fail"`, `failed_checks` contains `CheckFaithfulness` | Detection: `per_entry` names the entry. Recovery: the task parks at `human_review` as today; the operator reviews `per_entry` |
| Both an infra error and a content failure in one run | Infra class wins (it means the content checks could not be trusted); `infra_error` is recorded | Detection: `overall: "infra_error"`. Recovery: re-run; the content verdict is not recorded for a run whose evidence was unreadable |
| Crash between the read error and the `## Review` write | No review block written; the task keeps its prior phase | Detection: page unchanged after a crash. Recovery: re-run — reads are side-effect free |

## Security / Abuse

The change reads two paths it already read — `result.Workdir` (`os.TempDir`-rooted, `#nosec G304`) and `<workdir>/CHANGELOG.md` — and introduces no new path, no new input, and no new external call; the existing `#nosec G304` rationale is unchanged. The only new output is an error string in `## Review`, built from the underlying `os`/git error, which names a local temp path and never a token (the token is redacted upstream by `git.RedactToken`).

## Suggested Decomposition

| # | Prompt focus | Covers DBs | Covers ACs | Depends on |
|---|---|---|---|---|
| 1 | The infra verdict class: `OverallInfraError` + `InfraError` field, `checkUnexpectedFileChange` / `checkFaithfulness` / `rollupVerdict` / `notesFor` threading, and the `CommittedFilesErrorYieldsInfraError` + `UnreadableChangelogYieldsInfraError` + `LLMUnreachableStaysUnknown` + `InfraErrorWinsOverContentFailure` fixtures | 1-7 | (a), (b), (c), (d), (h) | — |
| 2 | Rewrite the pre-existing fail-closed test, `CHANGELOG.md` `## Unreleased`, `make precommit` green | 8 | (e), (f), (g) | prompt 1 |

Rationale: prompt 1 is the behavioural core and carries the decision table — splitting it from its fixtures would make the class untestable. Prompt 2 is the tail: the old test cannot be removed until the new behaviour exists, and the changelog can only be honest once the code is in.

## Do-Nothing Option

Every missing-workdir occurrence keeps telling the operator a correct release failed a content review. The cost is not the release (the recovery path exists, and the follow-up spec removes the dependency) — it is the operator's trust in the signal. A pipeline whose rejection means "maybe quality, maybe infrastructure" cannot be promoted to fully autonomous, which is exactly the parent goal's blocker. Doing nothing also leaves the Spec 059 fail-closed guard firing on a condition it was never designed to judge, so its real signal — an unexpected file in a readable diff — is buried under noise.

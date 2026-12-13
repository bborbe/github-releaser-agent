---
spec: ["007-bug-ai-review-infra-error-vs-content-failure"]
status: draft
created: "2026-12-13T19:40:00Z"
---

<!--
REVIEWER NOTE (for /dark-factory:audit-prompt — not an operator instruction):

VERIFIED against the working tree on 2026-12-13. The production half of spec 007
is ALREADY PRESENT and matches every requirement below:

  - `OverallPass/OverallFail/OverallUnknown/OverallInfraError` const block at
    `pkg/steps_ai_review.go:46-51`.
  - `InfraError string `json:"infra_error,omitempty"`` on `ReviewOutput`
    (`:229`) and the `Overall` doc comment listing `OverallInfraError`
    (`:208-229`).
  - `Run` threads `firstNonNilError(unexpectedInfraErr, faithfulnessInfraErr)`
    into `rollupVerdict` and `notesFor` (`:384-411`).
  - `checkUnexpectedFileChange` returns
    `errors.Wrapf(ctx, err, "ai_review: CommittedFiles")` and leaves
    `UnexpectedFileChange` false (`:1346-1354`).
  - `checkFaithfulness` returns infra errors for an unreadable CHANGELOG /
    unextractable section (`:1413-1433`) and keeps `OverallUnknown` for
    LLM/parse errors (`:1437-1449`).
  - `rollupVerdict` returns `OverallInfraError, false` when `infraErr != nil`
    (`:1503-1508`).
  - `notesFor(failedChecks, infraErr)` renders `"infra error: " + err.Error()`
    (`:1483-1490`).

So requirements 1-7 are a VERIFY-AND-REPAIR contract: confirm each shape,
change nothing that already matches.

THE ONE GENUINE GAP is the test evidence window. The four named Ginkgo specs
exist at `pkg/steps_ai_review_test.go:865-998`, but each puts ~30 lines of setup
before its assertions. Against the current tree the spec's evidence greps return:

  AC (a)(ii)  grep -A 15 'CommittedFilesErrorYieldsInfraError' | grep -c 'UnexpectedFileChange'  => 0  (want >=1)
  AC (a)(ii)  ... | grep -c 'BeFalse'                                                            => 0  (want >=1)
  AC (a)(ii)  ... | grep -c 'InfraError'                                                         => 1  (ok)
  AC (b)      ... | grep -c 'infra error'                                                        => 1  (ok, but only the It TITLE)
  AC (b)      ... | grep -c 'failed checks'                                                      => 0  (ok)
  AC (c)      grep -A 15 'UnreadableChangelogYieldsInfraError' | grep -c 'CheckFaithfulness'     => 0  (want >=1)
  AC (c)      ... | grep -c 'NotTo'                                                              => 1  (ok)
  AC (h)      grep -A 15 'InfraErrorWinsOverContentFailure' | grep -c 'OverallInfraError'        => 0  (want >=1)

Requirement 8 compacts the four fixtures so the discriminating assertions
themselves land inside the `-A 15` window.

Do NOT add a `## Unreleased` changelog entry here. `CHANGELOG.md` has no
`## Unreleased`; the fix is already released under `## v0.12.4` (line 14). That
is a deliberate, recorded deviation from the letter of spec AC (f), justified in
prompt 2 (`.maintainer.yaml` `release.autoRelease: true` would cut a spurious
patch from a duplicate entry).
-->

# Classify unreadable review evidence as an infrastructure error, not a content failure

<summary>
- A release whose review cannot read its evidence now says so, instead of blaming the commit's contents.
- A missing workdir or an unreadable CHANGELOG produces an "infrastructure error" verdict.
- The review JSON gains an optional field naming exactly what could not be read.
- The list of failed content checks stays empty in that case.
- The "unexpected file change" flag stays false when the diff was never read.
- A genuine unexpected file or a real changelog drift still fails exactly as today.
- An unreachable language model still reports "unknown", not the new class.
- An infrastructure error outranks a content failure recorded in the same run.
- The operator-facing message names the missing evidence, never the content-check list.
- Four named tests prove all of the above, compacted so the spec's evidence greps actually pass.
</summary>

<objective>
Give the `ai_review` step a verdict class for "the evidence could not be read" that is distinct from "a content check failed". The production behaviour is already in the tree: when `CommittedFiles` errors or the workdir's `CHANGELOG.md` cannot be read, the step writes `overall: "infra_error"` with a non-empty `infra_error` field, an empty `failed_checks`, and `unexpected_file_change: false`; a genuine content failure and an unreachable faithfulness LLM keep today's verdicts. Verify that contract and rewrite the four Ginkgo fixtures so the discriminating assertions sit inside the spec's `grep -A 15` evidence window.
</objective>

<context>
Read `/workspace/CLAUDE.md` for project conventions.

Read these files fully BEFORE making changes:
- `/workspace/specs/in-progress/007-bug-ai-review-infra-error-vs-content-failure.md` — the spec. Its Desired Behavior section is the contract; its Failure Modes table, Constraints, and Acceptance Criteria are normative.
- `/workspace/pkg/steps_ai_review.go` — the file under contract. Read in particular: the `Overall*` constants, the `Check*` constants, `ReviewOutput` (the `Overall` doc comment and the `InfraError` field), `aiReviewStep.Run` (the section that calls both checks and builds `ReviewOutput`), `checkUnexpectedFileChange`, `checkFaithfulness`, `notesFor`, `rollupVerdict`, `firstNonNilError`, and `infraErrorText`. Read the structural-check disable comment block in `Run` — it must stay untouched.
- `/workspace/pkg/steps_ai_review_test.go` — the existing suite. Note the closure helpers `runStep` (returns `(*agentlib.Result, *agentlib.Markdown)`), `taskWithResult(commitSHA, tag, outcome, workdir string) string`, `extractReview(md *agentlib.Markdown) *pkg.ReviewOutput`, `stubFaithfulLLM`, the `var` block declaring `fakeClient *mocks.ReviewClient`, `fakeRunner *mocks.ClaudeRunnerMock`, `fakeOps *mocks.GitOps`, and the default `BeforeEach` inside `Describe("Run")` that calls `stubFaithfulLLM("- feat: add foo\n")`.
- `/workspace/pkg/git/` — the `GitOps` interface whose `CommittedFiles` method is faked in tests.

Reference docs (in-container paths):
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-testing-guide.md`
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-error-wrapping-guide.md`
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-doc-best-practices.md`
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-logging-guide.md`
</context>

<requirements>

Treat the code shapes below as the contract. Read the current implementation first; where it already matches, leave it alone. Where it differs, bring it into line.

## 1. Verdict constants — `/workspace/pkg/steps_ai_review.go`

The `Overall` value set must be exactly:

```go
const (
	OverallPass       = "pass"
	OverallFail       = "fail"
	OverallUnknown    = "unknown"
	OverallInfraError = "infra_error"
)
```

The stable check-name literals (`CheckFaithfulness`, `CheckUnexpectedFileChange`, `CheckPush`, `CheckImage`, `CheckRelease`) must not be renamed — spec AC 15 asserts them verbatim.

## 2. `ReviewOutput` gains an optional infra field

`ReviewOutput` must carry, alongside the existing fields:

```go
	// Overall is the rolled-up semantic verdict: OverallPass |
	// OverallFail | OverallUnknown | OverallInfraError.
	//   - OverallInfraError: a check could not read the evidence it
	//                     needs (missing workdir, unreadable CHANGELOG,
	//                     git diff failure). Approved is false, InfraError
	//                     names the unreadable input, and FailedChecks
	//                     carries no content-check name. Precedence:
	//                     infra_error > unknown > fail > pass.
	Overall string `json:"overall"`

	// InfraError names the evidence a check could not read, when
	// Overall == OverallInfraError. Empty otherwise.
	InfraError string `json:"infra_error,omitempty"`
```

The new field is optional (`omitempty`). No existing field may be removed or repurposed. The `ReviewOutput.Overall` doc comment must list `OverallInfraError` alongside `pass`/`fail`/`unknown`, per `/workspace/docs/dod.md`'s exported-type doc-comment rule.

## 3. `checkUnexpectedFileChange` reports an unreadable diff as an error

Signature (unchanged):

```go
func (s *aiReviewStep) checkUnexpectedFileChange(
	ctx context.Context,
	checks *ReviewChecks,
	result *ResultOutput,
	failedChecks *[]string,
) ([]string, error)
```

Behavior:
- Empty `result.Workdir` → return `nil, nil` (short-circuit unchanged).
- `s.ops.CommittedFiles(ctx, result.Workdir)` returns an error → log at `glog.V(2)` that the check was skipped because the diff was unreadable, and return `nil, errors.Wrapf(ctx, err, "ai_review: CommittedFiles")`.
- On that error path, `checks.UnexpectedFileChange` MUST remain at its initial value (`false`) and nothing may be appended to `failedChecks`.
- A readable diff that contains a file outside `expected` (CHANGELOG.md + `plugin.DetectManifests` results) still sets `checks.UnexpectedFileChange = true`, appends `CheckUnexpectedFileChange`, and returns the diff — exactly as today.

## 4. `checkFaithfulness` distinguishes unreadable evidence from an unreachable LLM

Signature (unchanged):

```go
func (s *aiReviewStep) checkFaithfulness(
	ctx context.Context,
	plan *PlanOutput,
	result *ResultOutput,
	checks *ReviewChecks,
	failedChecks *[]string,
) (string, []FaithfulnessVerdict, error)
```

Behavior:
- Empty `result.Workdir` → unchanged: `checks.FaithfulnessOK = false`, append `CheckFaithfulness`, return `OverallUnknown, nil, nil`.
- Non-empty workdir whose `<workdir>/CHANGELOG.md` cannot be read (keep the existing `// #nosec G304` rationale on the `os.ReadFile` line) → log a warning that the read failed, set `checks.FaithfulnessOK = false`, and return `"", nil, errors.Wrapf(ctx, err, "ai_review: read CHANGELOG")`. Do NOT append `CheckFaithfulness`.
- `changelog.ExtractSectionBody` fails on readable content → same infra treatment: `checks.FaithfulnessOK = false`, return `"", nil, errors.Wrapf(ctx, err, "ai_review: extract section body")`. Do NOT append `CheckFaithfulness`.
- `s.runner.Run` errors, or `prompts.ParseFaithfulnessResponse` errors → unchanged: `checks.FaithfulnessOK = false`, append `CheckFaithfulness`, return `OverallUnknown, nil, nil`.
- A parsed response with `resp.Overall == OverallPass` → unchanged pass path; otherwise unchanged fail path.

## 5. `Run` threads the first infra error into the output

In `aiReviewStep.Run`, after both checks:

```go
	unexpected, unexpectedInfraErr := s.checkUnexpectedFileChange(
		ctx, &checks, result, &failedChecks,
	)
	faithfulnessOverall, perEntry, faithfulnessInfraErr := s.checkFaithfulness(
		ctx, plan, result, &checks, &failedChecks,
	)
	infraErr := firstNonNilError(unexpectedInfraErr, faithfulnessInfraErr)
	overall, approved := rollupVerdict(faithfulnessOverall, failedChecks, infraErr)

	output := ReviewOutput{
		Approved:        approved,
		Checks:          checks,
		Notes:           s.notesFor(failedChecks, infraErr),
		PerEntry:        perEntry,
		Overall:         overall,
		InfraError:      infraErrorText(infraErr),
		UnexpectedFiles: unexpected,
		FailedChecks:    failedChecks,
	}
```

`firstNonNilError(errs ...error) error` returns the first non-nil error. `infraErrorText(err error) string` returns `""` for nil and `err.Error()` otherwise. One infra error per run: the first unreadable evidence wins; no accumulation, no retry, no second read.

## 6. `rollupVerdict` precedence

```go
func rollupVerdict(
	faithfulnessOverall string,
	failedChecks []string,
	infraErr error,
) (overall string, approved bool)
```

- `infraErr != nil` → return `OverallInfraError, false`, regardless of `failedChecks` and `faithfulnessOverall`. Precedence is explicit: `infra_error > unknown > fail > pass`.
- Otherwise, keep today's logic exactly: start `OverallPass, true`; set `OverallFail, false` when `len(failedChecks) > 0 || faithfulnessOverall == OverallUnknown`; then override `overall = OverallUnknown` when `faithfulnessOverall == OverallUnknown`.

## 7. `notesFor` renders the infra cause

```go
func (s *aiReviewStep) notesFor(failedChecks []string, infraErr error) string
```

- `infraErr != nil` → `"infra error: " + infraErr.Error()`.
- no failed checks → `"all checks passed"`.
- otherwise → `"failed checks: " + strings.Join(failedChecks, ", ")` (unchanged).

Because `finishHumanReview` writes `output.Notes` into the returned `Result.Message` and `finishNotApproved`/`notApprovedFailureMessage` writes it into `## Result`, the operator-facing message for the infra case is the `infra error: ...` text.

## 8. Compact the four Ginkgo fixtures so the spec's `-A 15` greps pass — `/workspace/pkg/steps_ai_review_test.go`

The four specs exist at `Context("infra-error vs content-failure (spec 007)")` but their assertions sit ~30 lines after the `It` name (setup first), so the spec's `grep -A 15` probes fail. Replace the ENTIRE existing `Context("infra-error vs content-failure (spec 007)")` block (all four `It` blocks inside it, and nothing outside it) with the block below. It introduces two helper closures that keep each `It` body short so the discriminating assertions fall within the first 15 lines after the name. Match the surrounding indentation (the `Context` sits at two tabs inside the enclosing `Describe("Run")`). Leave the explanatory comment immediately above the `Context` in place.

```go
		Context("infra-error vs content-failure (spec 007)", func() {
			// newInfraWorkdir creates a temp workdir. withChangelog
			// controls whether CHANGELOG.md is written: false simulates a
			// workdir whose CHANGELOG is unreadable (infra).
			newInfraWorkdir := func(withChangelog bool) string {
				workdir, err := os.MkdirTemp("", "ai-review-test-")
				Expect(err).NotTo(HaveOccurred())
				DeferCleanup(func() { _ = os.RemoveAll(workdir) })
				if withChangelog {
					Expect(os.WriteFile(
						filepath.Join(workdir, "CHANGELOG.md"),
						[]byte("## v1.0.0\n\n- feat\n"),
						0o600,
					)).To(Succeed())
				}
				return workdir
			}

			// runInfraCase stubs the release client, sets the committed-files
			// outcome, optionally overrides the faithfulness LLM with an
			// error, runs the step, asserts the terminal result, and returns
			// the extracted ReviewOutput.
			runInfraCase := func(
				workdir string,
				committed []string,
				committedErr error,
				llmErr error,
			) *pkg.ReviewOutput {
				fakeClient.TagExistsReturns("abc123", nil)
				fakeClient.ResolveTagCommitReturns("abc123", nil)
				fakeClient.FetchChangelogReturns(
					[]byte("## v1.0.0\n\n- feat\n"),
					nil,
				)
				fakeOps.CommittedFilesReturns(committed, committedErr)
				if llmErr != nil {
					fakeRunner.RunReturns(nil, llmErr)
				}
				result, md := runStep(taskWithResult("abc123", "v1.0.0", "released", workdir))
				Expect(result.Status).To(Equal(agentlib.AgentStatusFailed))
				Expect(result.NextPhase).To(Equal("human_review"))
				review := extractReview(md)
				Expect(review.Approved).To(BeFalse())
				return review
			}

			It(
				"CommittedFilesErrorYieldsInfraError: unreadable diff is an infra error, not a content verdict",
				func() {
					review := runInfraCase(
						newInfraWorkdir(true),
						nil,
						errors.New("git diff-tree HEAD: exit status 128"),
						nil,
					)
					Expect(review.Overall).To(Equal(pkg.OverallInfraError))
					Expect(review.InfraError).NotTo(BeEmpty())
					Expect(review.Checks.UnexpectedFileChange).To(BeFalse())
					Expect(review.FailedChecks).NotTo(ContainElement(pkg.CheckUnexpectedFileChange))
					Expect(review.Notes).To(ContainSubstring("infra error"))
					Expect(review.Notes).NotTo(ContainSubstring("UnexpectedFileChange"))
					Expect(review.Notes).NotTo(ContainSubstring("Faithfulness"))
				},
			)

			It(
				"UnreadableChangelogYieldsInfraError: an unreadable CHANGELOG is an infra error",
				func() {
					review := runInfraCase(
						newInfraWorkdir(false),
						[]string{"CHANGELOG.md"},
						nil,
						nil,
					)
					Expect(review.Overall).To(Equal(pkg.OverallInfraError))
					Expect(review.InfraError).NotTo(BeEmpty())
					Expect(review.FailedChecks).NotTo(ContainElement(pkg.CheckFaithfulness))
					Expect(review.Notes).To(ContainSubstring("infra error"))
				},
			)

			It(
				"LLMUnreachableStaysUnknown: an unreachable LLM is still OverallUnknown, not infra",
				func() {
					review := runInfraCase(
						newInfraWorkdir(true),
						[]string{"CHANGELOG.md"},
						nil,
						errors.New("claude unavailable"),
					)
					Expect(review.Overall).To(Equal(pkg.OverallUnknown))
					Expect(review.InfraError).To(BeEmpty())
				},
			)

			It(
				"InfraErrorWinsOverContentFailure: an infra error outranks a content failure",
				func() {
					review := runInfraCase(
						newInfraWorkdir(false),
						[]string{"CHANGELOG.md", "extra.go"},
						nil,
						nil,
					)
					Expect(review.Overall).To(Equal(pkg.OverallInfraError))
					Expect(review.Checks.UnexpectedFileChange).To(BeTrue())
					Expect(review.FailedChecks).To(ContainElement(pkg.CheckUnexpectedFileChange))
				},
			)
		})
```

Notes on the rewrite:
- `errors` is the stdlib `errors` package, already imported. `pkg`, `os`, `filepath`, and `agentlib` are already imported.
- `newInfraWorkdir(false)` returns a directory that exists but has no `CHANGELOG.md` — the unreadable-CHANGELOG infra path.
- `runInfraCase` asserts `result.Status == failed`, `NextPhase == human_review`, and `review.Approved == false` for all four cases. This holds because `taskWithResult` omits `clone_url`/`ref`/`tag`, so `finishNotApproved` sees `Consulted == false` and routes through `finishHumanReview`, which returns `Status: agentlib.AgentStatusFailed, NextPhase: human_review`.
- In the `CommittedFilesErrorYieldsInfraError` case the default `BeforeEach` `stubFaithfulLLM` keeps the LLM path passing, so the only failure is the unreadable diff.
- In `InfraErrorWinsOverContentFailure`, `extra.go` is a genuine content failure (`UnexpectedFileChange=true`, `CheckUnexpectedFileChange` in `FailedChecks`) that is still recorded, but the missing CHANGELOG is an infra error and wins the rollup.
- Do NOT assert `NotTo(ContainSubstring("failed checks"))` on the notes: that literal would land inside the `-A 15` window and make AC (b)'s `grep -c 'failed checks'` return 1. The `UnexpectedFileChange`/`Faithfulness` negative assertions express the same intent per the spec's AC (b) wording.
- Keep the assertions in the order shown: the ones the AC greps probe must be within the first 15 lines after the name. Do not insert blank lines or comments between `func() {` and the last assertion.
- If `golines`/`gofmt` wraps a line, that is fine as long as the assertions stay within 15 lines of the name; verify with the greps in `<verification>`.

## Self-check before finishing

Re-run every command in `<verification>` and confirm the expected count. Walk spec ACs (a), (b), (c), (d), (h) against the rewritten fixtures and confirm each named spec asserts the property the AC names.
</requirements>

<constraints>
- Do NOT recover from a missing workdir or read evidence from the remote — that is a separate spec.
- Do NOT re-enable the structural checks (`TagExists`, `TagAtExpectedSHA`, `ChangelogHeaderRewritten`) on the pre-push path; their disable comment block stays untouched.
- Do NOT change the LLM-unreachable semantics: an unreachable faithfulness LLM stays `OverallUnknown`.
- Do NOT add a new result outcome or error-category value; only `## Review` gains an optional field.
- Do NOT touch the shared agent library.
- Do NOT add a retry, a second read, or a new timeout.
- The stable check-name literals are frozen; do not rename them.
- The `## Review` JSON is extended, never broken: the new field is `omitempty` and no existing field is removed or repurposed.
- One infra error per run: the first unreadable evidence wins.
- Errors use `github.com/bborbe/errors` with context wrapping; logging is `glog` with `V(n)` gating; no token may reach a log line (`git.RedactToken`).
- Do NOT add a `## Unreleased` changelog entry in this prompt — the fix is already recorded under `## v0.12.4` (see prompt 2).
- Do NOT commit — dark-factory handles git.
- Existing tests must still pass.
</constraints>

<verification>
Run `make test` — must exit 0.

Then run the spec's discriminating greps. Every line must match the expected count:

```bash
# AC (a)(i) — the named spec exists
grep -c 'CommittedFilesErrorYieldsInfraError' pkg/steps_ai_review_test.go          # >= 1
# AC (a)(ii) — UnexpectedFileChange asserted false within the window
grep -A 15 'CommittedFilesErrorYieldsInfraError' pkg/steps_ai_review_test.go | grep -c 'UnexpectedFileChange'   # >= 1
grep -A 15 'CommittedFilesErrorYieldsInfraError' pkg/steps_ai_review_test.go | grep -c 'BeFalse'                # >= 1
grep -A 15 'CommittedFilesErrorYieldsInfraError' pkg/steps_ai_review_test.go | grep -c 'InfraError'             # >= 1
# AC (b) — notes name the infra cause and not the content checks
grep -A 15 'CommittedFilesErrorYieldsInfraError' pkg/steps_ai_review_test.go | grep -c 'infra error'            # >= 1
grep -A 15 'CommittedFilesErrorYieldsInfraError' pkg/steps_ai_review_test.go | grep -c 'failed checks'          # 0
# AC (c) — unreadable CHANGELOG yields infra, not CheckFaithfulness
grep -n 'UnreadableChangelogYieldsInfraError' pkg/steps_ai_review_test.go          # >= 1
grep -A 15 'UnreadableChangelogYieldsInfraError' pkg/steps_ai_review_test.go | grep -c 'CheckFaithfulness'     # >= 1
grep -A 15 'UnreadableChangelogYieldsInfraError' pkg/steps_ai_review_test.go | grep -c 'NotTo'                  # >= 1
# AC (d) — LLM unreachable stays unknown
grep -n 'LLMUnreachableStaysUnknown' pkg/steps_ai_review_test.go                   # >= 1
# AC (h) — infra outranks content failure
grep -n 'InfraErrorWinsOverContentFailure' pkg/steps_ai_review_test.go             # >= 1
grep -A 15 'InfraErrorWinsOverContentFailure' pkg/steps_ai_review_test.go | grep -c 'OverallInfraError'        # >= 1
```

Revert probe (spec AC (a)(iii)): temporarily replace the `CommittedFiles` error return in `checkUnexpectedFileChange` with the old fail-closed lines

```go
		checks.UnexpectedFileChange = true
		*failedChecks = append(*failedChecks, CheckUnexpectedFileChange)
		return nil, nil
```

run `make test`, confirm `CommittedFilesErrorYieldsInfraError` fails, record the failing output in your completion report, then restore the exact original line

```go
		return nil, errors.Wrapf(ctx, err, "ai_review: CommittedFiles")
```

and re-run `make test` to confirm it is green again. Do not leave the temporary edit in place.
</verification>

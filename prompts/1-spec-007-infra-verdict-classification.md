---
status: draft
spec: [007-bug-ai-review-infra-error-vs-content-failure]
created: "2026-12-13T19:50:00Z"
branch: dark-factory/bug-ai-review-infra-error-vs-content-failure
---

<summary>
- An unreadable evidence source in `ai_review` is reported as an infrastructure fault, not as a content rejection.
- The `## Review` block can carry `overall: "infra_error"` and a dedicated `infra_error` field naming what could not be read.
- A git-diff failure no longer claims the commit touched unexpected files.
- An unreadable CHANGELOG no longer claims the changelog bullets are unfaithful.
- A genuine content failure (a real unexpected file, a real faithfulness drift) keeps exactly today's verdict shape.
- An unreachable faithfulness LLM still reports `overall: "unknown"`, not the new infra class.
- When both an infra fault and a content failure occur in one run, the infra fault wins.
- The four behavioural fixtures are compacted so their discriminating assertions sit inside the spec's evidence window.
- The production behaviour already matches this spec; the work is to verify each shape and fix the test evidence.
</summary>

<objective>
Make the `ai_review` step's four infra-vs-content fixtures satisfy the spec's discriminating evidence windows while confirming the production classification is present and correct. The production code (`OverallInfraError`, `InfraError`, `checkUnexpectedFileChange`, `checkFaithfulness`, `rollupVerdict`, `notesFor`, `firstNonNilError`, `infraErrorText`) is expected to already be in the tree — verify each shape, implement only what is genuinely missing, and rewrite the fixtures so `grep -A 15 '<fixture name>'` includes their load-bearing assertions.
</objective>

<context>
Read `CLAUDE.md` for project conventions.

Read these files fully before changing anything:
- `pkg/steps_ai_review.go` — the review step. The relevant anchors: the const block near the top (`OverallPass`, `OverallFail`, `OverallUnknown`, `OverallInfraError`, `CheckFaithfulness`, `CheckUnexpectedFileChange`); `type ReviewChecks`; `type ReviewOutput` (the `Overall` doc comment and the `InfraError string \`json:"infra_error,omitempty"\`` field); `func (s *aiReviewStep) Run` (the section that calls the two checks, computes `firstNonNilError`, calls `rollupVerdict`, and builds the `ReviewOutput` literal); `checkUnexpectedFileChange`; `checkFaithfulness`; `notesFor`; `rollupVerdict`; `firstNonNilError`; `infraErrorText`.
- `pkg/steps_ai_review_test.go` — the Ginkgo suite. Read the helper definitions in the outer `Describe("AIReviewStep")` scope: `taskWithResult`, `runStep`, `stubFaithfulLLM`, `extractReview`, and the `Describe("Run")` `BeforeEach` that pre-creates `tmpDir`, calls `setupReleasedWorkdir(tmpDir)`, and calls `stubFaithfulLLM("- feat: add foo\n")`. The fixtures you will rewrite live in `Context("infra-error vs content-failure (spec 007)")`.

Reference docs (in-container paths):
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-testing-guide.md`
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-error-wrapping-guide.md`
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-doc-best-practices.md`
- `/home/node/.claude/plugins/marketplaces/coding/docs/definition-of-done.md`
- `/workspace/docs/dod.md`

Background: on a cross-pod hop the deterministic workdir `/tmp/github-releaser-<uuid>/` is absent, so `git diff-tree HEAD` exits 128 and `os.ReadFile(<workdir>/CHANGELOG.md)` hits ENOENT. The spec makes those two failures report an infrastructure fault instead of a content verdict. The `## Review` JSON is only extended (`infra_error` is `omitempty`); no existing field is removed or repurposed.
</context>

<requirements>

## 1. Confirm the production classification (do not rewrite what already matches)

Read `pkg/steps_ai_review.go` and confirm each of the following. If a shape is present and matches, leave it untouched. If (and only if) a shape is missing or differs, implement exactly as described. Record in your final summary which shapes you confirmed vs changed.

a. **New verdict constant.** The const block declares `OverallInfraError = "infra_error"` alongside `OverallPass = "pass"`, `OverallFail = "fail"`, `OverallUnknown = "unknown"`. The stable check-name literals `CheckFaithfulness = "Faithfulness"` and `CheckUnexpectedFileChange = "UnexpectedFileChange"` are unchanged.

b. **New optional field.** `ReviewOutput` carries `InfraError string \`json:"infra_error,omitempty"\`` and the `Overall` doc comment lists `OverallInfraError` among `pass`/`fail`/`unknown`, stating the precedence `infra_error > unknown > fail > pass`.

c. **`checkUnexpectedFileChange` reports an unreadable diff as an error, never a content verdict.** On `s.ops.CommittedFiles(ctx, result.Workdir)` error it logs at `V(2)`, returns `nil, errors.Wrapf(ctx, err, "ai_review: CommittedFiles")`, leaves `checks.UnexpectedFileChange` at `false`, and appends nothing to `failedChecks`. The genuine-unexpected-file branch (`!isSubsetIncludingChangelog`) still sets `checks.UnexpectedFileChange = true`, appends `CheckUnexpectedFileChange`, and returns the diff. An empty `result.Workdir` still short-circuits to `nil, nil`.

d. **`checkFaithfulness` distinguishes unreadable evidence from an unreachable LLM.**
   - Empty `result.Workdir` → sets `checks.FaithfulnessOK = false`, appends `CheckFaithfulness`, returns `OverallUnknown, nil, nil` (unchanged).
   - Non-empty workdir whose `CHANGELOG.md` read fails → sets `checks.FaithfulnessOK = false`, returns `"", nil, errors.Wrapf(ctx, err, "ai_review: read CHANGELOG")` — and appends **no** check name.
   - `changelog.ExtractSectionBody` failure → same infra shape, wrapped `"ai_review: extract section body"`, no check name.
   - LLM `s.runner.Run` error or `prompts.ParseFaithfulnessResponse` error → appends `CheckFaithfulness` and returns `OverallUnknown, nil, nil` (unchanged).

e. **`rollupVerdict` gives the infra class precedence.** Signature `rollupVerdict(faithfulnessOverall string, failedChecks []string, infraErr error) (overall string, approved bool)`. When `infraErr != nil` it returns `OverallInfraError, false` **before** inspecting `failedChecks` or `faithfulnessOverall`. The existing `OverallFail` / `OverallUnknown` branches are otherwise unchanged.

f. **`notesFor` renders the infra cause.** Signature `notesFor(failedChecks []string, infraErr error) string`. With a non-nil `infraErr` it returns `"infra error: " + infraErr.Error()`; with only `failedChecks` it keeps `"failed checks: " + strings.Join(failedChecks, ", ")`; with neither it returns `"all checks passed"`.

g. **Wiring in `Run`.** `firstNonNilError(unexpectedInfraErr, faithfulnessInfraErr)` yields the single infra error, `rollupVerdict(...)` consumes it, and the `ReviewOutput` literal sets `InfraError: infraErrorText(infraErr)` and `Notes: s.notesFor(failedChecks, infraErr)`. `firstNonNilError(errs ...error) error` returns the first non-nil, else nil. `infraErrorText(err error) string` returns `""` for nil, else `err.Error()`.

Do NOT add a retry, a second read, a timeout, a new result outcome, or a new error-category value. Do NOT re-enable the structural checks (`TagExists`, `TagAtExpectedSHA`, `ChangelogHeaderRewritten`) on the pre-push path. Do NOT touch the shared agent library.

## 2. Compact the four fixtures in `pkg/steps_ai_review_test.go`

The four fixtures already exist inside `Context("infra-error vs content-failure (spec 007)")`, but each places ~30 lines of workdir/stub setup between the `It` name and its assertions. The spec's evidence greps (`grep -A 15 '<name>'`) therefore miss the assertions. Replace the entire `Context("infra-error vs content-failure (spec 007)")` block (it runs from its `Context(` line through its closing `})`, immediately before `Context("plugin-manifest branch in unexpected-file-change check"`) with the block below. Do not change any other Context.

The block introduces one setup helper so each `It` body is assertion-only:

```go
		Context("infra-error vs content-failure (spec 007)", func() {
			// runInfraReviewCase performs the on-disk workdir setup, the
			// fake stubs and the step run for one infra/content scenario.
			// Keeping the setup here (not inside each It) keeps every
			// discriminating assertion inside the spec's 15-line evidence
			// window below the It name.
			runInfraReviewCase := func(
				writeChangelog bool,
				committed []string,
				committedErr error,
				runnerErr error,
			) (*pkg.ReviewOutput, *agentlib.Result) {
				workdir, err := os.MkdirTemp("", "ai-review-test-")
				Expect(err).NotTo(HaveOccurred())
				DeferCleanup(func() { _ = os.RemoveAll(workdir) })
				if writeChangelog {
					Expect(os.WriteFile(
						filepath.Join(workdir, "CHANGELOG.md"),
						[]byte("## v1.0.0\n\n- feat\n"),
						0o600,
					)).To(Succeed())
				}
				fakeClient.TagExistsReturns("abc123", nil)
				fakeClient.ResolveTagCommitReturns("abc123", nil)
				fakeClient.FetchChangelogReturns([]byte("## v1.0.0\n\n- feat\n"), nil)
				fakeOps.CommittedFilesReturns(committed, committedErr)
				if runnerErr != nil {
					fakeRunner.RunReturns(nil, runnerErr)
				}
				result, md := runStep(taskWithResult("abc123", "v1.0.0", "released", workdir))
				return extractReview(md), result
			}

			It("CommittedFilesErrorYieldsInfraError: unreadable diff is an infra error, not a content verdict", func() {
				review, _ := runInfraReviewCase(true, nil,
					errors.New("git diff-tree HEAD: exit status 128"), nil)
				Expect(review.Overall).To(Equal(pkg.OverallInfraError))
				Expect(review.InfraError).NotTo(BeEmpty())
				Expect(review.Checks.UnexpectedFileChange).To(BeFalse())
				Expect(review.FailedChecks).NotTo(ContainElement(pkg.CheckUnexpectedFileChange))
				Expect(review.Notes).To(ContainSubstring("infra error"))
				Expect(review.Notes).NotTo(ContainSubstring(pkg.CheckFaithfulness))
				Expect(review.Notes).NotTo(ContainSubstring(pkg.CheckUnexpectedFileChange))
			})

			It("UnreadableChangelogYieldsInfraError: an unreadable CHANGELOG is an infra error", func() {
				review, _ := runInfraReviewCase(false, []string{"CHANGELOG.md"}, nil, nil)
				Expect(review.Overall).To(Equal(pkg.OverallInfraError))
				Expect(review.InfraError).NotTo(BeEmpty())
				Expect(review.FailedChecks).NotTo(ContainElement(pkg.CheckFaithfulness))
				Expect(review.Notes).To(ContainSubstring("infra error"))
			})

			It("LLMUnreachableStaysUnknown: an unreachable LLM is still OverallUnknown, not infra", func() {
				review, _ := runInfraReviewCase(true, []string{"CHANGELOG.md"}, nil,
					errors.New("claude unavailable"))
				Expect(review.Overall).To(Equal(pkg.OverallUnknown))
				Expect(review.InfraError).To(BeEmpty())
			})

			It("InfraErrorWinsOverContentFailure: an infra error outranks a content failure", func() {
				review, _ := runInfraReviewCase(false, []string{"CHANGELOG.md", "extra.go"}, nil, nil)
				Expect(review.Overall).To(Equal(pkg.OverallInfraError))
				Expect(review.Checks.UnexpectedFileChange).To(BeTrue())
				Expect(review.FailedChecks).To(ContainElement(pkg.CheckUnexpectedFileChange))
			})
		})
```

Important: the `CommittedFilesErrorYieldsInfraError` body must NOT contain the literal `failed checks` anywhere inside its 15-line evidence window (AC (b) requires `grep -c 'failed checks'` to be 0). The negative notes assertions above use `pkg.CheckFaithfulness` / `pkg.CheckUnexpectedFileChange` for exactly that reason — do not replace them with a `ContainSubstring("failed checks")` assertion.

The helper depends on `errors`, `os`, `filepath`, `agentlib` and `pkg`, which are already imported by the file. Keep the surrounding comment that introduces the spec-007 Context if you wish, but keep it above the `Context(` line so it does not enter any fixture's evidence window.

## 3. Revert probe — prove the fixture discriminates

This is required evidence for AC (a)(iii). The `.git` directory is masked in this environment, so use a file copy, never a git command.

1. `cp pkg/steps_ai_review.go /tmp/steps_ai_review.go.bak`
2. Temporarily re-introduce the fail-closed behaviour in `checkUnexpectedFileChange`: inside the `if err != nil` branch, immediately before the `return nil, errors.Wrapf(...)`, insert `checks.UnexpectedFileChange = true` and `*failedChecks = append(*failedChecks, CheckUnexpectedFileChange)`.
3. Run the focused spec: `GOFLAGS=-buildvcs=false go test ./pkg/... -args -ginkgo.focus='CommittedFilesErrorYieldsInfraError' -ginkgo.v`. Confirm it FAILS (the `UnexpectedFileChange` `BeFalse` and the `FailedChecks` `NotTo(ContainElement)` assertions trip). Capture the failing output.
4. Restore the file: `cp /tmp/steps_ai_review.go.bak pkg/steps_ai_review.go`. Re-run the same focused command and confirm it PASSES again.
5. Paste the red-then-green output and the final `make test` exit code into your completion summary (the parent task's `# Progress` consumes it).

</requirements>

<constraints>
- The stable check-name literals are frozen: `CheckFaithfulness`, `CheckUnexpectedFileChange`, `CheckPush`, `CheckImage`, `CheckRelease`. Do not rename them.
- The `## Review` JSON is extended, never broken. `infra_error` is `omitempty`; no existing field is removed or repurposed.
- A content failure is unchanged: an actually unexpected file still sets `unexpected_file_change: true` and appends `CheckUnexpectedFileChange`; a real faithfulness drift still fails; `overall: "fail"` and `approved: false` are unchanged.
- The LLM-unreachable path stays `OverallUnknown`. Do not collapse it into the infra class.
- One infra error per run. Do not accumulate, retry, or re-read.
- Do NOT recover from a missing workdir (that is a separate spec). Do NOT re-enable the structural checks. Do NOT add a retry, a second read, or a new timeout. Do NOT add a new result outcome or error-category value. Do NOT touch the shared agent library.
- Errors use `github.com/bborbe/errors` with context wrapping; logging is `glog` `V(n)`; no token reaches a log line (`git.RedactToken`).
- Ginkgo v2 / Gomega, Counterfeiter fakes, no live network, no live Claude calls.
- Do NOT touch `CHANGELOG.md` — prompt 2 owns the changelog decision.
- Do NOT commit — dark-factory handles git.
- Existing tests must still pass.
</constraints>

<verification>
Run from the repo root. The environment masks `.git`, so every command below is git-free.

```
make test
GOFLAGS=-buildvcs=false go test ./pkg/... -args -ginkgo.focus='infra-error vs content-failure' -ginkgo.v
```

Then confirm the evidence windows (each must hold):

```
grep -A 15 'CommittedFilesErrorYieldsInfraError' pkg/steps_ai_review_test.go | grep -c 'UnexpectedFileChange'   # >= 1
grep -A 15 'CommittedFilesErrorYieldsInfraError' pkg/steps_ai_review_test.go | grep -c 'InfraError'                # >= 1
grep -A 15 'CommittedFilesErrorYieldsInfraError' pkg/steps_ai_review_test.go | grep -c 'infra error'               # >= 1
grep -A 15 'CommittedFilesErrorYieldsInfraError' pkg/steps_ai_review_test.go | grep -c 'failed checks'             # 0
grep -A 15 'UnreadableChangelogYieldsInfraError' pkg/steps_ai_review_test.go | grep -c 'CheckFaithfulness'         # >= 1
grep -A 15 'LLMUnreachableStaysUnknown' pkg/steps_ai_review_test.go | grep -c 'OverallUnknown'                     # >= 1
grep -A 15 'InfraErrorWinsOverContentFailure' pkg/steps_ai_review_test.go | grep -c 'OverallInfraError'            # >= 1
grep -c 'CommittedFilesErrorYieldsInfraError' pkg/steps_ai_review_test.go                                          # >= 1
```

`make test` and the focused ginkgo run must exit 0. Paste the discriminating grep counts and the focused-run output in your summary.
</verification>

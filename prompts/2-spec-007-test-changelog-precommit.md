---
spec: ["007-bug-ai-review-infra-error-vs-content-failure"]
status: draft
created: "2026-12-13T19:40:00Z"
---

<!--
REVIEWER NOTE (for /dark-factory:audit-prompt — not an operator instruction):

This prompt is the test/changelog tail of spec 007 and runs AFTER prompt 1.

VERIFIED against the working tree on 2026-12-13:
- AC (e): the old fail-closed fixture name is already gone —
  `grep -c 'CommittedFiles error sets UnexpectedFileChange=true' pkg/steps_ai_review_test.go`
  returns 0. Nothing to delete.
- AC (f): `CHANGELOG.md` has NO `## Unreleased` (its first heading is
  `## v0.13.0`). The fix is already recorded in the RELEASED `## v0.12.4`
  section at line 14: a `fix:` bullet naming `infra_error`, the `infra_error`
  field, an empty `failed_checks`, the precedence, and the unchanged
  LLM-unknown path. `grep -n -i 'infra_error' CHANGELOG.md` matches line 14.
- AC (g): `make test` is green on the current tree; `make precommit` is the
  final gate.

Spec AC (f) was written against v0.12.3 and asks for a `## Unreleased` entry.
Adding a duplicate entry for an already-released fix would make this repo's own
auto-release bot (`.maintainer.yaml` `release.autoRelease: true`) cut a spurious
patch. This prompt therefore requires the fix to be RECORDED (it is) and adds a
new `## Unreleased` bullet ONLY if no section records it — a deliberate,
recorded deviation from the letter of AC (f), justified by the release
contract. Record that deviation in your completion report.

Treat this prompt as a verify-and-repair contract, not a licence to duplicate
work. If prompt 1 already rewrote the `Context("infra-error vs
content-failure (spec 007)")` block, do not undo it here.
-->

# Remove the stale fail-closed test, record the fix, and leave precommit green

<summary>
- The old test that asserted an unreadable diff is a content failure is removed.
- The new infrastructure-error behaviour is covered by four named tests.
- The changelog records the infrastructure-versus-content distinction.
- No duplicate changelog heading is created for an already-released fix.
- The full precommit suite passes.
</summary>

<objective>
Close out spec 007's tail: ensure the pre-existing fail-closed fixture no longer asserts the removed behaviour, confirm the changelog records the infrastructure-error distinction, and leave `make precommit` green.
</objective>

<context>
Read `/workspace/CLAUDE.md` for project conventions.

Read these files fully BEFORE making changes:
- `/workspace/specs/in-progress/007-bug-ai-review-infra-error-vs-content-failure.md` — acceptance criteria (e), (f), (g).
- `/workspace/pkg/steps_ai_review_test.go` — the suite. Locate the `Context("infra-error vs content-failure (spec 007)")` block and any remaining assertion of the old fail-closed shape.
- `/workspace/CHANGELOG.md` — the release history. Note `## v0.12.4` (line 14) already contains the infra-error bullet, and there is no `## Unreleased` heading; the top heading is `## v0.13.0`.
- `/workspace/.maintainer.yaml` — confirms `release.autoRelease: true`, so a spurious `## Unreleased` bullet would be released as a patch.

Reference docs (in-container paths):
- `/home/node/.claude/plugins/marketplaces/coding/docs/changelog-guide.md`
- `/home/node/.claude/plugins/marketplaces/coding/docs/go-testing-guide.md`
</context>

<requirements>

## 1. The old fail-closed fixture is gone (AC (e))

The pre-existing spec-059 fixture named

```
"CommittedFiles error sets UnexpectedFileChange=true and appends CheckUnexpectedFileChange"
```

must not exist. It asserted `Expect(review.Checks.UnexpectedFileChange).To(BeTrue())` — exactly the behaviour spec 007 removes. Confirm with:

```bash
grep -c 'CommittedFiles error sets UnexpectedFileChange=true' pkg/steps_ai_review_test.go   # must print 0
```

On the current tree this already returns 0 — do not recreate it. If a differently named fixture still asserts `CommittedFilesReturns(nil, err)` immediately followed by `Expect(review.Checks.UnexpectedFileChange).To(BeTrue())`, delete that fixture. The replacement coverage is the `CommittedFilesErrorYieldsInfraError` spec in the `Context("infra-error vs content-failure (spec 007)")` block, which asserts `UnexpectedFileChange` is false. Do not weaken or delete the replacement.

Note: the `"unexpected file change → overall=fail, unexpected_files lists the offending file"` fixture legitimately asserts `UnexpectedFileChange` is `BeTrue()` for a genuine content failure — that fixture is correct and must stay.

## 2. The changelog records the fix (AC (f), adapted)

`CHANGELOG.md` must contain a bullet naming the infrastructure-versus-content distinction. On the current tree this entry already exists in the released `## v0.12.4` section (line 14). Confirm:

```bash
grep -n -i 'infra_error' CHANGELOG.md          # >= 1 match
grep -n -i 'unreadable' CHANGELOG.md           # >= 1 match
```

Do NOT add a second bullet or a new `## Unreleased` heading when a section already records the fix — `.maintainer.yaml` sets `release.autoRelease: true`, so a duplicate entry would be released as a spurious patch. Add one bullet under a new `## Unreleased` heading at the top of the file ONLY if `grep -n -i 'infra_error' CHANGELOG.md` returns no match at all.

If you do add an `## Unreleased` section, follow `/home/node/.claude/plugins/marketplaces/coding/docs/changelog-guide.md`: one bullet, `fix:` prefix, specific about the `infra_error` classification and the unchanged content-failure and LLM-unknown paths.

## 3. Full validation (AC (g))

Run `make test` first for a fast signal, then `make precommit` once, at the end, and confirm both exit 0.

## Self-check before finishing

Re-run every command in `<verification>` and confirm the expected result. Confirm the four named spec-007 specs still exist and that prompt 1's rewrite of the `Context("infra-error vs content-failure (spec 007)")` block is intact (the evidence-window greps from prompt 1 must still pass).
</requirements>

<constraints>
- Do NOT rename the frozen check-name literals (`CheckFaithfulness`, `CheckUnexpectedFileChange`, `CheckPush`, `CheckImage`, `CheckRelease`).
- Do NOT alter the production behaviour implemented in `pkg/steps_ai_review.go`; this prompt is the test/changelog tail.
- Do NOT undo prompt 1's rewrite of the four spec-007 fixtures.
- Do NOT add a duplicate changelog entry for an already-released fix.
- Do NOT commit — dark-factory handles git.
- Existing tests must still pass.
</constraints>

<verification>
```bash
# AC (e) — the old fail-closed fixture is gone
grep -c 'CommittedFiles error sets UnexpectedFileChange=true' pkg/steps_ai_review_test.go   # 0
# The four replacement specs exist
grep -n 'CommittedFilesErrorYieldsInfraError' pkg/steps_ai_review_test.go                   # >= 1
grep -n 'UnreadableChangelogYieldsInfraError' pkg/steps_ai_review_test.go                   # >= 1
grep -n 'LLMUnreachableStaysUnknown' pkg/steps_ai_review_test.go                            # >= 1
grep -n 'InfraErrorWinsOverContentFailure' pkg/steps_ai_review_test.go                      # >= 1
# AC (f) — the fix is recorded (released v0.12.4 bullet), no duplicate Unreleased needed
grep -n -i 'infra_error' CHANGELOG.md                                                       # >= 1
grep -n -i 'unreadable' CHANGELOG.md                                                        # >= 1
# Prompt 1's evidence windows still hold after any tail edits
grep -A 15 'CommittedFilesErrorYieldsInfraError' pkg/steps_ai_review_test.go | grep -c 'BeFalse'          # >= 1
grep -A 15 'UnreadableChangelogYieldsInfraError' pkg/steps_ai_review_test.go | grep -c 'CheckFaithfulness' # >= 1
grep -A 15 'InfraErrorWinsOverContentFailure' pkg/steps_ai_review_test.go | grep -c 'OverallInfraError'    # >= 1
make test                                                                                   # exit 0
make precommit                                                                              # exit 0
```
</verification>

// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package pkg

import (
	"context"
	stderrors "errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	agentlib "github.com/bborbe/agent"
	claudelib "github.com/bborbe/agent/claude"
	"github.com/bborbe/collection"
	"github.com/bborbe/errors"
	"github.com/bborbe/github-releaser-agent/pkg/changelog"
	"github.com/bborbe/github-releaser-agent/pkg/git"
	"github.com/bborbe/github-releaser-agent/pkg/githubreview"
	"github.com/bborbe/github-releaser-agent/pkg/imageregistry"
	"github.com/bborbe/github-releaser-agent/pkg/maintainerconfig"
	"github.com/bborbe/github-releaser-agent/pkg/plugin"
	"github.com/bborbe/github-releaser-agent/pkg/prompts"
	"github.com/bborbe/validation"
	domain "github.com/bborbe/vault-cli/pkg/domain"
	"github.com/golang/glog"
)

// Per-entry faithfulness verdict values. Applied ONLY to per_entry entries.
// The `unknown` state lives on Overall (see OverallUnknown below), NOT on
// individual entries: per the spec's Failure Modes row "LLM unavailability",
// `unknown` surfaces only at the overall level. When the LLM is
// unreachable, PerEntry is left empty rather than filled with `unknown`
// entries — single-purpose constants stay clearer this way.
const (
	FaithfulnessPresent      = "present"
	FaithfulnessSilentDrop   = "silent-drop"
	FaithfulnessHallucinated = "hallucinated"
)

// Overall verdict values for ReviewOutput.Overall.
const (
	OverallPass       = "pass"
	OverallFail       = "fail"
	OverallUnknown    = "unknown"
	OverallInfraError = "infra_error"
)

// Stable check names recorded in ReviewOutput.FailedChecks. Spec AC 15
// asserts on these literals verbatim; do not rename without a spec
// amendment.
const (
	CheckFaithfulness         = "Faithfulness"
	CheckUnexpectedFileChange = "UnexpectedFileChange"
	CheckPush                 = "Push"
	CheckImage                = "Image"
	CheckRelease              = "Release"
)

// ImageOptIn is the closed set of reasons the image check did or did not
// probe. It exists because image_expected=false is written for five distinct
// causes, and a consumer must be able to tell a repo that never opted into
// dockerBuild from one whose check never ran.
type ImageOptIn string

// Recognised ImageOptIn values. AvailableImageOptIns mirrors this set.
const (
	// ImageOptInAutoBuild: dockerBuild.autoBuild is true with at least one
	// destination, so the primary destination's registry was probed.
	ImageOptInAutoBuild ImageOptIn = "auto_build"
	// ImageOptInNone: no dockerBuild block, or autoBuild absent/false.
	// The repo never opted in.
	ImageOptInNone ImageOptIn = "none"
	// ImageOptInEmptyDestinations: autoBuild is true with an empty
	// destinations list — a config fault, not an absence.
	ImageOptInEmptyDestinations ImageOptIn = "empty_destinations"
	// ImageOptInNoConfig: .maintainer.yaml is absent at the released tag.
	ImageOptInNoConfig ImageOptIn = "no_config"
	// ImageOptInSkipped: the check never ran — the pushed tag was not
	// confirmed on the remote, or the short-circuit path was taken.
	ImageOptInSkipped ImageOptIn = "skipped"
)

// ImageOptIns is a collection of ImageOptIn values.
type ImageOptIns []ImageOptIn

// AvailableImageOptIns lists every ImageOptIn value the system writes.
var AvailableImageOptIns = ImageOptIns{
	ImageOptInAutoBuild,
	ImageOptInNone,
	ImageOptInEmptyDestinations,
	ImageOptInNoConfig,
	ImageOptInSkipped,
}

// String returns the underlying string.
func (i ImageOptIn) String() string {
	return string(i)
}

// Contains reports whether the collection holds value.
func (i ImageOptIns) Contains(value ImageOptIn) bool {
	return collection.Contains(i, value)
}

// Validate reports an error when the value is not a recognised ImageOptIn.
func (i ImageOptIn) Validate(ctx context.Context) error {
	if !AvailableImageOptIns.Contains(i) {
		return errors.Wrapf(ctx, validation.Error, "unknown image opt-in %q", string(i))
	}
	return nil
}

// Image-check wait defaults. The in-cluster build is asynchronous: the
// watcher dispatches the Job on its own poll cycle and the build itself takes
// roughly 6-9 minutes, while this step runs seconds after the tag push. A
// single probe therefore reports a FALSE absence on a healthy release —
// measured on bborbe/agent-task-executor v0.57.5, where the release task was
// written at 09:17Z and the build Job was created at 09:21Z. The wait exists
// to tell "still building" apart from "no image will ever appear"; it does not
// soften the verdict, it only defers it.
// The budget must cover the WORST observed case, not the average: the watcher
// has been measured dispatching the build ~4 minutes after the release task is
// written, and the build itself runs 6-9 minutes, so a healthy release can take
// 13 minutes to produce a manifest. 20 minutes leaves margin; anything shorter
// reintroduces the false absence this wait exists to remove.
const (
	defaultImageWaitBudget   = 20 * time.Minute
	defaultImagePollInterval = 20 * time.Second
)

// FaithfulnessVerdict captures the semantic comparison of one entry from
// the original ## Unreleased against the final ## vX.Y.Z body.
//
//   - Verdict ∈ {FaithfulnessPresent, FaithfulnessSilentDrop, FaithfulnessHallucinated}.
//   - Entry is the verbatim line being judged.
//   - Note is the LLM's one-sentence justification.
type FaithfulnessVerdict struct {
	Entry   string `json:"entry"`
	Verdict string `json:"verdict"`
	Note    string `json:"note,omitempty"`
}

// ReviewChecks holds the boolean verification results: the three original
// structural checks, the ai-review-side gates, and the image-existence and
// release-existence fields evaluated only after the pushed tag is confirmed
// on the remote.
type ReviewChecks struct {
	TagExists                bool `json:"tag_exists"`
	TagAtExpectedSHA         bool `json:"tag_at_expected_sha"`
	ChangelogHeaderRewritten bool `json:"changelog_header_rewritten"`

	// FaithfulnessOK is true when every per-entry verdict is
	// FaithfulnessPresent (no silent-drop, no hallucinated). False on
	// any drift OR when the overall verdict is OverallUnknown.
	FaithfulnessOK bool `json:"faithfulness_ok"`

	// UnexpectedFileChange is true when the release commit touched a
	// file other than CHANGELOG.md (plus detected plugin manifests).
	// It is the ai-review-side mirror of the executeLocalRelease
	// pre-commit guard.
	UnexpectedFileChange bool `json:"unexpected_file_change"`

	// ImageExpected is true when the repo's .maintainer.yaml opts into
	// dockerBuild.autoBuild with at least one destination. False when the
	// repo never opted in, or when the opt-in carries an empty
	// destinations list.
	ImageExpected bool `json:"image_expected"`

	// ImageOptIn records WHY the image check did or did not probe, so a
	// consumer can tell a repo that never opted into dockerBuild from the
	// other causes of image_expected=false. Always one of
	// AvailableImageOptIns; never empty.
	ImageOptIn ImageOptIn `json:"image_opt_in"`

	// ImageExists is true when the primary destination's registry serves
	// a manifest at the released tag. Always false when ImageExpected is
	// false, and false when the probe could not determine existence
	// (an unreachable registry is not an absence).
	ImageExists bool `json:"image_exists"`

	// ReleaseExists is true when the GitHub Release object for the released
	// tag is present after the pushed tag is confirmed. It is true both when
	// this run created the release and when GitHub reported that it already
	// existed. False when the call failed or when the short-circuit path
	// (a failed outcome) never created one.
	ReleaseExists bool `json:"release_exists"`
}

// ReviewOutput is the typed contract for the `## Review` JSON section the
// ai_review step writes. Round-trips with agentlib.MarshalSectionTyped +
// agentlib.ExtractSection[ReviewOutput].
type ReviewOutput struct {
	Approved bool         `json:"approved"`
	Checks   ReviewChecks `json:"checks"`
	Notes    string       `json:"notes"`

	// PerEntry holds the per-entry semantic verdict produced by the
	// faithfulness LLM call. Empty when Overall == OverallUnknown, and
	// empty on the failed-outcome short-circuit path, where no release
	// commit exists to compare the plan against.
	PerEntry []FaithfulnessVerdict `json:"per_entry,omitempty"`

	// Overall is the rolled-up semantic verdict: OverallPass |
	// OverallFail | OverallUnknown | OverallInfraError.
	//   - OverallPass:    every PerEntry is FaithfulnessPresent AND
	//                     no UnexpectedFileChange AND every structural
	//                     check is true.
	//   - OverallFail:    at least one PerEntry is silent-drop or
	//                     hallucinated, OR UnexpectedFileChange is true,
	//                     OR any structural check is false.
	//   - OverallUnknown: the LLM was unreachable; the rest of the
	//                     review is still written (structural checks)
	//                     but Approved is false and push is skipped.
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

	// UnexpectedFiles lists the file paths the commit touched that
	// were NOT in the expected set. Empty when
	// UnexpectedFileChange is false.
	UnexpectedFiles []string `json:"unexpected_files,omitempty"`

	// FailedChecks names the semantic / local checks that did not pass.
	// Stable strings — referenced by spec AC 15 assertions.
	// One or more of: CheckFaithfulness, CheckUnexpectedFileChange,
	// CheckPush, CheckImage, CheckRelease.
	FailedChecks []string `json:"failed_checks,omitempty"`
}

// NewAIReviewStep wires the ai_review step with its GitHub REST API
// client, the ClaudeRunner used to invoke the faithfulness LLM, the
// GitOps seam used to push the local commit + tag, the registry client and
// .maintainer.yaml fetcher used by the post-push image check, and the
// GitHub token (used for authenticated API calls).
func NewAIReviewStep(
	client githubreview.Client,
	runner claudelib.ClaudeRunner,
	ops git.GitOps,
	imageRegistry imageregistry.Client,
	maintainerConfig maintainerconfig.Fetcher,
	ghToken string,
) agentlib.Step {
	return &aiReviewStep{
		client:            client,
		runner:            runner,
		ops:               ops,
		imageRegistry:     imageRegistry,
		maintainerConfig:  maintainerConfig,
		ghToken:           ghToken,
		imageWaitBudget:   defaultImageWaitBudget,
		imagePollInterval: defaultImagePollInterval,
	}
}

// aiReviewStep implements agentlib.Step. It performs three remote
// verification checks against the GitHub REST API, one local diff
// check against the workdir, one semantic faithfulness check via the
// Claude runner, and on success pushes the local commit + tag to the
// remote. After the pushed tag is confirmed on the remote it probes the
// primary image destination when the repo opted into dockerBuild.
type aiReviewStep struct {
	client           githubreview.Client
	runner           claudelib.ClaudeRunner
	ops              git.GitOps
	imageRegistry    imageregistry.Client
	maintainerConfig maintainerconfig.Fetcher
	ghToken          string
	// imageWaitBudget and imagePollInterval bound the post-push image probe.
	// They are fields rather than constants so tests can drive the wait
	// without sleeping for the production budget.
	imageWaitBudget   time.Duration
	imagePollInterval time.Duration
}

// Name implements agentlib.Step.
func (s *aiReviewStep) Name() string { return "github-release-ai-review" }

// ShouldRun always returns true. The step is idempotent at the
// framework level: a re-trigger overwrites the existing ## Review
// section.
func (s *aiReviewStep) ShouldRun(_ context.Context, _ *agentlib.Markdown) (bool, error) {
	return true, nil
}

// Run executes the verification pipeline. Sequence:
//  1. Read ## Result + ## Plan (fatal error if either missing).
//  2. If Result.Outcome != "released" → short-circuit: derive the planned
//     tag from ## Plan, consult the remote ONCE for it, and park at
//     human_review unless the remote carries the tag (in which case the
//     task closes done).
//  3. Three structural checks (TagExists, TagAtExpectedSHA,
//     ChangelogHeaderRewritten). Each failure is recorded in
//     FailedChecks but does NOT early-return — the full check set is
//     gathered before the verdict rolls up.
//  4. Unexpected-file-change check against the local workdir.
//  5. Faithfulness LLM call (one-shot) compares the `## Unreleased` baseline
//     re-derived from the commit being cut (HEAD^ in <Workdir>, the parent of
//     the release commit HEAD) against the body of plan.NextVersionHeader in
//     <Workdir>/CHANGELOG.md (HEAD).
//  6. Roll up overall verdict; write ## Review.
//  7. When Approved: call ops.Push, then consult the remote ONCE for
//     the planned tag and reconcile ## Result against the observation.
//     On Push error: still write ## Review (with a "push failed"
//     note), set Approved=false, return Failed/human_review — and the
//     remote stays the authority on whether the release landed (an
//     error-but-landed push keeps `released`). A push that reported
//     success but whose tag the remote does not confirm at the
//     expected commit is downgraded to the non-success shape and
//     parked for a human.
//  8. On `!approved`: consult `LsRemote` ONCE via checkReviewOverride.
//     If the remote shows the tag at the agent's expected SHA the
//     `## Review Warning` override closes the task `completed`; a tag
//     at a DIFFERENT SHA also closes `completed` but downgrades
//     ## Result (superseded). An absent tag or a failed consult
//     downgrades ## Result and leaves the existing `human_review`
//     path standing. The decision reconciles from the observation
//     checkReviewOverride already made — the remote is never asked
//     twice for the same decision.
//  9. Workdir cleanup: deferred via workdirShouldCleanup sentinel —
//     the workdir is removed on BOTH terminal transitions (Done and
//     human_review) AFTER ## Review has been written.
func (s *aiReviewStep) Run(ctx context.Context, md *agentlib.Markdown) (*agentlib.Result, error) {
	result, err := agentlib.ExtractSection[ResultOutput](ctx, md, "## Result")
	if err != nil || result == nil {
		return nil, errors.Wrapf(ctx, err, "ai_review: extract ## Result section")
	}
	plan, err := agentlib.ExtractSection[PlanOutput](ctx, md, "## Plan")
	if err != nil || plan == nil {
		return nil, errors.Wrapf(ctx, err, "ai_review: extract ## Plan section")
	}

	if result.Outcome != ResultOutcomeReleased {
		return s.writeShortCircuit(ctx, md, plan)
	}

	repo, _ := md.Frontmatter.String("repo")
	owner, name, ok := parseOwnerRepo(repo)
	if !ok {
		return nil, errors.Errorf(ctx, "ai_review: read frontmatter repo")
	}

	glog.V(2).Infof(
		"ai_review: starting checks for repo=%s/%s tag=%s commit=%s",
		owner, name, result.Tag, result.CommitSHA,
	)

	checks := ReviewChecks{
		TagExists: true, TagAtExpectedSHA: true, ChangelogHeaderRewritten: true,
		FaithfulnessOK: true,
		// The image check has not run yet. Every path that never reaches
		// applyImageCheck leaves this value in the ## Review block.
		ImageOptIn: ImageOptInSkipped,
	}
	var failedChecks []string
	// Workdir cleanup: ai-review owns the lifetime once execution
	// returns result.Workdir. Removed on BOTH terminal transitions
	// (Done, human_review) AFTER ## Review has been marshaled.
	var workdirShouldCleanup bool
	defer s.cleanupWorkdir(result, &workdirShouldCleanup)

	// (1) Structural checks (TagExists, TagAtExpectedSHA,
	// ChangelogHeaderRewritten) are DISABLED on the pre-push path —
	// they query the GitHub remote for state that only exists POST-push
	// (push is gated on this very ai_review step per spec 058), so they
	// always reported false on a healthy release and blocked the push.
	// The initial check booleans stay true (no failure detected); local
	// diff-scope + faithfulness below remain authoritative.
	// Tracked: vault task "github-releaser structural-check pre-push misfire"
	// for a post-push verification phase that re-enables these.

	// (2) Unexpected-file-change check — local workdir inspection.
	unexpected, unexpectedInfraErr := s.checkUnexpectedFileChange(
		ctx, &checks, result, &failedChecks,
	)

	// (3) Faithfulness LLM call.
	faithfulnessOverall, perEntry, faithfulnessInfraErr := s.checkFaithfulness(
		ctx,
		plan,
		result,
		&checks,
		&failedChecks,
	)

	// (4) Roll up overall verdict. An infra error outranks a content
	// failure: it means a check could not read its evidence at all.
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

	// (5) Push gating — only on Approved branch.
	if !output.Approved {
		return s.finishNotApproved(ctx, md, result, output, &workdirShouldCleanup)
	}
	return s.finishApproved(ctx, md, result, output, owner, name, &workdirShouldCleanup)
}

// finishNotApproved is the `!approved` terminal branch. It consults the
// remote once via checkReviewOverride and reconciles ## Result from the
// observation that consult already produced — the remote is never asked
// twice for the same decision.
//
// Spec 064 DB #7: a review rejection that coincides with a confirmed
// remote tag does not flip the task to `failed`. The review verdict is
// preserved as a recorded warning in ## Review Warning, and the task
// closes as `completed` (the post-check from prompt 2 also upgrades the
// verdict — this branch is its ai_review-side mirror for the case where
// the execution-step post-check did NOT fire because the remote was empty
// at the time of execution, but is now non-empty by the time ai_review
// runs).
//
// Reconciliation layers on top of that sub-decision without changing it:
//   - tag confirmed at the expected commit → `released` stands, no rewrite.
//   - tag present at a DIFFERENT commit → ## Result downgraded (superseded)
//     while the task still closes `completed` — the page no longer claims
//     this task's commit shipped the version.
//   - tag absent / consult errored → ## Result downgraded and the existing
//     `human_review` path stands (it was already the routing).
//   - consult skipped (missing clone_url / ref / tag) → no-op, unchanged.
func (s *aiReviewStep) finishNotApproved(
	ctx context.Context,
	md *agentlib.Markdown,
	result *ResultOutput,
	output ReviewOutput,
	workdirShouldCleanup *bool,
) (*agentlib.Result, error) {
	warning, obs := s.checkReviewOverride(ctx, md, &output, result)
	if !obs.Consulted {
		// The remote was never asked (missing clone_url / ref / tag) —
		// no reconciliation may run on that observation. The routing is
		// the pre-existing human_review path.
		return s.finishHumanReview(ctx, md, output, workdirShouldCleanup)
	}
	// The consult-confirmed-at-expected-commit case needs no rewrite.
	confirmed := obs.Err == nil && obs.SHA != "" &&
		strings.HasPrefix(obs.SHA, result.CommitSHA)
	// A tag the remote does carry, but at a different commit, is the
	// superseded case — the page must name the commit the remote
	// actually shows rather than the agent's expected one.
	superseded := !confirmed && obs.Err == nil && obs.SHA != ""
	if !confirmed {
		if err := s.writeFailureResult(
			ctx,
			md,
			git.ErrorCategoryUnknown,
			notApprovedFailureMessage(output, obs, result, superseded),
		); err != nil {
			return nil, err
		}
	}
	if warning != nil {
		return s.finishReviewOverride(ctx, md, output, warning, workdirShouldCleanup)
	}
	return s.finishHumanReview(ctx, md, output, workdirShouldCleanup)
}

// notApprovedFailureMessage builds the ## Result error text for the
// `!approved` downgrade rows. A superseded tag names the commit the
// remote actually shows; every other row names the failed checks so the
// page explains why the review rejected the release.
func notApprovedFailureMessage(
	output ReviewOutput,
	obs remoteObservation,
	result *ResultOutput,
	superseded bool,
) string {
	if superseded {
		return "superseded: remote tag " + result.LocalTag + " points at " + obs.SHA
	}
	return output.Notes
}

// cleanupWorkdir is the deferred cleanup. The sentinel is set at
// the terminal-return points so the workdir outlives the
// ## Review section write — operator triage reads the task page,
// not the on-disk clone.
func (s *aiReviewStep) cleanupWorkdir(result *ResultOutput, workdirShouldCleanup *bool) {
	if *workdirShouldCleanup && result.Workdir != "" {
		if err := os.RemoveAll(result.Workdir); err != nil {
			glog.Warningf("ai_review: workdir cleanup failed: %v", err)
		}
	}
}

// finishApproved executes the push step and then verifies the push
// against the remote. The remote is the authority: `released` survives
// only when the remote carries the planned tag at the recorded short
// SHA. A push that reported success but whose tag the remote does not
// confirm is downgraded to the non-success shape and parked for a
// human; a push that errored but whose tag the remote confirms keeps
// `released` and only records the push error on the review.
func (s *aiReviewStep) finishApproved(
	ctx context.Context,
	md *agentlib.Markdown,
	result *ResultOutput,
	output ReviewOutput,
	owner, name string,
	workdirShouldCleanup *bool,
) (*agentlib.Result, error) {
	pushErr := s.ops.Push(
		ctx,
		result.Workdir,
		"HEAD",
		"refs/tags/"+result.LocalTag,
	)
	if pushErr != nil {
		glog.Warningf("ai_review: push failed: %v", pushErr)
		output.Notes = "push failed: " + pushErr.Error()
		output.Approved = false
		output.FailedChecks = append(output.FailedChecks, CheckPush)
	}
	// One consult per decision — the post-push observation is derived
	// here and never re-asked inside the reconciliation.
	obs := s.consultRemoteTag(ctx, md, result.LocalTag)
	confirmed, downgrade, err := s.reconcilePostPush(ctx, md, result, obs, pushErr)
	if err != nil {
		return nil, err
	}
	if downgrade != "" {
		// The review must not read "all checks passed" while ## Result
		// says failed — carry the downgrade reason into the notes. When
		// the push itself failed its own note stays authoritative.
		output.Notes = downgrade
	}
	// A failed push keeps its existing routing; a push that reported
	// success but whose tag the remote does not confirm is parked for a
	// human rather than closed Done.
	if pushErr != nil || (obs.Consulted && !confirmed) {
		return s.finishHumanReview(ctx, md, output, workdirShouldCleanup)
	}
	// The image check needs the tag on the remote: it runs only when
	// reconcilePostPush reported the pushed tag confirmed. A skipped
	// consult is not a confirmation, so the check is not run at all.
	if confirmed {
		terminal, checkErr := s.applyPostPushChecks(
			ctx, md, result, owner, name, &output, workdirShouldCleanup,
		)
		if checkErr != nil {
			return nil, checkErr
		}
		if terminal != nil {
			return terminal, nil
		}
	}
	section, err := agentlib.MarshalSectionTyped(ctx, "## Review", output)
	if err != nil {
		return nil, errors.Wrapf(ctx, err, "ai_review: marshal ## Review section")
	}
	md.ReplaceSection(section)
	*workdirShouldCleanup = true
	return &agentlib.Result{
		Status:    agentlib.AgentStatusDone,
		NextPhase: "done",
	}, nil
}

// applyReleaseCreation creates the GitHub Release object for the released
// tag. It is called only when the pushed tag is confirmed on the remote, so
// the release always points at a tag that exists.
//
// The tag is the only input: tag_name and name are result.LocalTag, and the
// body is the CHANGELOG section already written for that tag. A body that
// cannot be read does not skip the release — it is created with an empty body
// and a note records why.
//
// An already-existing release is success: CreateRelease returns (false, nil)
// for GitHub's already_exists response, which means the release is present.
//
// The check fails closed: any error routes to human_review with
// AgentStatusNeedsInput (never AgentStatusFailed, which would re-run the push
// and the faithfulness LLM call). The note distinguishes a transport failure
// ("could not reach GitHub") from an HTTP rejection ("rejected the release").
//
// The returned *agentlib.Result is non-nil only on the fail-closed terminal
// path; the caller then skips the Done transition.
func (s *aiReviewStep) applyReleaseCreation(
	ctx context.Context,
	md *agentlib.Markdown,
	result *ResultOutput,
	owner, name string,
	output *ReviewOutput,
	workdirShouldCleanup *bool,
) (*agentlib.Result, error) {
	output.Checks.ReleaseExists = false
	body := s.releaseBody(ctx, result, output)

	created, err := s.client.CreateRelease(
		ctx, owner, name, result.LocalTag, result.LocalTag, body,
	)
	if err != nil {
		return s.failReleaseCreation(ctx, md, output, err, workdirShouldCleanup)
	}

	output.Checks.ReleaseExists = true
	taskID, _ := md.Frontmatter.String("task_identifier")
	glog.V(2).Infof(
		"ai_review release creation: task_id=%s tag=%s created=%t",
		taskID,
		result.LocalTag,
		created,
	)
	return nil, nil
}

// releaseBody reads the CHANGELOG section already written for the released
// tag. A body that cannot be read is not a reason to skip the release: it
// returns "" and appends a note naming the reason. Never returns an error.
func (s *aiReviewStep) releaseBody(
	ctx context.Context,
	result *ResultOutput,
	output *ReviewOutput,
) string {
	if result.Workdir == "" {
		output.Notes = appendReviewNote(
			output.Notes,
			"release body could not be read: workdir is empty",
		)
		return ""
	}
	changelogPath := filepath.Join(result.Workdir, changelogFileName)
	content, err := os.ReadFile(
		changelogPath,
	) // #nosec G304 -- workdir is os.TempDir-rooted; filename is constant
	if err != nil {
		output.Notes = appendReviewNote(
			output.Notes,
			"release body could not be read: "+git.RedactToken(err.Error()),
		)
		return ""
	}
	extracted, err := changelog.ExtractSectionBody(ctx, content, result.LocalTag)
	if err != nil {
		output.Notes = appendReviewNote(
			output.Notes,
			"release body could not be read: "+git.RedactToken(err.Error()),
		)
		return ""
	}
	return extracted
}

// failReleaseCreation is the fail-closed terminal path for a failed release
// creation. It records the failed check, distinguishes a transport failure
// from an HTTP rejection in the note, writes ## Review, and returns
// NeedsInput/human_review. AgentStatusFailed is deliberately not used: a
// missing release does not fix itself on retry, and Failed re-runs the push
// and the faithfulness LLM call.
func (s *aiReviewStep) failReleaseCreation(
	ctx context.Context,
	md *agentlib.Markdown,
	output *ReviewOutput,
	createErr error,
	workdirShouldCleanup *bool,
) (*agentlib.Result, error) {
	output.Checks.ReleaseExists = false
	output.Overall = OverallFail
	output.Approved = false
	if !slices.Contains(output.FailedChecks, CheckRelease) {
		output.FailedChecks = append(output.FailedChecks, CheckRelease)
	}
	output.Notes = appendReviewNote(output.Notes, releaseFailureNote(createErr))
	section, err := agentlib.MarshalSectionTyped(ctx, "## Review", *output)
	if err != nil {
		return nil, errors.Wrapf(ctx, err, "ai_review: marshal ## Review section")
	}
	md.ReplaceSection(section)
	*workdirShouldCleanup = true
	return &agentlib.Result{
		Status:    agentlib.AgentStatusNeedsInput,
		NextPhase: string(domain.TaskPhaseHumanReview),
		Message:   output.Notes,
	}, nil
}

// releaseFailureNote words the failure by class so the operator can tell an
// unreachable GitHub from a rejected call. Both error strings are redacted.
func releaseFailureNote(err error) string {
	if stderrors.Is(err, githubreview.ErrReleaseUnreachable) {
		return "release creation could not reach GitHub: " + git.RedactToken(err.Error())
	}
	return "GitHub rejected the release: " + git.RedactToken(err.Error())
}

// applyPostPushChecks runs the post-push checks in order: release creation
// first, then the image check. The release is created before the image check
// so a missing release is reported even when the image result would mask it.
// It returns a non-nil terminal result when either check fails closed.
func (s *aiReviewStep) applyPostPushChecks(
	ctx context.Context,
	md *agentlib.Markdown,
	result *ResultOutput,
	owner, name string,
	output *ReviewOutput,
	workdirShouldCleanup *bool,
) (*agentlib.Result, error) {
	terminal, err := s.applyReleaseCreation(
		ctx, md, result, owner, name, output, workdirShouldCleanup,
	)
	if err != nil || terminal != nil {
		return terminal, err
	}
	return s.applyImageCheck(ctx, md, result, owner, name, output, workdirShouldCleanup)
}

// applyImageCheck evaluates the post-push image-existence check. It is
// called only when the pushed tag is confirmed on the remote, so the
// released tag is known to exist before any registry is consulted.
//
// The check never blocks a release for a reason other than a genuinely
// absent image:
//   - repo never opted in (no block, autoBuild false/absent) → expected
//     false, exists false, no failure, no note.
//   - .maintainer.yaml absent at the tag (ErrFileNotFound) → same as never
//     opted in.
//   - autoBuild true with an empty destinations list → expected false,
//     exists false, a note naming the config gap.
//   - fetch / parse / registry error → expected true, exists false, a note
//     naming the error and the probed reference; the release still closes.
//   - autoBuild true with at least one destination → probe the primary
//     destination, waiting up to imageWaitBudget for an asynchronous build to
//     land. Present → exists true. Still absent at the deadline → a failed
//     check routed to human_review.
//
// The returned *agentlib.Result is non-nil only on the genuinely-absent
// terminal path; the caller then skips the Done transition.
func (s *aiReviewStep) applyImageCheck(
	ctx context.Context,
	md *agentlib.Markdown,
	result *ResultOutput,
	owner, name string,
	output *ReviewOutput,
	workdirShouldCleanup *bool,
) (*agentlib.Result, error) {
	exp := s.resolveImageExpectation(ctx, owner, name, result.LocalTag)
	output.Checks.ImageExpected = exp.expected
	output.Checks.ImageOptIn = exp.optIn
	output.Checks.ImageExists = false
	if exp.note != "" {
		output.Notes = appendReviewNote(output.Notes, exp.note)
	}
	if !exp.probe {
		return nil, nil
	}

	imageRef := exp.imageHost + "/" + owner + "/" + name + ":" + result.LocalTag
	exists, err := s.waitForManifest(ctx, imageRef)
	if err != nil {
		output.Notes = appendReviewNote(
			output.Notes,
			"image check failed for "+imageRef+": "+err.Error(),
		)
		return nil, nil
	}
	if exists {
		output.Checks.ImageExists = true
		return nil, nil
	}

	// Genuinely absent: the release produced no deployable artifact.
	// Route straight to human_review with NeedsInput — an absent image
	// does not change on retry, so the Failed status (a transient
	// infrastructure signal) would re-run the push and the LLM call.
	output.Overall = OverallFail
	output.Approved = false
	if !slices.Contains(output.FailedChecks, CheckImage) {
		output.FailedChecks = append(output.FailedChecks, CheckImage)
	}
	output.Notes = appendReviewNote(output.Notes, "image not found: "+imageRef)
	section, err := agentlib.MarshalSectionTyped(ctx, "## Review", *output)
	if err != nil {
		return nil, errors.Wrapf(ctx, err, "ai_review: marshal ## Review section")
	}
	md.ReplaceSection(section)
	*workdirShouldCleanup = true
	return &agentlib.Result{
		Status:    agentlib.AgentStatusNeedsInput,
		NextPhase: string(domain.TaskPhaseHumanReview),
		Message:   output.Notes,
	}, nil
}

// waitForManifest polls the registry until the manifest appears, the wait
// budget expires, or the context is cancelled.
//
// It returns (true, nil) as soon as the manifest is served. Otherwise it
// returns false plus the LAST error observed — nil when every probe answered
// cleanly and simply found nothing, which is the genuine-absence case, and
// non-nil when the registry could not be asked, which is an infrastructure
// fact the caller reports as a note rather than a failed release.
//
// The loop exists because the build is asynchronous. A single probe is what
// reported `image_exists: false` on a healthy bborbe/agent-task-executor
// v0.57.5 release whose build Job had not even been created yet.
func (s *aiReviewStep) waitForManifest(
	ctx context.Context,
	imageRef string,
) (bool, error) {
	deadline := time.Now().Add(s.imageWaitBudget)
	var lastErr error
	for {
		exists, err := s.imageRegistry.ManifestExists(ctx, imageRef)
		if err != nil {
			lastErr = err
		} else {
			// A clean answer clears any earlier transport error: the
			// registry is reachable and this tag is genuinely absent.
			lastErr = nil
			if exists {
				return true, nil
			}
		}
		if !time.Now().Before(deadline) {
			return false, lastErr
		}
		select {
		case <-ctx.Done():
			// A cancelled wait is NOT an absence: we stopped asking before the
			// answer existed. Returning a non-nil error routes the caller to the
			// note-and-close path, so a deadline-exceeded release never reads as
			// "no image was built".
			return false, errors.Wrapf(
				ctx, ctx.Err(), "image check cancelled while waiting for %s", imageRef,
			)
		case <-time.After(s.imagePollInterval):
		}
	}
}

// imageExpectation is the outcome of resolving the dockerBuild opt-in.
type imageExpectation struct {
	probe     bool
	expected  bool
	imageHost string
	optIn     ImageOptIn
	note      string
}

// resolveImageExpectation fetches .maintainer.yaml at the released tag and
// resolves the dockerBuild opt-in. It never returns an error: fetch, parse
// and config-gap conditions are carried as a non-fatal note so the release
// still closes.
func (s *aiReviewStep) resolveImageExpectation(
	ctx context.Context,
	owner, name, tag string,
) imageExpectation {
	raw, err := s.maintainerConfig.Fetch(ctx, owner, name, tag)
	if err != nil {
		if stderrors.Is(err, maintainerconfig.ErrFileNotFound) {
			glog.V(2).Infof(
				"ai_review image check: .maintainer.yaml absent at tag=%s — repo never opted in",
				tag,
			)
			return imageExpectation{optIn: ImageOptInNoConfig}
		}
		return imageExpectation{
			expected: true,
			optIn:    ImageOptInSkipped,
			note:     "image check could not fetch .maintainer.yaml: " + err.Error(),
		}
	}
	expected, imageHost, destinationsEmpty, err := maintainerconfig.ParseDockerBuild(ctx, raw)
	if err != nil {
		return imageExpectation{
			expected: true,
			optIn:    ImageOptInSkipped,
			note:     "image check could not parse .maintainer.yaml: " + err.Error(),
		}
	}
	if destinationsEmpty {
		return imageExpectation{
			optIn: ImageOptInEmptyDestinations,
			note:  "dockerBuild.destinations is empty",
		}
	}
	if !expected {
		return imageExpectation{optIn: ImageOptInNone}
	}
	return imageExpectation{
		probe: true, expected: true, imageHost: imageHost, optIn: ImageOptInAutoBuild,
	}
}

// appendReviewNote joins a non-fatal note onto the existing notes string.
func appendReviewNote(existing, note string) string {
	if existing == "" {
		return note
	}
	return existing + "; " + note
}

// reconcilePostPush derives the ## Result outcome from the post-push
// remote observation and writes the downgrade when the remote does not
// confirm the release.
//
// It returns confirmed=true only when the remote carries the planned tag
// at the recorded short SHA (the `released` outcome survives). The second
// return value is the ## Result error text — empty when `released` was
// kept — so the caller can carry the same reason into the review notes.
// The error is non-nil only when the downgrade write itself fails.
//
// Outcomes by row of the post-push decision table:
//   - consult skipped (missing clone_url / ref / tag) → no rewrite.
//   - tag present at the expected commit (prefix match) → no rewrite;
//     `released` is KEPT even when the push reported an error, because
//     the remote is the authority.
//   - tag present at a different commit → downgrade, error names the
//     observed SHA.
//   - tag absent → downgrade, error names the push error when there was
//     one (with its classified category) or the missing tag otherwise.
//   - consult errored → downgrade, fail-closed: "remote verification
//     failed: ..." with the classified category of the consult error.
func (s *aiReviewStep) reconcilePostPush(
	ctx context.Context,
	md *agentlib.Markdown,
	result *ResultOutput,
	obs remoteObservation,
	pushErr error,
) (confirmed bool, downgrade string, err error) {
	if !obs.Consulted {
		return false, "", nil
	}
	taskID, _ := md.Frontmatter.String("task_identifier")
	confirmed = obs.Err == nil && obs.SHA != "" &&
		strings.HasPrefix(obs.SHA, result.CommitSHA)
	outcome := ResultOutcomeFailed
	if confirmed {
		outcome = ResultOutcomeReleased
	}
	glog.V(2).Infof(
		"ai_review post-push: task_id=%s tag=%s observed_remote_sha=%s outcome=%s err=%s",
		taskID,
		result.LocalTag,
		obs.SHA,
		outcome,
		git.RedactToken(errorText(obs.Err)),
	)
	if confirmed {
		return true, "", nil
	}
	category, message := classifyPostPushFailure(obs, pushErr, result)
	if err := s.writeFailureResult(ctx, md, category, message); err != nil {
		return false, "", err
	}
	if pushErr != nil {
		// The push-error row keeps its own review note ("push failed: …");
		// returning an empty downgrade leaves it intact.
		return false, "", nil
	}
	return false, message, nil
}

// classifyPostPushFailure maps a failed post-push observation onto the
// ## Result error category + message. The tag-at-a-different-commit and
// tag-absent rows have no git error to classify and pass
// git.ErrorCategoryUnknown explicitly (git.ClassifyError(nil) returns the
// empty sentinel, which omitempty would silently drop).
func classifyPostPushFailure(
	obs remoteObservation,
	pushErr error,
	result *ResultOutput,
) (git.ErrorCategory, string) {
	if obs.Err != nil {
		return git.ClassifyError(
			obs.Err,
		), "remote verification failed: " + obs.Err.Error()
	}
	if obs.SHA != "" {
		return git.ErrorCategoryUnknown, "superseded: remote tag " + result.LocalTag +
			" points at " + obs.SHA
	}
	if pushErr != nil {
		return git.ClassifyError(pushErr), pushErr.Error()
	}
	return git.ErrorCategoryUnknown, "remote does not carry tag " + result.LocalTag
}

// errorText returns err.Error() or "" for a nil error — used to keep the
// reconciliation log line free of a nil-pointer dereference.
func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// remoteObservation is the outcome of one remote consult. Consulted=false
// means the skip guard fired (missing clone_url / ref / tag) and the remote
// was never asked — no reconciliation may run on that observation.
type remoteObservation struct {
	Consulted bool
	SHA       string
	Err       error
}

// consultRemoteTag asks the remote which commit, if any, sits at
// refs/tags/<tag>. It mirrors checkReviewOverride's auth + timeout model:
// authed URL from the task frontmatter, bounded by the existing
// lsRemoteTimeout. It NEVER calls ClassifyError and never retries.
//
// The tag argument is the BARE tag (e.g. "v1.0.0") — LsRemote prepends
// "refs/tags/" itself, so passing the prefixed form would query
// refs/tags/refs/tags/<tag>.
func (s *aiReviewStep) consultRemoteTag(
	ctx context.Context,
	md *agentlib.Markdown,
	tag string,
) remoteObservation {
	cloneURL, _ := md.Frontmatter.String("clone_url")
	ref, _ := md.Frontmatter.String("ref")
	if cloneURL == "" || ref == "" || tag == "" {
		return remoteObservation{Consulted: false}
	}
	authedURL := injectToken(normalizeCloneURLToHTTPS(cloneURL), s.ghToken)
	// Bound the network round-trip — a stalled GitHub must not block
	// the review step indefinitely.
	lsCtx, cancel := context.WithTimeout(ctx, lsRemoteTimeout)
	defer cancel()
	sha, err := s.ops.LsRemote(lsCtx, authedURL, ref, tag)
	return remoteObservation{Consulted: true, SHA: sha, Err: err}
}

// writeFailureResult rewrites the ## Result section to the documented
// non-success shape: Outcome=failed, Path=direct-push, ErrorCategory +
// Error populated, CommitSHA / Tag / Workdir / LocalTag empty (the
// two-shape contract in pkg/result_output.go).
//
// It touches ONLY ## Result — never ## Review, ## Review Warning, or the
// frontmatter. Callers must pass a non-empty category: git.ClassifyError
// returns the empty sentinel for a nil error, which omitempty would
// silently drop from the emitted JSON.
func (s *aiReviewStep) writeFailureResult(
	ctx context.Context,
	md *agentlib.Markdown,
	category git.ErrorCategory,
	message string,
) error {
	output := ResultOutput{
		Outcome:       ResultOutcomeFailed,
		Path:          ResultPathDirectPush,
		ErrorCategory: category,
		Error:         message,
	}
	section, err := agentlib.MarshalSectionTyped(ctx, "## Result", output)
	if err != nil {
		// Failing to marshal the failure is a real error — surface it so
		// the framework records the panic-equivalent rather than swallowing.
		return errors.Wrapf(ctx, err, "ai_review: marshal ## Result section (failed)")
	}
	md.ReplaceSection(section)
	return nil
}

// finishHumanReview writes the ## Review section (with the failed
// check set) and returns Failed/human_review. The workdir cleanup
// sentinel is set so the deferred cleanup runs AFTER the section
// has been written — the operator triage reads the task page, not
// the on-disk clone.
func (s *aiReviewStep) finishHumanReview(
	ctx context.Context,
	md *agentlib.Markdown,
	output ReviewOutput,
	workdirShouldCleanup *bool,
) (*agentlib.Result, error) {
	section, err := agentlib.MarshalSectionTyped(ctx, "## Review", output)
	if err != nil {
		return nil, errors.Wrapf(ctx, err, "ai_review: marshal ## Review section")
	}
	md.ReplaceSection(section)
	*workdirShouldCleanup = true
	return &agentlib.Result{
		Status:    agentlib.AgentStatusFailed,
		NextPhase: string(domain.TaskPhaseHumanReview),
		Message:   output.Notes,
	}, nil
}

// checkReviewOverride is the spec-064 ai_review-side sub-decision on
// the `!approved` path. It consults the remote ONCE (via
// consultRemoteTag) to confirm whether the planned version's tag is
// already at the agent's expected SHA (a release was already published)
// or at a different SHA (a later release won the slot).
//
// On a non-empty observed SHA it returns a populated
// *ReviewWarningOutput; the caller (Run) will route to
// finishReviewOverride which writes the ## Review Warning block and
// closes the task as `completed`. On an empty result or LsRemote
// error it returns nil — the existing human_review path stands
// unchanged. The second return value is the raw observation, which the
// caller reconciles ## Result against WITHOUT asking the remote again;
// the error message is passed through RedactToken before logging so a
// leak of the GitHub auth token in the wrapped stderr cannot reach
// the log stream.
func (s *aiReviewStep) checkReviewOverride(
	ctx context.Context,
	md *agentlib.Markdown,
	output *ReviewOutput,
	result *ResultOutput,
) (*ReviewWarningOutput, remoteObservation) {
	obs := s.consultRemoteTag(ctx, md, result.LocalTag)
	if !obs.Consulted {
		return nil, obs
	}
	if obs.Err != nil {
		glog.V(2).Infof(
			"ai_review review-override: tag=%s err=%s",
			result.LocalTag,
			git.RedactToken(obs.Err.Error()),
		)
		return nil, obs
	}
	if obs.SHA == "" {
		glog.V(2).Infof(
			"ai_review review-override: tag=%s sha=empty (no override)",
			result.LocalTag,
		)
		return nil, obs
	}
	failedChecks := append([]string{}, output.FailedChecks...)
	note := fmt.Sprintf(
		"review rejected (%s) but remote confirms release at %s",
		strings.Join(failedChecks, ","),
		obs.SHA,
	)
	return &ReviewWarningOutput{
		FailedChecks:      failedChecks,
		PlannedVersion:    result.LocalTag,
		ObservedRemoteSHA: obs.SHA,
		Note:              note,
	}, obs
}

// finishReviewOverride writes BOTH the existing ## Review section
// (the rejected verdict, preserved durably) AND the new ## Review
// Warning block. It rewrites the frontmatter to status: completed /
// phase: done and returns Done / NextPhase=done — same shape as the
// existing happy-path finishApproved. The workdir cleanup sentinel
// is set so the deferred cleanup runs AFTER the section writes.
func (s *aiReviewStep) finishReviewOverride(
	ctx context.Context,
	md *agentlib.Markdown,
	output ReviewOutput,
	warning *ReviewWarningOutput,
	workdirShouldCleanup *bool,
) (*agentlib.Result, error) {
	reviewSection, err := agentlib.MarshalSectionTyped(ctx, "## Review", output)
	if err != nil {
		return nil, errors.Wrapf(ctx, err, "ai_review: marshal ## Review section")
	}
	md.ReplaceSection(reviewSection)
	warningSection, err := agentlib.MarshalSectionTyped(
		ctx,
		"## Review Warning",
		warning,
	)
	if err != nil {
		return nil, errors.Wrapf(ctx, err, "ai_review: marshal ## Review Warning section")
	}
	md.ReplaceSection(warningSection)
	md.Frontmatter["status"] = "completed"
	md.Frontmatter["phase"] = "done"
	*workdirShouldCleanup = true
	glog.V(2).Infof(
		"ai_review review-override: tag=%s observed_remote_sha=%s",
		warning.PlannedVersion,
		warning.ObservedRemoteSHA,
	)
	return &agentlib.Result{
		Status:    agentlib.AgentStatusDone,
		NextPhase: "done",
	}, nil
}

// writeShortCircuit handles the Result.Outcome != released path. The
// failed result shape carries neither a tag nor a commit by contract, so
// the planned tag is derived from ## Plan (the same expression execution
// and the faithfulness check use) and the remote is consulted ONCE for it
// through consultRemoteTag — that helper owns the skip guard, the auth
// injection, and the lsRemoteTimeout bound.
//
// The observation alone decides the routing:
//   - consult skipped (missing clone_url / ref / planned tag) → park
//   - consult errored (including the timeout deadline) → park
//   - remote does not carry the tag (empty SHA) → park
//   - remote carries the tag (non-empty SHA) → close done
//
// The ## Review block it writes reports `tag_exists` from the observation
// (never a literal), reports `tag_at_expected_sha` as false — a `failed`
// page records no release commit, so the check has nothing to compare
// against and is never evaluated here — and carries notes containing the
// literal "short-circuit" plus the planned tag and the observed state.
//
// "Park" deliberately returns AgentStatusDone / human_review rather than
// AgentStatusFailed: a Failed status preserves the incoming `phase:
// ai_review` in the deliverer and re-triggers the record forever, while
// Done + human_review resolves to a phase the executor does not re-trigger.
// An unasked or unreachable remote is never evidence of a release, so
// `done` is reachable only on a positive observation.
func (s *aiReviewStep) writeShortCircuit(
	ctx context.Context,
	md *agentlib.Markdown,
	plan *PlanOutput,
) (*agentlib.Result, error) {
	tag := strings.TrimPrefix(plan.NextVersionHeader, "## ")
	obs := s.consultRemoteTag(ctx, md, tag)
	tagExists := obs.Consulted && obs.Err == nil && obs.SHA != ""
	output := ReviewOutput{
		Approved: true,
		Checks: ReviewChecks{
			TagExists:                tagExists,
			TagAtExpectedSHA:         false,
			ChangelogHeaderRewritten: true,
			FaithfulnessOK:           true,
			ImageExpected:            false,
			ImageOptIn:               ImageOptInSkipped,
			ImageExists:              false,
		},
		Overall: OverallPass,
		Notes:   shortCircuitNotes(obs, tag),
	}
	section, err := agentlib.MarshalSectionTyped(ctx, "## Review", output)
	if err != nil {
		return nil, errors.Wrapf(ctx, err, "ai_review: marshal ## Review section")
	}
	md.ReplaceSection(section)
	taskID, _ := md.Frontmatter.String("task_identifier")
	decision := "human_review"
	reason := shortCircuitReason(obs)
	if tagExists {
		decision = "done"
	}
	glog.V(2).Infof(
		"ai_review short-circuit: task_id=%s tag=%s observed_remote_sha=%s decision=%s reason=%s err=%s",
		taskID,
		tag,
		obs.SHA,
		decision,
		reason,
		git.RedactToken(errorText(obs.Err)),
	)
	// An unasked, errored, or tag-absent remote is not evidence of a
	// release: park for a human. Err is evaluated before the SHA so a
	// partial observation never reaches "done".
	if !tagExists {
		return &agentlib.Result{
			Status:    agentlib.AgentStatusDone,
			NextPhase: string(domain.TaskPhaseHumanReview),
		}, nil
	}
	return &agentlib.Result{
		Status:    agentlib.AgentStatusDone,
		NextPhase: "done",
	}, nil
}

// shortCircuitReason names which observation state drove the routing.
func shortCircuitReason(obs remoteObservation) string {
	switch {
	case !obs.Consulted:
		return "skipped"
	case obs.Err != nil:
		return "failed"
	case obs.SHA != "":
		return "present"
	default:
		return "absent"
	}
}

// shortCircuitNotes describes the failed-outcome short-circuit for the
// ## Review notes: the literal "short-circuit", the planned tag, and the
// observed state (tag present / tag absent / consult skipped / consult
// failed). Error text is redacted before it reaches the durable page.
func shortCircuitNotes(obs remoteObservation, tag string) string {
	planned := tag
	if planned == "" {
		planned = "the plan carried no next-version header"
	}
	switch {
	case !obs.Consulted:
		return "short-circuit: remote consult skipped because clone_url, ref, or the planned tag (" +
			planned + ") is missing; task parked for human review"
	case obs.Err != nil:
		return "short-circuit: remote consult failed for tag " + planned + ": " +
			git.RedactToken(obs.Err.Error()) + "; task parked for human review"
	case obs.SHA != "":
		return "short-circuit: release confirmed, remote carries tag " + planned +
			" at " + obs.SHA + "; task closed"
	default:
		return "short-circuit: remote does not carry tag " + planned +
			"; task parked for human review"
	}
}

// checkUnexpectedFileChange inspects the release commit's touched
// files. On deviation from the expected set (CHANGELOG.md + detected
// plugin manifests) it sets checks.UnexpectedFileChange=true and
// appends the failed-check name.
//
// Returns the diff (committed - expected) for the UnexpectedFiles
// output slice. On workdir-empty short-circuit the check is skipped
// silently and an empty diff is returned.
//
// On CommittedFiles error the check reports an infrastructure error:
// checks.UnexpectedFileChange stays false and nothing is appended to
// failedChecks, because "the diff could not be read" is not "the
// commit touched unexpected files". The caller rolls the returned
// error up into OverallInfraError, which outranks a content failure.
//
// isSubsetIncludingChangelog is the same shared helper used by
// steps_execution.go (guardCommittedFiles): committed must be a subset
// of allowed AND contain changelogFileName. This allows a detected
// manifest that was already at the target version (byte-identical →
// absent from the commit) to not fail the release, while any file
// outside the allowed set still fails closed.
func (s *aiReviewStep) checkUnexpectedFileChange(
	ctx context.Context,
	checks *ReviewChecks,
	result *ResultOutput,
	failedChecks *[]string,
) ([]string, error) {
	if result.Workdir == "" {
		return nil, nil
	}
	files, err := s.ops.CommittedFiles(ctx, result.Workdir)
	if err != nil {
		glog.V(2).Infof(
			"ai_review: check=%s skipped: CommittedFiles error (infra): %v",
			CheckUnexpectedFileChange,
			err,
		)
		return nil, errors.Wrapf(ctx, err, "ai_review: CommittedFiles")
	}
	// The expected set: CHANGELOG.md + detected plugin manifests.
	// We invoke plugin.DetectManifests even when result.Workdir is
	// non-empty — same as steps_execution.go. Detected manifests
	// extend the expected set.
	expected := []string{changelogFileName}
	detected, derr := plugin.DetectManifests(ctx, result.Workdir)
	if derr != nil {
		glog.Warningf("ai_review: DetectManifests failed: %v", derr)
		// Fall through with just the changelog in the expected set
		// — any extra detected manifest in `files` will then
		// surface as a (false) unexpected-file, which is the safer
		// bias.
	} else {
		expected = append(expected, detected...)
	}
	if !isSubsetIncludingChangelog(files, expected) {
		checks.UnexpectedFileChange = true
		*failedChecks = append(*failedChecks, CheckUnexpectedFileChange)
		glog.V(2).Infof(
			"ai_review: check=%s result=false: committed=%v expected=%v",
			CheckUnexpectedFileChange,
			files,
			expected,
		)
		return diffStringSet(files, expected), nil
	}
	glog.V(2).Infof("ai_review: check=%s result=true", CheckUnexpectedFileChange)
	return nil, nil
}

// faithfulnessBaselineRev is the revision the original ## Unreleased
// baseline is read from in the workdir. HEAD^ is the commit the release was
// cut on — the commit execution cloned (the remote's default-branch HEAD),
// whose child HEAD is the release commit execution committed on top. The
// final body is read from HEAD, so both sides of the comparison come from
// one workdir clone instead of the planning-time snapshot at the task's ref.
const faithfulnessBaselineRev = "HEAD^"

// checkFaithfulness invokes the ClaudeRunner once with the embedded
// faithfulness prompt + the original ## Unreleased baseline + the final
// body, parses the response, and updates checks.FaithfulnessOK and
// PerEntry accordingly. The returned overall string is OverallPass,
// OverallFail, or OverallUnknown; the perEntry slice is the flat
// mapping (per_entry + extras-with-Verdict=hallucinated).
//
// The baseline is re-derived at review time from the commit being cut
// (HEAD^, the parent of the release commit in result.Workdir) via
// ops.FileAtCommit — the same tree the final body is read from — never from
// plan.OriginalUnreleased, which was captured at planning time from the
// task's ref. A bullet merged between planning and execution is present in
// the cut commit's ## Unreleased and must read `present`, not
// `hallucinated`.
//
// On LLM error or parse error: OverallUnknown — perEntry left empty,
// FaithfulnessOK=false, CheckFaithfulness recorded in failedChecks.
// On an unreadable baseline (git error or missing ## Unreleased heading):
// an error is returned and the caller rolls it up as an infra error, never
// a content verdict.
//
// heading is the plan.NextVersionHeader text (e.g. "## v1.2.8") and
// is passed to changelog.ExtractSectionBody to extract the matching
// section from the on-disk CHANGELOG.md.
func (s *aiReviewStep) checkFaithfulness(
	ctx context.Context,
	plan *PlanOutput,
	result *ResultOutput,
	checks *ReviewChecks,
	failedChecks *[]string,
) (string, []FaithfulnessVerdict, error) {
	// A commit-built section has no "original" to be faithful to: its
	// entries ARE the commit subjects, and plan.OriginalUnreleased is
	// empty by construction on this path. Running the check anyway makes
	// every bullet look non-derivable, so the release is rejected and
	// never pushed — for every opted-in repo, on every release.
	if plan.FromCommit != "" {
		checks.FaithfulnessOK = true
		return OverallPass, nil, nil
	}
	if result.Workdir == "" {
		// No workdir → no final body to read. Cannot run the
		// semantic check; mark unknown so the operator triages.
		checks.FaithfulnessOK = false
		*failedChecks = append(*failedChecks, CheckFaithfulness)
		return OverallUnknown, nil, nil
	}
	changelogPath := filepath.Join(result.Workdir, changelogFileName)
	content, err := os.ReadFile(
		changelogPath,
	) // #nosec G304 -- workdir is os.TempDir-rooted; filename is constant
	if err != nil {
		// The workdir was named but the CHANGELOG could not be read —
		// typically a cross-pod hop left a deterministic path that does
		// not exist. That is an infrastructure fault, not a content
		// verdict; report it as such.
		glog.Warningf("ai_review: read CHANGELOG failed (infra): %v", err)
		checks.FaithfulnessOK = false
		return "", nil, errors.Wrapf(ctx, err, "ai_review: read CHANGELOG")
	}
	// ExtractSectionBody takes the heading TEXT (the part after
	// "## "), so strip the "## " prefix from plan.NextVersionHeader.
	headingText := strings.TrimPrefix(plan.NextVersionHeader, "## ")
	finalBody, err := changelog.ExtractSectionBody(ctx, content, headingText)
	if err != nil {
		glog.Warningf("ai_review: extract section body failed (infra): %v", err)
		checks.FaithfulnessOK = false
		return "", nil, errors.Wrapf(ctx, err, "ai_review: extract section body")
	}
	// Baseline from HEAD^ (the cut commit), not the planning snapshot at ref.
	originalBody, _, err := s.readFaithfulnessBaseline(ctx, result)
	if err != nil {
		checks.FaithfulnessOK = false
		return "", nil, err
	}
	prompt := prompts.ChangelogFaithfulnessPrompt() +
		"\n\n## Original ## Unreleased body\n\n" + originalBody +
		"\n\n## Final " + plan.NextVersionHeader + " body\n\n" + finalBody
	claudeResult, err := s.runner.Run(ctx, prompt)
	if err != nil {
		glog.Warningf("ai_review: faithfulness LLM call failed: %v", err)
		checks.FaithfulnessOK = false
		*failedChecks = append(*failedChecks, CheckFaithfulness)
		return OverallUnknown, nil, nil
	}
	resp, err := prompts.ParseFaithfulnessResponse(ctx, claudeResult.Result)
	if err != nil {
		glog.Warningf("ai_review: parse faithfulness response failed: %v", err)
		checks.FaithfulnessOK = false
		*failedChecks = append(*failedChecks, CheckFaithfulness)
		return OverallUnknown, nil, nil
	}

	// Map FaithfulnessLLMResponse → flat ReviewOutput.PerEntry list.
	// per_entry is appended verbatim; extras is appended with
	// Verdict=FaithfulnessHallucinated (the LLM's per-extras
	// verdict is always "hallucinated" by parser contract).
	perEntry := make([]FaithfulnessVerdict, 0, len(resp.PerEntry)+len(resp.Extras))
	for _, e := range resp.PerEntry {
		perEntry = append(perEntry, FaithfulnessVerdict{
			Entry:   e.Entry,
			Verdict: e.Verdict,
			Note:    e.Note,
		})
	}
	for _, e := range resp.Extras {
		perEntry = append(perEntry, FaithfulnessVerdict{
			Entry:   e.Entry,
			Verdict: FaithfulnessHallucinated,
			Note:    e.Note,
		})
	}

	if resp.Overall == OverallPass {
		checks.FaithfulnessOK = true
		return OverallPass, perEntry, nil
	}
	checks.FaithfulnessOK = false
	*failedChecks = append(*failedChecks, CheckFaithfulness)
	return OverallFail, perEntry, nil
}

// readFaithfulnessBaseline re-derives the original ## Unreleased body from
// the commit being cut — HEAD^ in result.Workdir, the parent of the release
// commit HEAD — and returns the body plus the full resolved commit SHA.
// Both sides of the faithfulness comparison therefore come from one workdir
// clone: the final body is read from HEAD (the release commit execution
// created on top), the baseline from HEAD^ — so a bullet merged between
// planning and execution is present on both sides instead of reading as
// hallucinated. An unreadable baseline is returned as an error so the caller
// can roll it up as an infra error, never a content verdict.
func (s *aiReviewStep) readFaithfulnessBaseline(
	ctx context.Context,
	result *ResultOutput,
) (string, string, error) {
	baselineContent, baselineSHA, err := s.ops.FileAtCommit(
		ctx, result.Workdir, faithfulnessBaselineRev, changelogFileName,
	)
	if err != nil {
		return "", "", errors.Wrapf(ctx, err, "ai_review: read baseline CHANGELOG")
	}
	originalBody, err := changelog.ExtractUnreleasedBody(ctx, baselineContent)
	if err != nil {
		return "", "", errors.Wrapf(ctx, err, "ai_review: extract baseline ## Unreleased body")
	}
	glog.V(2).Infof(
		"ai_review: faithfulness baseline commit=%s (parent of release commit %s)",
		baselineSHA,
		result.CommitSHA,
	)
	return originalBody, baselineSHA, nil
}

// notesFor returns a human-readable one-liner naming each failed check,
// or "all checks passed" on success. Mirrors today's behavior.
func (s *aiReviewStep) notesFor(failedChecks []string, infraErr error) string {
	if infraErr != nil {
		return "infra error: " + infraErr.Error()
	}
	if len(failedChecks) == 0 {
		return "all checks passed"
	}
	return "failed checks: " + strings.Join(failedChecks, ", ")
}

// rollupVerdict aggregates the per-check failure state into the
// single Overall string and the boolean Approved flag. The "unknown"
// verdict from the LLM override is layered on top of the binary
// pass/fail rollup so the human reviewer sees the distinction
// between "checks failed" and "LLM unreachable".
func rollupVerdict(
	faithfulnessOverall string,
	failedChecks []string,
	infraErr error,
) (overall string, approved bool) {
	if infraErr != nil {
		// An infra error outranks every content verdict: the check could
		// not read its evidence, so its content conclusion is untrusted.
		// Precedence: infra_error > unknown > fail > pass.
		return OverallInfraError, false
	}
	overall = OverallPass
	approved = true
	if len(failedChecks) > 0 || faithfulnessOverall == OverallUnknown {
		overall = OverallFail
		approved = false
	}
	if faithfulnessOverall == OverallUnknown {
		// Override: when the LLM is unreachable we surface
		// "unknown" at the overall level per spec failure-mode
		// "LLM unavailability".
		overall = OverallUnknown
	}
	return overall, approved
}

// firstNonNilError returns the first non-nil error, or nil when all are nil.
func firstNonNilError(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// infraErrorText renders an infra error for ReviewOutput.InfraError.
func infraErrorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// diffStringSet returns the set difference a - b as a sorted slice.
// Used to populate ReviewOutput.UnexpectedFiles with the offending
// paths in deterministic order.
func diffStringSet(a, b []string) []string {
	set := make(map[string]struct{}, len(b))
	for _, v := range b {
		set[v] = struct{}{}
	}
	var out []string
	for _, v := range a {
		if _, ok := set[v]; !ok {
			out = append(out, v)
		}
	}
	slices.Sort(out)
	return out
}

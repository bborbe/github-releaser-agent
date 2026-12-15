// Copyright (c) 2026 Benjamin Borbe All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package pkg_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	agentlib "github.com/bborbe/agent"
	claudelib "github.com/bborbe/agent/claude"
	"github.com/bborbe/cqrs/base"
	"github.com/bborbe/github-releaser-agent/mocks"
	pkg "github.com/bborbe/github-releaser-agent/pkg"
	"github.com/bborbe/github-releaser-agent/pkg/changelog"
	"github.com/bborbe/github-releaser-agent/pkg/factory"
	"github.com/bborbe/github-releaser-agent/pkg/git"
	"github.com/bborbe/github-releaser-agent/pkg/githubreview"
	"github.com/bborbe/github-releaser-agent/pkg/maintainerconfig"
	libkafkamocks "github.com/bborbe/kafka/mocks"
	libtime "github.com/bborbe/time"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// mustJSON serializes v as a JSON string; panics on error (test helper).
func mustJSON(v interface{}) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// splitNonEmptyLines returns the non-blank lines of s.
func splitNonEmptyLines(s string) []string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		if strings.TrimSpace(line) != "" {
			out = append(out, line)
		}
	}
	return out
}

var _ = Describe("AIReviewStep", func() {

	var (
		fakeClient           *mocks.ReviewClient
		fakeRunner           *mocks.ClaudeRunnerMock
		fakeOps              *mocks.GitOps
		fakeImageRegistry    *mocks.ImageRegistryClient
		fakeMaintainerConfig *mocks.MaintainerConfigFetcher
		token                string
		step                 agentlib.Step
	)

	BeforeEach(func() {
		fakeClient = &mocks.ReviewClient{}
		fakeRunner = &mocks.ClaudeRunnerMock{}
		fakeOps = &mocks.GitOps{}
		fakeImageRegistry = &mocks.ImageRegistryClient{}
		fakeMaintainerConfig = &mocks.MaintainerConfigFetcher{}
		token = "test-token"
		step = pkg.NewAIReviewStep(
			fakeClient,
			fakeRunner,
			fakeOps,
			fakeImageRegistry,
			fakeMaintainerConfig,
			token,
		)
		// The image check waits for an asynchronous build in production.
		// Tests must not sleep for that budget: shrink it to a single probe
		// so an absent image still resolves immediately.
		pkg.SetImageWaitForTest(step, 0, 0)
	})

	// taskWithResult builds a task markdown with ## Result section.
	// Backticks cannot appear in Go raw string literals, so we build
	// the fenced JSON blocks via string concatenation. The plan embeds
	// original_unreleased + next_version_header, and the result embeds
	// workdir + local_tag so the new ai-review flow (faithfulness LLM
	// + workdir diff check + push) can be exercised end-to-end.
	// workdir is the on-disk workdir; pass the empty string for tests
	// that don't exercise the post-execution flow.
	taskWithResult := func(commitSHA, tag, outcome, workdir string) string {
		const fm = "---\n" +
			"status: in_progress\n" +
			"phase: ai_review\n" +
			"assignee: github-releaser-agent\n" +
			"task_type: github-release\n" +
			"repo: bborbe/example\n" +
			"task_identifier: gh-release-001\n" +
			"---\n\n"
		plan := "## Plan\n\n" +
			"```json\n" +
			`{"outcome":"ready","next_version":"1.0.0","next_version_header":"## v1.0.0","original_unreleased":"- feat: add foo\n"}` + "\n" +
			"```\n\n"
		result := "## Result\n\n" +
			"```json\n" +
			fmt.Sprintf(
				`{"outcome":%q,"path":"direct-push","commit_sha":%q,"tag":%q,"workdir":%q,"local_tag":%q}`,
				outcome,
				commitSHA,
				tag,
				workdir,
				tag,
			) + "\n" +
			"```\n"
		return fm + plan + result
	}

	taskWithFailedResult := func() string {
		const fm = "---\n" +
			"status: in_progress\n" +
			"phase: ai_review\n" +
			"assignee: github-releaser-agent\n" +
			"task_type: github-release\n" +
			"repo: bborbe/example\n" +
			"task_identifier: gh-release-001\n" +
			"clone_url: https://github.com/bborbe/example.git\n" +
			"ref: main\n" +
			"---\n\n"
		plan := "## Plan\n\n" +
			"```json\n" +
			`{"outcome":"ready","next_version":"0.7.0","next_version_header":"## v0.7.0"}` + "\n" +
			"```\n\n"
		result := "## Result\n\n" +
			"```json\n" +
			`{"outcome":"failed","error_category":"unknown","error":"clone failed"}` + "\n" +
			"```\n"
		return fm + plan + result
	}

	taskWithFailedResultNoRemote := func() string {
		const fm = "---\n" +
			"status: in_progress\n" +
			"phase: ai_review\n" +
			"assignee: github-releaser-agent\n" +
			"task_type: github-release\n" +
			"repo: bborbe/example\n" +
			"task_identifier: gh-release-001\n" +
			"---\n\n"
		plan := "## Plan\n\n" +
			"```json\n" +
			`{"outcome":"ready","next_version":"0.7.0","next_version_header":"## v0.7.0"}` + "\n" +
			"```\n\n"
		result := "## Result\n\n" +
			"```json\n" +
			`{"outcome":"failed","error_category":"unknown","error":"clone failed"}` + "\n" +
			"```\n"
		return fm + plan + result
	}

	taskWithMalformedResult := func() string {
		const fm = "---\n" +
			"status: in_progress\n" +
			"phase: ai_review\n" +
			"assignee: github-releaser-agent\n" +
			"task_type: github-release\n" +
			"repo: bborbe/example\n" +
			"task_identifier: gh-release-001\n" +
			"---\n\n"
		result := "## Result\n\n" +
			"```json\n" +
			`{"outcome": "released", "invalid-json` + "\n" +
			"```\n"
		return fm + result
	}

	taskWithoutResult := func() string {
		return "---\n" +
			"status: in_progress\n" +
			"phase: ai_review\n" +
			"assignee: github-releaser-agent\n" +
			"task_type: github-release\n" +
			"repo: bborbe/example\n" +
			"task_identifier: gh-release-001\n" +
			"---\n\n" +
			"## Plan\n\n" +
			"```json\n" +
			`{"outcome":"ready"}` + "\n" +
			"```\n"
	}

	taskWithoutRepo := func(outcome string) string {
		const fm = "---\n" +
			"status: in_progress\n" +
			"phase: ai_review\n" +
			"assignee: github-releaser-agent\n" +
			"task_type: github-release\n" +
			"task_identifier: gh-release-001\n" +
			"---\n\n"
		plan := "## Plan\n\n" +
			"```json\n" +
			`{"outcome":"ready"}` + "\n" +
			"```\n\n"
		result := "## Result\n\n" +
			"```json\n" +
			fmt.Sprintf(
				`{"outcome":%q,"path":"direct-push","commit_sha":"abc123","tag":"v1.0.0"}`,
				outcome,
			) + "\n" +
			"```\n"
		return fm + plan + result
	}

	// runStep is used for tests where the step is expected to return (result, nil).
	runStep := func(taskMD string) (*agentlib.Result, *agentlib.Markdown) {
		md, err := agentlib.ParseMarkdown(context.Background(), taskMD)
		Expect(err).NotTo(HaveOccurred())
		result, err := step.Run(context.Background(), md)
		Expect(err).NotTo(HaveOccurred())
		return result, md
	}

	// setupReleasedWorkdir prepares the on-disk workdir expected by the
	// new ai-review flow (faithfulness LLM + file-diff check) and
	// pre-configures fakeOps so the unexpected-file check passes.
	// Returns the path. Caller registers DeferCleanup if it needs the
	// directory to outlive Run (otherwise ai-review's own cleanup
	// removes it).
	setupReleasedWorkdir := func(workdir string) string {
		Expect(os.MkdirAll(workdir, 0o750)).To(Succeed())
		changelogContent := []byte(
			"# Changelog\n\n## v1.0.0\n\n- feat: add foo\n\n## Unreleased\n\n- old\n",
		)
		Expect(os.WriteFile(
			filepath.Join(workdir, "CHANGELOG.md"),
			changelogContent,
			0o600,
		)).To(Succeed())
		fakeOps.CommittedFilesReturns([]string{"CHANGELOG.md"}, nil)
		// Faithfulness baseline: the ## Unreleased body of the commit being
		// cut (HEAD^ in the workdir), from which the final v1.0.0 body was
		// rewritten.
		fakeOps.FileAtCommitReturns(
			[]byte("# Changelog\n\n## Unreleased\n\n- feat: add foo\n\n## v0.9.0\n\n- old\n"),
			"1111111111111111111111111111111111111111",
			nil,
		)
		return workdir
	}

	// stubFaithfulLLM wires fakeRunner to return a pass verdict
	// declaring the captured original `entry` was preserved. The
	// faithfulness prompt embeds the original_unreleased lines; the
	// stub inspects them so multi-entry plans produce multi-entry
	// verdicts in a single call.
	stubFaithfulLLM := func(originalUnreleased string) {
		lines := splitNonEmptyLines(originalUnreleased)
		perEntry := make([]map[string]string, 0, len(lines))
		for _, line := range lines {
			perEntry = append(perEntry, map[string]string{
				"entry":   line,
				"verdict": pkg.FaithfulnessPresent,
				"note":    "preserved",
			})
		}
		resp := map[string]interface{}{
			"per_entry": perEntry,
			"extras":    []map[string]string{},
			"overall":   pkg.OverallPass,
		}
		fakeRunner.RunReturns(&claudelib.ClaudeResult{Result: mustJSON(resp)}, nil)
	}

	// extractReview calls ExtractSection and returns the pointer result.
	// Fails the test if the section is missing or malformed.
	extractReview := func(md *agentlib.Markdown) *pkg.ReviewOutput {
		review, err := agentlib.ExtractSection[pkg.ReviewOutput](
			context.Background(),
			md,
			"## Review",
		)
		Expect(err).NotTo(HaveOccurred())
		return review
	}

	// extractReviewWarning returns the typed ReviewWarningOutput for
	// the `## Review Warning` block. Returns nil when the section is
	// absent (the override branch did not fire) — callers assert on
	// the typed fields directly.
	extractReviewWarning := func(md *agentlib.Markdown) *pkg.ReviewWarningOutput {
		warning, err := agentlib.ExtractSection[pkg.ReviewWarningOutput](
			context.Background(),
			md,
			"## Review Warning",
		)
		if err != nil {
			return nil
		}
		return warning
	}

	// extractResult returns the typed ResultOutput for the `## Result`
	// section, failing the test when the section is missing or malformed.
	extractResult := func(md *agentlib.Markdown) *pkg.ResultOutput {
		res, err := agentlib.ExtractSection[pkg.ResultOutput](
			context.Background(),
			md,
			"## Result",
		)
		Expect(err).NotTo(HaveOccurred())
		return res
	}

	// taskWithResultFull wires ## Result + frontmatter with the
	// `clone_url` and `ref` keys required by consultRemoteTag (the
	// default taskWithResult helper omits them, which trips the consult's
	// skip guard). Every reconciliation fixture must use this builder.
	taskWithResultFull := func(
		commitSHA, tag, outcome, workdir string,
	) string {
		const fm = "---\n" +
			"status: in_progress\n" +
			"phase: ai_review\n" +
			"assignee: github-releaser-agent\n" +
			"task_type: github-release\n" +
			"repo: bborbe/example\n" +
			"task_identifier: gh-release-001\n" +
			"clone_url: https://github.com/bborbe/example.git\n" +
			"ref: main\n" +
			"---\n\n"
		plan := "## Plan\n\n" +
			"```json\n" +
			`{"outcome":"ready","next_version":"1.0.0","next_version_header":"## v1.0.0","original_unreleased":"- feat: add foo\n"}` + "\n" +
			"```\n\n"
		result := "## Result\n\n" +
			"```json\n" +
			fmt.Sprintf(
				`{"outcome":%q,"path":"direct-push","commit_sha":%q,"tag":%q,"workdir":%q,"local_tag":%q}`,
				outcome,
				commitSHA,
				tag,
				workdir,
				tag,
			) + "\n" +
			"```\n"
		return fm + plan + result
	}

	// driveRejectingFaithfulnessLLM makes the LLM call return a
	// faithfulness fail (one entry silently dropped). The verifier is
	// configured to pass the structural checks (TagExists +
	// ResolveTagCommit) so the rollup is driven purely by
	// CheckFaithfulness.
	driveRejectingFaithfulnessLLM := func() {
		fakeClient.TagExistsReturns("abc123", nil)
		fakeClient.ResolveTagCommitReturns("abc123", nil)
		fakeClient.FetchChangelogReturns(
			[]byte("## v1.2.8\n\n- feat: add foo\n"),
			nil,
		)
		resp := map[string]interface{}{
			"per_entry": []map[string]string{
				{
					"entry":   "- fix: bar",
					"verdict": "silent-drop",
					"note":    "missing",
				},
			},
			"extras":  []map[string]string{},
			"overall": pkg.OverallFail,
		}
		fakeRunner.RunReturns(
			&claudelib.ClaudeResult{Result: mustJSON(resp)},
			nil,
		)
	}

	Describe("Name", func() {
		It("returns github-release-ai-review", func() {
			Expect(step.Name()).To(Equal("github-release-ai-review"))
		})
	})

	Describe("ShouldRun", func() {
		It("returns true, nil (always runs, idempotent overwrite)", func() {
			md, err := agentlib.ParseMarkdown(context.Background(), "")
			Expect(err).NotTo(HaveOccurred())
			shouldRun, err := step.ShouldRun(context.Background(), md)
			Expect(err).NotTo(HaveOccurred())
			Expect(shouldRun).To(BeTrue())
		})
	})

	Describe("Run", func() {
		// Default wiring for every Run test: pre-create a tmpdir,
		// write a CHANGELOG.md with the version section, and stub
		// the faithfulness LLM to a pass verdict. Individual tests
		// may override any of these in their own BeforeEach / It.
		var tmpDir string
		BeforeEach(func() {
			var err error
			tmpDir, err = os.MkdirTemp("", "air-test-*")
			Expect(err).NotTo(HaveOccurred())
			DeferCleanup(func() { _ = os.RemoveAll(tmpDir) })
			setupReleasedWorkdir(tmpDir)
			stubFaithfulLLM("- feat: add foo\n")
		})

		Context("7a. Happy path", func() {
			It("all three checks pass → approved:true, status:done, next_phase:done", func() {
				fakeClient.TagExistsReturns("abc123", nil)
				fakeClient.ResolveTagCommitReturns("abc123", nil)
				fakeClient.FetchChangelogReturns(
					[]byte("## v1.0.0\n\n- feat\n\n## Unreleased\n\n- old"),
					nil,
				)

				result, md := runStep(taskWithResult("abc123", "v1.0.0", "released", tmpDir))

				Expect(result.Status).To(Equal(agentlib.AgentStatusDone))
				Expect(result.NextPhase).To(Equal("done"))

				review := extractReview(md)
				Expect(review.Approved).To(BeTrue())
				Expect(review.Checks.TagExists).To(BeTrue())
				Expect(review.Checks.TagAtExpectedSHA).To(BeTrue())
				Expect(review.Checks.ChangelogHeaderRewritten).To(BeTrue())
				Expect(review.Notes).To(ContainSubstring("passed"))
			})
		})

		Context("7d-bis. Short-vs-full SHA equivalence (regression for prod-1)", func() {
			// Bug observed in prod 2026-06-01: execution step writes
			// Result.CommitSHA via `git rev-parse --short HEAD` (7 chars),
			// GitHub API returns 40 chars. Naive == compare false-positived
			// every release. Fix: bidirectional strings.HasPrefix match.
			It("short stored vs full from API → matches → approved:true", func() {
				short := "dcd3195"
				full := "dcd3195e3cca37862f4e612a7b14c4e00af6b935"
				fakeClient.TagExistsReturns("tag-sha", nil)
				fakeClient.ResolveTagCommitReturns(full, nil)
				fakeClient.FetchChangelogReturns(
					[]byte("## v0.9.0\n\n- feat"), nil,
				)

				result, md := runStep(taskWithResult(short, "v0.9.0", "released", tmpDir))

				Expect(result.Status).To(Equal(agentlib.AgentStatusDone))
				Expect(result.NextPhase).To(Equal("done"))

				review := extractReview(md)
				Expect(review.Approved).To(BeTrue())
				Expect(review.Checks.TagAtExpectedSHA).To(BeTrue())
			})

			It("full stored vs short from API → matches → approved:true", func() {
				short := "dcd3195"
				full := "dcd3195e3cca37862f4e612a7b14c4e00af6b935"
				fakeClient.TagExistsReturns("tag-sha", nil)
				fakeClient.ResolveTagCommitReturns(short, nil)
				fakeClient.FetchChangelogReturns(
					[]byte("## v0.9.0\n\n- feat"), nil,
				)

				result, md := runStep(taskWithResult(full, "v0.9.0", "released", tmpDir))

				Expect(result.Status).To(Equal(agentlib.AgentStatusDone))
				Expect(result.NextPhase).To(Equal("done"))

				review := extractReview(md)
				Expect(review.Approved).To(BeTrue())
				Expect(review.Checks.TagAtExpectedSHA).To(BeTrue())
			})

		})

		Context("7f. CHANGELOG top heading is a version (pass case)", func() {
			It("header rewritten to version → approved:true, status:done", func() {
				fakeClient.TagExistsReturns("abc123", nil)
				fakeClient.ResolveTagCommitReturns("abc123", nil)
				fakeClient.FetchChangelogReturns(
					[]byte("## v1.0.0\n\n- feat\n\n## Unreleased\n\n- old"),
					nil,
				)

				result, md := runStep(taskWithResult("abc123", "v1.0.0", "released", tmpDir))

				Expect(result.Status).To(Equal(agentlib.AgentStatusDone))
				review := extractReview(md)
				Expect(review.Approved).To(BeTrue())
			})
		})

		Context("7g. Short-circuit: Result.outcome != released", func() {
			It(
				"no HTTP calls, one LsRemote consult, approved:true, parked at human_review",
				func() {
					fakeOps.LsRemoteReturns("", nil)

					result, md := runStep(taskWithFailedResult())

					Expect(fakeClient.TagExistsCallCount()).To(Equal(0))
					Expect(fakeClient.ResolveTagCommitCallCount()).To(Equal(0))
					Expect(fakeClient.FetchChangelogCallCount()).To(Equal(0))

					Expect(fakeOps.LsRemoteCallCount()).To(Equal(1))
					Expect(result.Status).To(Equal(agentlib.AgentStatusDone))
					Expect(result.NextPhase).To(Equal("human_review"))

					review := extractReview(md)
					Expect(review.Approved).To(BeTrue())
					Expect(review.Checks.ChangelogHeaderRewritten).To(BeTrue())
				},
			)
		})

		Context("7h. Malformed ## Result JSON", func() {
			It("step returns wrapped error, no ## Review written", func() {
				md, err := agentlib.ParseMarkdown(context.Background(), taskWithMalformedResult())
				Expect(err).NotTo(HaveOccurred())
				result, err := step.Run(context.Background(), md)

				// Malformed JSON → step returns wrapped error (controller retries)
				Expect(result).To(BeNil())
				Expect(err).NotTo(BeNil())
				Expect(err.Error()).To(ContainSubstring("ai_review: extract ## Result section"))

				// No ## Review section written
				review, err := agentlib.ExtractSection[pkg.ReviewOutput](
					context.Background(), md, "## Review")
				Expect(err).To(HaveOccurred())
				Expect(review).To(BeNil())
			})
		})

		Context("7i. Missing ## Result section", func() {
			It("step returns wrapped error, no ## Review", func() {
				md, err := agentlib.ParseMarkdown(context.Background(), taskWithoutResult())
				Expect(err).NotTo(HaveOccurred())
				result, err := step.Run(context.Background(), md)

				// Missing section → step returns wrapped error (controller retries)
				Expect(result).To(BeNil())
				Expect(err).NotTo(BeNil())
				Expect(err.Error()).To(ContainSubstring("ai_review: extract ## Result section"))

				// No ## Review section written
				review, err := agentlib.ExtractSection[pkg.ReviewOutput](
					context.Background(), md, "## Review")
				Expect(err).To(HaveOccurred())
				Expect(review).To(BeNil())
			})
		})

		Context("7j. Missing frontmatter repo", func() {
			It("step returns wrapped error mentioning 'read frontmatter repo'", func() {
				md, err := agentlib.ParseMarkdown(context.Background(),
					taskWithoutRepo("released"))
				Expect(err).NotTo(HaveOccurred())
				result, err := step.Run(context.Background(), md)

				// Missing repo → step returns error
				Expect(result).To(BeNil())
				Expect(err).NotTo(BeNil())
				Expect(err.Error()).To(ContainSubstring("read frontmatter repo"))
			})
		})

		Context("7l. Step does NOT write ## Failure section", func() {
			It("failure case has no ## Failure section in markdown", func() {
				fakeClient.TagExistsReturns("", githubreview.ErrTagNotFound)
				fakeClient.FetchChangelogReturns(
					[]byte("## v1.0.0\n\n- feat\n"),
					nil,
				)

				_, md := runStep(taskWithResult("abc123", "v1.0.0", "released", tmpDir))

				fullMarkdown, err := md.Marshal(context.Background())
				Expect(err).NotTo(HaveOccurred())
				Expect(fullMarkdown).NotTo(ContainSubstring("## Failure"))
			})
		})

		// Spec 058 prompt 3 — Req 4: mapping boundary test. The
		// LLM returns per_entry + extras as separate lists; the
		// ai-review step flattens them into a single PerEntry list
		// with extras entries tagged Verdict=hallucinated. This
		// integration seam catches regressions where extras is
		// dropped or mis-mapped.
		Context(
			"FaithfulnessLLMResponse → ReviewOutput.PerEntry mapping flattens extras as hallucinated",
			func() {
				It(
					"flattens extras with Verdict=hallucinated in the order LLM emitted them",
					func() {
						faithfulResp := map[string]interface{}{
							"per_entry": []map[string]string{
								{"entry": "- feat: X", "verdict": "present", "note": "ok"},
								{"entry": "- fix: Y", "verdict": "silent-drop", "note": "gone"},
							},
							"extras": []map[string]string{
								{"entry": "- chore: Z", "verdict": "hallucinated", "note": "added"},
							},
							"overall": pkg.OverallFail,
						}
						fakeRunner.RunReturns(
							&claudelib.ClaudeResult{Result: mustJSON(faithfulResp)},
							nil,
						)

						result, md := runStep(
							taskWithResult("abc123", "v1.0.0", "released", tmpDir),
						)

						Expect(result.Status).To(Equal(agentlib.AgentStatusFailed))
						Expect(result.NextPhase).To(Equal("human_review"))

						review := extractReview(md)
						Expect(review.PerEntry).To(HaveLen(3))
						Expect(review.PerEntry[0]).To(Equal(pkg.FaithfulnessVerdict{
							Entry:   "- feat: X",
							Verdict: pkg.FaithfulnessPresent,
							Note:    "ok",
						}))
						Expect(review.PerEntry[1]).To(Equal(pkg.FaithfulnessVerdict{
							Entry:   "- fix: Y",
							Verdict: pkg.FaithfulnessSilentDrop,
							Note:    "gone",
						}))
						Expect(review.PerEntry[2]).To(Equal(pkg.FaithfulnessVerdict{
							Entry:   "- chore: Z",
							Verdict: pkg.FaithfulnessHallucinated,
							Note:    "added",
						}))
						Expect(review.Overall).To(Equal(pkg.OverallFail))
						Expect(review.FailedChecks).To(ContainElement(pkg.CheckFaithfulness))
					},
				)
			},
		)

		// Spec 058 prompt 3 — Req 8: faithful rewrite happy path.
		Context("faithful rewrite", func() {
			It("overall=pass, push happens, NextPhase=done", func() {
				fakeClient.TagExistsReturns("abc1234", nil)
				fakeClient.ResolveTagCommitReturns("abc1234", nil)
				fakeClient.FetchChangelogReturns(
					[]byte("## v1.2.8\n\n- feat: add foo\n- fix: bar\n"),
					nil,
				)

				result, md := runStep(taskWithResult("abc1234", "v1.2.8", "released", tmpDir))

				Expect(result.Status).To(Equal(agentlib.AgentStatusDone))
				Expect(result.NextPhase).To(Equal("done"))
				Expect(fakeOps.PushCallCount()).To(Equal(1))

				review := extractReview(md)
				Expect(review.Approved).To(BeTrue())
				Expect(review.Overall).To(Equal(pkg.OverallPass))
				Expect(review.FailedChecks).To(BeEmpty())
			})
		})

		// Spec 058 prompt 3 — Req 9: faithfulness failure modes.
		Context("faithfulness failures", func() {
			It(
				"silent-drop → overall=fail, failed_checks contains Faithfulness, no push, ## Review captured",
				func() {
					fakeClient.TagExistsReturns("abc1234", nil)
					fakeClient.ResolveTagCommitReturns("abc1234", nil)
					fakeClient.FetchChangelogReturns(
						[]byte("## v1.2.8\n\n- feat: add foo\n"),
						nil,
					)
					resp := map[string]interface{}{
						"per_entry": []map[string]string{
							{"entry": "- fix: bar", "verdict": "silent-drop", "note": "missing"},
						},
						"extras":  []map[string]string{},
						"overall": pkg.OverallFail,
					}
					fakeRunner.RunReturns(
						&claudelib.ClaudeResult{Result: mustJSON(resp)},
						nil,
					)
					DeferCleanup(func() { _ = os.RemoveAll(tmpDir) })

					result, md := runStep(taskWithResult("abc1234", "v1.2.8", "released", tmpDir))

					Expect(fakeOps.PushCallCount()).To(Equal(0))
					Expect(result.Status).To(Equal(agentlib.AgentStatusFailed))
					Expect(result.NextPhase).To(Equal("human_review"))

					review := extractReview(md)
					Expect(review.Approved).To(BeFalse())
					Expect(review.FailedChecks).To(ContainElement(pkg.CheckFaithfulness))
					Expect(review.Notes).To(ContainSubstring(pkg.CheckFaithfulness))
					Expect(review.PerEntry).To(ContainElement(pkg.FaithfulnessVerdict{
						Entry:   "- fix: bar",
						Verdict: pkg.FaithfulnessSilentDrop,
						Note:    "missing",
					}))
				},
			)

			It("hallucinated → overall=fail, per_entry contains hallucinated entry", func() {
				fakeClient.TagExistsReturns("abc1234", nil)
				fakeClient.ResolveTagCommitReturns("abc1234", nil)
				fakeClient.FetchChangelogReturns(
					[]byte("## v1.2.8\n\n- feat: add foo\n- chore: z\n"),
					nil,
				)
				resp := map[string]interface{}{
					"per_entry": []map[string]string{
						{"entry": "- feat: add foo", "verdict": "present"},
					},
					"extras": []map[string]string{
						{"entry": "- chore: z", "verdict": "hallucinated", "note": "added"},
					},
					"overall": pkg.OverallFail,
				}
				fakeRunner.RunReturns(
					&claudelib.ClaudeResult{Result: mustJSON(resp)},
					nil,
				)
				DeferCleanup(func() { _ = os.RemoveAll(tmpDir) })

				result, md := runStep(taskWithResult("abc1234", "v1.2.8", "released", tmpDir))

				Expect(fakeOps.PushCallCount()).To(Equal(0))
				Expect(result.Status).To(Equal(agentlib.AgentStatusFailed))
				Expect(result.NextPhase).To(Equal("human_review"))

				review := extractReview(md)
				Expect(review.Approved).To(BeFalse())
				Expect(review.PerEntry).To(ContainElement(pkg.FaithfulnessVerdict{
					Entry:   "- chore: z",
					Verdict: pkg.FaithfulnessHallucinated,
					Note:    "added",
				}))
			})

			It(
				"unexpected file change → overall=fail, unexpected_files lists the offending file",
				func() {
					fakeClient.TagExistsReturns("abc1234", nil)
					fakeClient.ResolveTagCommitReturns("abc1234", nil)
					fakeClient.FetchChangelogReturns(
						[]byte("## v1.2.8\n\n- feat: add foo\n"),
						nil,
					)
					fakeOps.CommittedFilesReturns(
						[]string{"CHANGELOG.md", "secrets.env"},
						nil,
					)
					DeferCleanup(func() { _ = os.RemoveAll(tmpDir) })

					result, md := runStep(taskWithResult("abc1234", "v1.2.8", "released", tmpDir))

					Expect(fakeOps.PushCallCount()).To(Equal(0))
					Expect(result.Status).To(Equal(agentlib.AgentStatusFailed))
					Expect(result.NextPhase).To(Equal("human_review"))

					review := extractReview(md)
					Expect(review.Approved).To(BeFalse())
					Expect(review.Checks.UnexpectedFileChange).To(BeTrue())
					Expect(review.UnexpectedFiles).To(ContainElement("secrets.env"))
					Expect(review.FailedChecks).To(ContainElement(pkg.CheckUnexpectedFileChange))
				},
			)
		})

		// Regression (task "A Release Task's Faithfulness Check Rejects a
		// Bullet Merged After Its Ref"): the faithfulness comparison is keyed
		// to the commit being cut (HEAD^ in the workdir), not to the
		// planning-time snapshot at the task's ref. A bullet merged after the
		// plan snapshot must read `present` (SC1); an invented bullet with no
		// counterpart in the cut-commit baseline must still read
		// `hallucinated` (SC2).
		Context("faithfulness baseline keyed to the cut commit (SC1/SC2)", func() {
			// driveFaithfulRunnerFromPrompt simulates the faithfulness LLM:
			// it parses the Original and Final blocks out of the prompt and
			// marks each final entry present iff the identical line appears in
			// the Original block, otherwise hallucinated. A build that feeds
			// the stale plan snapshot into the Original block therefore
			// reports the merged bullet as hallucinated — the pre-fix defect.
			driveFaithfulRunnerFromPrompt := func() {
				fakeRunner.RunStub = func(
					_ context.Context,
					prompt string,
				) (*claudelib.ClaudeResult, error) {
					const originalMarker = "\n\n## Original ## Unreleased body\n\n"
					originalStart := strings.Index(prompt, originalMarker)
					Expect(originalStart).NotTo(Equal(-1))
					originalStart += len(originalMarker)
					finalSep := strings.Index(prompt[originalStart:], "\n\n## Final ")
					Expect(finalSep).NotTo(Equal(-1))
					original := prompt[originalStart : originalStart+finalSep]
					const bodySep = " body\n\n"
					finalBodyOffset := strings.Index(
						prompt[originalStart+finalSep:],
						bodySep,
					)
					Expect(finalBodyOffset).NotTo(Equal(-1))
					finalBody := prompt[originalStart+finalSep+finalBodyOffset+len(bodySep):]
					originalLines := splitNonEmptyLines(original)
					perEntry := make([]map[string]string, 0, len(originalLines))
					for _, line := range originalLines {
						perEntry = append(perEntry, map[string]string{
							"entry":   line,
							"verdict": pkg.FaithfulnessPresent,
							"note":    "preserved",
						})
					}
					extras := make([]map[string]string, 0)
					for _, line := range splitNonEmptyLines(finalBody) {
						found := false
						for _, o := range originalLines {
							if o == line {
								found = true
								break
							}
						}
						if !found {
							extras = append(extras, map[string]string{
								"entry":   line,
								"verdict": pkg.FaithfulnessHallucinated,
								"note":    "not derivable from the original",
							})
						}
					}
					overall := pkg.OverallPass
					if len(extras) > 0 {
						overall = pkg.OverallFail
					}
					return &claudelib.ClaudeResult{
						Result: mustJSON(map[string]interface{}{
							"per_entry": perEntry,
							"extras":    extras,
							"overall":   overall,
						}),
					}, nil
				}
			}

			// makeTask builds a task markdown with the given plan
			// original_unreleased and workdir.
			makeTask := func(planOriginal, workdir string) string {
				const fm = "---\n" +
					"status: in_progress\n" +
					"phase: ai_review\n" +
					"assignee: github-releaser-agent\n" +
					"task_type: github-release\n" +
					"repo: bborbe/example\n" +
					"task_identifier: gh-release-001\n" +
					"---\n\n"
				plan := "## Plan\n\n```json\n" +
					mustJSON(map[string]string{
						"outcome":             "ready",
						"next_version":        "1.0.0",
						"next_version_header": "## v1.0.0",
						"original_unreleased": planOriginal,
					}) + "\n```\n\n"
				result := "## Result\n\n```json\n" +
					mustJSON(map[string]string{
						"outcome":    "released",
						"path":       "direct-push",
						"commit_sha": "abc1234",
						"tag":        "v1.0.0",
						"workdir":    workdir,
						"local_tag":  "v1.0.0",
					}) + "\n```\n"
				return fm + plan + result
			}

			It(
				"bullet merged after the plan snapshot reads present against the cut-commit baseline (SC1)",
				func() {
					const mergedBullet = "- fix: who-needs-me no longer lists a rendered closer"
					Expect(os.WriteFile(
						filepath.Join(tmpDir, "CHANGELOG.md"),
						[]byte(
							"# Changelog\n\n## v1.0.0\n\n- feat: base\n"+mergedBullet+"\n",
						),
						0o600,
					)).To(Succeed())
					// The cut commit (HEAD^) carries the bullet the planning
					// snapshot at ref lacks.
					fakeOps.FileAtCommitReturns(
						[]byte(
							"# Changelog\n\n## Unreleased\n\n- feat: base\n"+mergedBullet+
								"\n\n## v0.9.0\n\n- old\n",
						),
						"2222222222222222222222222222222222222222",
						nil,
					)
					driveFaithfulRunnerFromPrompt()
					fakeClient.TagExistsReturns("abc1234", nil)
					fakeClient.ResolveTagCommitReturns("abc1234", nil)
					fakeClient.FetchChangelogReturns(
						[]byte("# Changelog\n\n## v1.0.0\n\n- feat: base\n"+mergedBullet+"\n"),
						nil,
					)
					DeferCleanup(func() { _ = os.RemoveAll(tmpDir) })

					result, md := runStep(makeTask("- feat: base\n", tmpDir))

					Expect(result.Status).To(Equal(agentlib.AgentStatusDone))
					Expect(result.NextPhase).To(Equal("done"))

					review := extractReview(md)
					Expect(review.Approved).To(BeTrue())
					Expect(review.Checks.FaithfulnessOK).To(BeTrue())
					Expect(review.PerEntry).To(ContainElement(pkg.FaithfulnessVerdict{
						Entry:   mergedBullet,
						Verdict: pkg.FaithfulnessPresent,
						Note:    "preserved",
					}))

					// The baseline came from the cut commit in the workdir,
					// not from plan.OriginalUnreleased.
					Expect(fakeOps.FileAtCommitCallCount()).To(Equal(1))
					_, workdirArg, revArg, pathArg := fakeOps.FileAtCommitArgsForCall(0)
					Expect(workdirArg).To(Equal(tmpDir))
					Expect(revArg).To(Equal("HEAD^"))
					Expect(pathArg).To(Equal("CHANGELOG.md"))
					_, prompt := fakeRunner.RunArgsForCall(0)
					Expect(prompt).To(ContainSubstring(mergedBullet))
				},
			)

			It(
				"invented bullet with no counterpart in the cut-commit baseline still reads hallucinated (SC2)",
				func() {
					const invented = "- fix: invented change nobody merged"
					Expect(os.WriteFile(
						filepath.Join(tmpDir, "CHANGELOG.md"),
						[]byte(
							"# Changelog\n\n## v1.0.0\n\n- feat: base\n"+invented+"\n",
						),
						0o600,
					)).To(Succeed())
					fakeOps.FileAtCommitReturns(
						[]byte(
							"# Changelog\n\n## Unreleased\n\n- feat: base\n\n## v0.9.0\n\n- old\n",
						),
						"2222222222222222222222222222222222222222",
						nil,
					)
					driveFaithfulRunnerFromPrompt()
					fakeClient.TagExistsReturns("abc1234", nil)
					fakeClient.ResolveTagCommitReturns("abc1234", nil)
					fakeClient.FetchChangelogReturns(
						[]byte("# Changelog\n\n## v1.0.0\n\n- feat: base\n"+invented+"\n"),
						nil,
					)
					DeferCleanup(func() { _ = os.RemoveAll(tmpDir) })

					result, md := runStep(makeTask("- feat: base\n", tmpDir))

					Expect(fakeOps.PushCallCount()).To(Equal(0))
					Expect(result.Status).To(Equal(agentlib.AgentStatusFailed))
					Expect(result.NextPhase).To(Equal("human_review"))

					review := extractReview(md)
					Expect(review.Approved).To(BeFalse())
					Expect(review.FailedChecks).To(ContainElement(pkg.CheckFaithfulness))
					Expect(review.PerEntry).To(ContainElement(pkg.FaithfulnessVerdict{
						Entry:   invented,
						Verdict: pkg.FaithfulnessHallucinated,
						Note:    "not derivable from the original",
					}))
				},
			)

			It(
				"unreadable cut-commit baseline is an infra error, not a content verdict",
				func() {
					fakeOps.FileAtCommitReturns(
						nil,
						"",
						errors.New("git show HEAD^:CHANGELOG.md: fatal"),
					)
					fakeClient.TagExistsReturns("abc1234", nil)
					fakeClient.ResolveTagCommitReturns("abc1234", nil)
					fakeClient.FetchChangelogReturns(
						[]byte("# Changelog\n\n## v1.0.0\n\n- feat: base\n"),
						nil,
					)
					DeferCleanup(func() { _ = os.RemoveAll(tmpDir) })

					result, md := runStep(makeTask("- feat: base\n", tmpDir))

					Expect(result.NextPhase).To(Equal("human_review"))

					review := extractReview(md)
					Expect(review.Overall).To(Equal(pkg.OverallInfraError))
					Expect(review.InfraError).NotTo(BeEmpty())
					Expect(review.FailedChecks).NotTo(ContainElement(pkg.CheckFaithfulness))
				},
			)
		})

		// Spec 058 prompt 3 — Req 11: LLM unavailable.
		Context("ai-review LLM error", func() {
			It("overall=unknown, approved=false, no push", func() {
				fakeClient.TagExistsReturns("abc1234", nil)
				fakeClient.ResolveTagCommitReturns("abc1234", nil)
				fakeClient.FetchChangelogReturns(
					[]byte("## v1.0.0\n\n- feat\n"),
					nil,
				)
				fakeRunner.RunReturns(
					nil,
					errors.New("dial tcp: connection refused"),
				)
				DeferCleanup(func() { _ = os.RemoveAll(tmpDir) })

				result, md := runStep(taskWithResult("abc1234", "v1.0.0", "released", tmpDir))

				Expect(fakeOps.PushCallCount()).To(Equal(0))
				Expect(result.Status).To(Equal(agentlib.AgentStatusFailed))
				Expect(result.NextPhase).To(Equal("human_review"))

				review := extractReview(md)
				Expect(review.Approved).To(BeFalse())
				Expect(review.Overall).To(Equal(pkg.OverallUnknown))
				Expect(review.FailedChecks).To(ContainElement(pkg.CheckFaithfulness))
			})
		})

		// Spec 058 prompt 3 — Req 12: push failure.
		Context("push fails after approval", func() {
			It("overall=pass but task ends in human_review with push-failed note", func() {
				fakeClient.TagExistsReturns("abc1234", nil)
				fakeClient.ResolveTagCommitReturns("abc1234", nil)
				fakeClient.FetchChangelogReturns(
					[]byte("## v1.0.0\n\n- feat\n"),
					nil,
				)
				fakeOps.PushReturns(errors.New("dial tcp: rate limited"))
				DeferCleanup(func() { _ = os.RemoveAll(tmpDir) })

				result, md := runStep(taskWithResult("abc1234", "v1.0.0", "released", tmpDir))

				Expect(fakeOps.PushCallCount()).To(Equal(1))
				Expect(result.Status).To(Equal(agentlib.AgentStatusFailed))
				Expect(result.NextPhase).To(Equal("human_review"))

				review := extractReview(md)
				Expect(review.Notes).To(ContainSubstring("push failed"))
			})
		})

		// Spec 058 prompt 3 — Req 13: concurrent push.
		Context("concurrent push (tag already exists on upstream)", func() {
			It("human_review, push-failed note recorded", func() {
				fakeClient.TagExistsReturns("abc1234", nil)
				fakeClient.ResolveTagCommitReturns("abc1234", nil)
				fakeClient.FetchChangelogReturns(
					[]byte("## v1.0.0\n\n- feat\n"),
					nil,
				)
				fakeOps.PushReturns(errors.New(
					"! [rejected] refs/tags/v1.0.0 -> refs/tags/v1.0.0 (already exists)",
				))
				DeferCleanup(func() { _ = os.RemoveAll(tmpDir) })

				result, md := runStep(taskWithResult("abc1234", "v1.0.0", "released", tmpDir))

				Expect(fakeOps.PushCallCount()).To(Equal(1))
				Expect(result.Status).To(Equal(agentlib.AgentStatusFailed))
				Expect(result.NextPhase).To(Equal("human_review"))

				review := extractReview(md)
				Expect(review.Notes).To(ContainSubstring("push failed"))
			})
		})

		// Spec 059 prompt 3 — Req 1a/1b: transport errors on the
		// two structural checks (TagAtExpectedSHA,
		// ChangelogHeaderRewritten) must fail closed: the boolean
		// is set to false AND the failed-check name is appended.
		// Empty workdir short-circuits the faithfulness path to
		// OverallUnknown (per existing semantics), so we drive it
		// through taskWithResult with workdir="" rather than the
		// default BeforeEach(tmpDir). The faithfulness path then
		// records CheckFaithfulness, but the rollup surfaces
		// OverallUnknown — which the spec instructs NOT to assert on
		// (the override masks the underlying failure for triage
		// purposes; the boolean + FailedChecks assertions are the
		// load-bearing contract).
		// Spec 007 — infra-error vs content-failure classification. An
		// unreadable evidence source (CommittedFiles error, missing
		// CHANGELOG) is an infrastructure fault, not a content verdict.
		// A genuine content failure keeps today's shape; an unreachable
		// faithfulness LLM stays OverallUnknown; an infra error outranks
		// a content failure.
		Context("infra-error vs content-failure (spec 007)", func() {
			It(
				"CommittedFilesErrorYieldsInfraError: unreadable diff is an infra error, not a content verdict",
				func() {
					workdir, err := os.MkdirTemp("", "ai-review-test-")
					Expect(err).NotTo(HaveOccurred())
					DeferCleanup(func() { _ = os.RemoveAll(workdir) })

					Expect(os.WriteFile(
						filepath.Join(workdir, "CHANGELOG.md"),
						[]byte("## v1.0.0\n\n- feat\n"),
						0o600,
					)).To(Succeed())

					fakeClient.TagExistsReturns("abc123", nil)
					fakeClient.ResolveTagCommitReturns("abc123", nil)
					fakeClient.FetchChangelogReturns(
						[]byte("## v1.0.0\n\n- feat\n"),
						nil,
					)
					fakeOps.CommittedFilesReturns(
						nil,
						errors.New("git: lstat workdir: no such file or directory"),
					)
					// Default BeforeEach stubFaithfulLLM produces pass,
					// so the only failure is the unreadable diff.

					result, md := runStep(taskWithResult("abc123", "v1.0.0", "released", workdir))

					Expect(result.Status).To(Equal(agentlib.AgentStatusFailed))
					Expect(result.NextPhase).To(Equal("human_review"))

					review := extractReview(md)
					Expect(review.Approved).To(BeFalse())
					Expect(review.Overall).To(Equal(pkg.OverallInfraError))
					Expect(review.InfraError).NotTo(BeEmpty())
					Expect(review.Checks.UnexpectedFileChange).To(BeFalse())
					Expect(review.FailedChecks).NotTo(ContainElement(pkg.CheckUnexpectedFileChange))
					Expect(review.Notes).To(ContainSubstring("infra error"))
					Expect(review.Notes).NotTo(ContainSubstring("failed checks"))
				},
			)

			It(
				"UnreadableChangelogYieldsInfraError: an unreadable CHANGELOG is an infra error",
				func() {
					workdir, err := os.MkdirTemp("", "ai-review-test-")
					Expect(err).NotTo(HaveOccurred())
					DeferCleanup(func() { _ = os.RemoveAll(workdir) })
					// No CHANGELOG.md: the diff is readable, the
					// faithfulness read is not.

					fakeClient.TagExistsReturns("abc123", nil)
					fakeClient.ResolveTagCommitReturns("abc123", nil)
					fakeClient.FetchChangelogReturns(
						[]byte("## v1.0.0\n\n- feat\n"),
						nil,
					)
					fakeOps.CommittedFilesReturns([]string{"CHANGELOG.md"}, nil)

					result, md := runStep(taskWithResult("abc123", "v1.0.0", "released", workdir))

					Expect(result.NextPhase).To(Equal("human_review"))

					review := extractReview(md)
					Expect(review.Overall).To(Equal(pkg.OverallInfraError))
					Expect(review.InfraError).NotTo(BeEmpty())
					Expect(review.FailedChecks).NotTo(ContainElement(pkg.CheckFaithfulness))
					Expect(review.Notes).To(ContainSubstring("infra error"))
				},
			)

			It(
				"LLMUnreachableStaysUnknown: an unreachable LLM is still OverallUnknown, not infra",
				func() {
					workdir, err := os.MkdirTemp("", "ai-review-test-")
					Expect(err).NotTo(HaveOccurred())
					DeferCleanup(func() { _ = os.RemoveAll(workdir) })
					Expect(os.WriteFile(
						filepath.Join(workdir, "CHANGELOG.md"),
						[]byte("## v1.0.0\n\n- feat\n"),
						0o600,
					)).To(Succeed())

					fakeClient.TagExistsReturns("abc123", nil)
					fakeClient.ResolveTagCommitReturns("abc123", nil)
					fakeClient.FetchChangelogReturns(
						[]byte("## v1.0.0\n\n- feat\n"),
						nil,
					)
					fakeOps.CommittedFilesReturns([]string{"CHANGELOG.md"}, nil)
					fakeOps.FileAtCommitReturns(
						[]byte("## Unreleased\n\n- feat\n"),
						"1111111111111111111111111111111111111111",
						nil,
					)
					fakeRunner.RunReturns(nil, errors.New("claude unavailable"))

					result, md := runStep(taskWithResult("abc123", "v1.0.0", "released", workdir))

					Expect(result.NextPhase).To(Equal("human_review"))

					review := extractReview(md)
					Expect(review.Overall).To(Equal(pkg.OverallUnknown))
					Expect(review.InfraError).To(BeEmpty())
				},
			)

			It(
				"InfraErrorWinsOverContentFailure: an infra error outranks a content failure",
				func() {
					workdir, err := os.MkdirTemp("", "ai-review-test-")
					Expect(err).NotTo(HaveOccurred())
					DeferCleanup(func() { _ = os.RemoveAll(workdir) })
					// No CHANGELOG.md (infra) + an extra committed file
					// (genuine content failure).

					fakeClient.TagExistsReturns("abc123", nil)
					fakeClient.ResolveTagCommitReturns("abc123", nil)
					fakeClient.FetchChangelogReturns(
						[]byte("## v1.0.0\n\n- feat\n"),
						nil,
					)
					fakeOps.CommittedFilesReturns(
						[]string{"CHANGELOG.md", "extra.go"},
						nil,
					)

					result, md := runStep(taskWithResult("abc123", "v1.0.0", "released", workdir))

					Expect(result.NextPhase).To(Equal("human_review"))

					review := extractReview(md)
					Expect(review.Overall).To(Equal(pkg.OverallInfraError))
					Expect(review.Checks.UnexpectedFileChange).To(BeTrue())
					Expect(review.FailedChecks).To(ContainElement(pkg.CheckUnexpectedFileChange))
				},
			)
		})

		// Spec 059 prompt 3 — Req 3: plugin-manifest branch in the
		// unexpected-file-change check. Case A applies:
		// plugin.DetectManifests CAN return an error (manifest.go
		// line 52 — non-IsNotExist Stat failures). 3a proves a
		// committed plugin manifest is in the expected set, 3b
		// proves that a DetectManifests error falls back to the
		// changelog-only expected set so an extra committed file
		// surfaces as unexpected.
		Context("plugin-manifest branch in unexpected-file-change check", func() {
			// taskWithResultWithWorkdir is a thin wrapper that lets us
			// supply an arbitrary workdir path (the default helper is
			// tagged to the BeforeEach tmpDir).
			taskWithResultWithWorkdir := func(
				workdir, commitSHA, tag string,
			) string {
				return taskWithResult(commitSHA, tag, "released", workdir)
			}

			// 3a — plugin manifest in expected set passes. Seed a
			// real on-disk temp workdir with a valid plugin.json so
			// DetectManifests returns it. Committed files match.
			It(
				"committed plugin manifest is in the expected set → UnexpectedFileChange=false, FailedChecks does NOT contain CheckUnexpectedFileChange",
				func() {
					workdir, err := os.MkdirTemp("", "ai-review-test-")
					Expect(err).NotTo(HaveOccurred())
					DeferCleanup(func() { _ = os.RemoveAll(workdir) })

					Expect(
						os.MkdirAll(filepath.Join(workdir, ".claude-plugin"), 0o750),
					).To(Succeed())
					Expect(os.WriteFile(
						filepath.Join(workdir, ".claude-plugin", "plugin.json"),
						[]byte(`{"name":"x","version":"0.9.0"}`),
						0o600,
					)).To(Succeed())
					Expect(os.WriteFile(
						filepath.Join(workdir, "CHANGELOG.md"),
						[]byte("## v1.0.0\n\n- feat\n"),
						0o600,
					)).To(Succeed())

					fakeClient.TagExistsReturns("abc1234", nil)
					fakeClient.ResolveTagCommitReturns("abc1234", nil)
					fakeClient.FetchChangelogReturns(
						[]byte("## v1.0.0\n\n- feat\n"),
						nil,
					)
					fakeOps.CommittedFilesReturns(
						[]string{"CHANGELOG.md", ".claude-plugin/plugin.json"},
						nil,
					)
					fakeOps.FileAtCommitReturns(
						[]byte("## Unreleased\n\n- feat\n"),
						"1111111111111111111111111111111111111111",
						nil,
					)
					// Default BeforeEach stubFaithfulLLM produces pass.

					result, md := runStep(taskWithResultWithWorkdir(workdir, "abc1234", "v1.0.0"))

					Expect(result.Status).To(Equal(agentlib.AgentStatusDone))
					Expect(result.NextPhase).To(Equal("done"))

					review := extractReview(md)
					Expect(review.Approved).To(BeTrue())
					Expect(review.Checks.UnexpectedFileChange).To(BeFalse())
					Expect(review.UnexpectedFiles).To(BeEmpty())
					Expect(review.FailedChecks).NotTo(ContainElement(pkg.CheckUnexpectedFileChange))
				},
			)

			// 3b — DetectManifests error → falls back to
			// changelog-only expected set. Seed the workdir with
			// INVALID JSON in plugin.json so Stat on a child file
			// would NOT raise a non-IsNotExist error directly;
			// instead we chmod the parent .claude-plugin dir to
			// 0000 so Stat on the children returns EACCES, which
			// DetectManifests converts to a wrapped error.
			It(
				"DetectManifests error + unexpected committed file → UnexpectedFileChange=true, FailedChecks contains CheckUnexpectedFileChange, UnexpectedFiles lists the file",
				func() {
					// chmod 0000 on Linux non-root blocks Stat of the children;
					// skip on platforms where this is unreliable (Darwin, root containers).
					if runtime.GOOS == "darwin" || os.Geteuid() == 0 {
						Skip("requires unprivileged Linux for non-IsNotExist Stat failure")
					}

					workdir, err := os.MkdirTemp("", "ai-review-test-")
					Expect(err).NotTo(HaveOccurred())
					DeferCleanup(func() { _ = os.RemoveAll(workdir) })

					Expect(
						os.MkdirAll(filepath.Join(workdir, ".claude-plugin"), 0o750),
					).To(Succeed())
					Expect(os.WriteFile(
						filepath.Join(workdir, ".claude-plugin", "plugin.json"),
						[]byte("not-json"),
						0o600,
					)).To(Succeed())
					Expect(os.WriteFile(
						filepath.Join(workdir, "CHANGELOG.md"),
						[]byte("## v1.0.0\n\n- feat\n"),
						0o600,
					))
					// Chmod the .claude-plugin dir to 0000 so that
					// DetectManifests (which calls Stat on
					// .claude-plugin/plugin.json) returns EACCES, a
					// non-IsNotExist error. The execution
					// executeLocalRelease already runs
					// DetectManifests earlier in the pipeline; here we
					// are on the ai-review side. We just need the
					// ai-review check to see the error path. To force
					// that, the simplest reliable way is to delete the
					// plugin.json after writing it and put an
					// UNREADABLE directory in its place: delete the
					// file and leave .claude-plugin/ but chmod it to
					// 0000 so Stat on .claude-plugin/plugin.json
					// returns EACCES (a non-IsNotExist error →
					// DetectManifests returns the wrapped error).
					Expect(
						os.Remove(filepath.Join(workdir, ".claude-plugin", "plugin.json")),
					).To(Succeed())
					Expect(os.Chmod(filepath.Join(workdir, ".claude-plugin"), 0o000)).To(Succeed())
					DeferCleanup(func() {
						_ = os.Chmod(
							filepath.Join(workdir, ".claude-plugin"),
							0o750,
						) // #nosec G302 -- restore test fixture dir mode
					})

					fakeClient.TagExistsReturns("abc1234", nil)
					fakeClient.ResolveTagCommitReturns("abc1234", nil)
					fakeClient.FetchChangelogReturns(
						[]byte("## v1.0.0\n\n- feat\n"),
						nil,
					)
					// Fallback: expected = [CHANGELOG.md]. An extra
					// committed "plugin.json" then surfaces as
					// unexpected.
					fakeOps.CommittedFilesReturns(
						[]string{"CHANGELOG.md", "plugin.json"},
						nil,
					)
					// Default BeforeEach stubFaithfulLLM produces pass.

					result, md := runStep(taskWithResultWithWorkdir(workdir, "abc1234", "v1.0.0"))

					Expect(result.Status).To(Equal(agentlib.AgentStatusFailed))
					Expect(result.NextPhase).To(Equal("human_review"))

					review := extractReview(md)
					Expect(review.Approved).To(BeFalse())
					Expect(review.Checks.UnexpectedFileChange).To(BeTrue())
					Expect(review.FailedChecks).To(ContainElement(pkg.CheckUnexpectedFileChange))
					Expect(review.UnexpectedFiles).To(ContainElement("plugin.json"))
				},
			)

			// 3c — no-op manifest case: both manifests seeded into the
			// workdir (so DetectManifests finds them → in allowed set),
			// but CommittedFiles returns only CHANGELOG.md (manifest
			// was already at target version). Guard must pass:
			// UnexpectedFileChange=false, CheckUnexpectedFileChange NOT
			// in FailedChecks, Approved=true.
			It(
				"no-op manifest (already at target version) → UnexpectedFileChange=false, CheckUnexpectedFileChange NOT in FailedChecks, Approved=true",
				func() {
					workdir, err := os.MkdirTemp("", "ai-review-test-")
					Expect(err).NotTo(HaveOccurred())
					DeferCleanup(func() { _ = os.RemoveAll(workdir) })

					Expect(
						os.MkdirAll(filepath.Join(workdir, ".claude-plugin"), 0o750),
					).To(Succeed())
					Expect(os.WriteFile(
						filepath.Join(workdir, ".claude-plugin", "plugin.json"),
						[]byte(`{"name":"x","version":"0.9.0"}`),
						0o600,
					)).To(Succeed())
					Expect(os.WriteFile(
						filepath.Join(workdir, ".claude-plugin", "marketplace.json"),
						[]byte(`{"version":"0.9.0"}`),
						0o600,
					)).To(Succeed())
					Expect(os.WriteFile(
						filepath.Join(workdir, "CHANGELOG.md"),
						[]byte("## v1.0.0\n\n- feat\n"),
						0o600,
					)).To(Succeed())

					fakeClient.TagExistsReturns("abc1234", nil)
					fakeClient.ResolveTagCommitReturns("abc1234", nil)
					fakeClient.FetchChangelogReturns(
						[]byte("## v1.0.0\n\n- feat\n"),
						nil,
					)
					// No manifests in the committed set — they were already at target.
					fakeOps.CommittedFilesReturns([]string{"CHANGELOG.md"}, nil)
					fakeOps.FileAtCommitReturns(
						[]byte("## Unreleased\n\n- feat\n"),
						"1111111111111111111111111111111111111111",
						nil,
					)
					// Default BeforeEach stubFaithfulLLM produces pass.

					result, md := runStep(taskWithResultWithWorkdir(workdir, "abc1234", "v1.0.0"))

					Expect(result.Status).To(Equal(agentlib.AgentStatusDone))
					Expect(result.NextPhase).To(Equal("done"))

					review := extractReview(md)
					Expect(review.Approved).To(BeTrue())
					Expect(review.Checks.UnexpectedFileChange).To(BeFalse())
					Expect(review.UnexpectedFiles).To(BeEmpty())
					Expect(review.FailedChecks).NotTo(ContainElement(pkg.CheckUnexpectedFileChange))
				},
			)
		})

		// Spec 064 — ai_review review-warning override. When the local
		// review rejects a release but the remote confirms the tag is
		// already at the agent's expected SHA (released) or at a
		// different SHA (superseded), the task closes as `completed`
		// and a `## Review Warning` block is appended to the task body
		// alongside the rejected `## Review` verdict. The override is a
		// SUB-DECISION on the existing `!approved` path; the existing
		// `human_review` path stands when the remote is empty or the
		// LsRemote query errors.
		Context("review-warning override (spec 064)", func() {
			// (a) remote SHA matches expected → completed + ## Review
			// Warning. The new branch is taken; the workdir cleanup
			// sentinel is set so the on-disk clone is removed at the
			// terminal transition.
			It(
				"remote SHA matches expected → completed, ## Review Warning, ## Review preserved",
				func() {
					driveRejectingFaithfulnessLLM()
					DeferCleanup(func() { _ = os.RemoveAll(tmpDir) })
					fakeOps.LsRemoteReturns("abc123", nil)

					result, md := runStep(
						taskWithResultFull("abc123", "v1.2.8", "released", tmpDir),
					)

					Expect(result.Status).To(Equal(agentlib.AgentStatusDone))
					Expect(result.NextPhase).To(Equal("done"))

					Expect(fakeOps.LsRemoteCallCount()).To(Equal(1))
					Expect(fakeOps.PushCallCount()).To(Equal(0))

					Expect(md.Frontmatter["status"]).To(Equal("completed"))
					Expect(md.Frontmatter["phase"]).To(Equal("done"))

					// ## Review (rejected verdict) preserved.
					review := extractReview(md)
					Expect(review.Approved).To(BeFalse())
					Expect(review.FailedChecks).To(ContainElement(pkg.CheckFaithfulness))

					// ## Review Warning appended.
					warning := extractReviewWarning(md)
					Expect(warning).NotTo(BeNil())
					Expect(warning.FailedChecks).To(ContainElement(pkg.CheckFaithfulness))
					Expect(warning.PlannedVersion).To(Equal("v1.2.8"))
					Expect(warning.ObservedRemoteSHA).To(Equal("abc123"))
					Expect(warning.Note).To(ContainSubstring("review rejected"))
					Expect(warning.Note).To(ContainSubstring("abc123"))
				},
			)

			// (b) remote SHA differs from expected → completed +
			// ## Review Warning (superseded mirror). The override
			// fires on a non-matching SHA too, but the warning's
			// ObservedRemoteSHA records the remote's value, not the
			// agent's expected one. ## Result is downgraded: the page
			// must not claim this task's commit shipped the version.
			It(
				"remote SHA differs from expected → completed, ## Review Warning, ObservedRemoteSHA = remote SHA",
				func() {
					driveRejectingFaithfulnessLLM()
					DeferCleanup(func() { _ = os.RemoveAll(tmpDir) })
					fakeOps.LsRemoteReturns("deadbee", nil)

					result, md := runStep(
						taskWithResultFull("abc123", "v1.2.8", "released", tmpDir),
					)

					Expect(result.Status).To(Equal(agentlib.AgentStatusDone))
					Expect(result.NextPhase).To(Equal("done"))
					Expect(fakeOps.LsRemoteCallCount()).To(Equal(1))

					Expect(md.Frontmatter["status"]).To(Equal("completed"))
					Expect(md.Frontmatter["phase"]).To(Equal("done"))

					review := extractReview(md)
					Expect(review.Approved).To(BeFalse())

					warning := extractReviewWarning(md)
					Expect(warning).NotTo(BeNil())
					Expect(warning.PlannedVersion).To(Equal("v1.2.8"))
					Expect(warning.ObservedRemoteSHA).To(Equal("deadbee"))

					// ## Result downgraded — superseded, names the
					// commit the remote actually shows.
					superseded := extractResult(md)
					Expect(superseded.Outcome).To(Equal(pkg.ResultOutcomeFailed))
					Expect(superseded.Error).To(ContainSubstring("deadbee"))
				},
			)

			// (c) remote empty → existing human_review path stands.
			// checkReviewOverride returns nil on the empty result; the
			// `!approved` branch falls through to finishHumanReview.
			It("remote empty → human_review, no ## Review Warning block", func() {
				driveRejectingFaithfulnessLLM()
				DeferCleanup(func() { _ = os.RemoveAll(tmpDir) })
				fakeOps.LsRemoteReturns("", nil)

				result, md := runStep(
					taskWithResultFull("abc123", "v1.2.8", "released", tmpDir),
				)

				Expect(result.Status).To(Equal(agentlib.AgentStatusFailed))
				Expect(result.NextPhase).To(Equal("human_review"))
				Expect(fakeOps.LsRemoteCallCount()).To(Equal(1))

				review := extractReview(md)
				Expect(review.Approved).To(BeFalse())
				Expect(extractReviewWarning(md)).To(BeNil())
			})

			// (d) LsRemote errors → existing human_review path stands
			// and no ## Review Warning block is written. The error is
			// logged via glog.V(2) (redacted) and the override does not
			// fire — but the reconciliation still downgrades ## Result:
			// an unconfirmed release is never `released`.
			It("LsRemote errors → human_review, no ## Review Warning block", func() {
				driveRejectingFaithfulnessLLM()
				DeferCleanup(func() { _ = os.RemoveAll(tmpDir) })
				fakeOps.LsRemoteReturns("", errors.New("ls-remote boom"))

				result, md := runStep(
					taskWithResultFull("abc123", "v1.2.8", "released", tmpDir),
				)

				Expect(result.Status).To(Equal(agentlib.AgentStatusFailed))
				Expect(result.NextPhase).To(Equal("human_review"))
				Expect(fakeOps.LsRemoteCallCount()).To(Equal(1))

				review := extractReview(md)
				Expect(review.Approved).To(BeFalse())
				Expect(extractReviewWarning(md)).To(BeNil())

				downgraded := extractResult(md)
				Expect(downgraded.Outcome).To(Equal(pkg.ResultOutcomeFailed))
				Expect(downgraded.Error).NotTo(BeEmpty())
			})

			// (e) happy path (Approved=true) now runs the post-push
			// remote verification exactly once. The stubbed observed SHA
			// prefix-matches the recorded short SHA, so `released` is
			// confirmed and the task still closes Done / done with no
			// ## Review Warning.
			It("Approved=true happy path verifies the remote once (no ## Review Warning)", func() {
				DeferCleanup(func() { _ = os.RemoveAll(tmpDir) })
				fakeOps.LsRemoteReturns("abc123", nil)

				result, md := runStep(
					taskWithResultFull("abc123", "v1.0.0", "released", tmpDir),
				)

				Expect(result.Status).To(Equal(agentlib.AgentStatusDone))
				Expect(result.NextPhase).To(Equal("done"))
				Expect(fakeOps.LsRemoteCallCount()).To(Equal(1))

				review := extractReview(md)
				Expect(review.Approved).To(BeTrue())
				Expect(extractReviewWarning(md)).To(BeNil())

				confirmed := extractResult(md)
				Expect(confirmed.Outcome).To(Equal(pkg.ResultOutcomeReleased))
			})

			// (f) the short-circuit path (Result.Outcome == "failed")
			// consults the remote ONCE for the planned tag. An absent
			// tag parks the task at human_review, and no
			// ## Review Warning is written on this path.
			It(
				"Result.Outcome=failed consults the remote once, absent tag parks at human_review (no ## Review Warning)",
				func() {
					fakeOps.LsRemoteReturns("", nil)

					result, md := runStep(taskWithFailedResult())

					Expect(result.Status).To(Equal(agentlib.AgentStatusDone))
					Expect(result.NextPhase).To(Equal("human_review"))
					Expect(fakeOps.LsRemoteCallCount()).To(Equal(1))

					review := extractReview(md)
					Expect(review.Approved).To(BeTrue())
					Expect(extractReviewWarning(md)).To(BeNil())
				},
			)
		})

		// Spec 003 — the push step owns the success claim. After Push
		// returns, ai_review consults the remote ONCE for the planned
		// tag and derives ## Result from what the remote reports.
		// `released` survives only on a confirmed prefix match.
		Context("post-push remote reconciliation (spec 003)", func() {
			It(
				"PushRejectedRemoteAbsent — rejected push + absent tag → failed result, human_review",
				func() {
					DeferCleanup(func() { _ = os.RemoveAll(tmpDir) })
					fakeOps.PushReturns(
						errors.New(
							"remote: error: GH006: Protected branch update failed for refs/heads/master",
						),
					)
					fakeOps.LsRemoteReturns("", nil)

					result, md := runStep(
						taskWithResultFull("abc1234", "v1.0.0", "released", tmpDir),
					)

					Expect(fakeOps.PushCallCount()).To(Equal(1))
					Expect(fakeOps.LsRemoteCallCount()).To(Equal(1))
					Expect(result.Status).To(Equal(agentlib.AgentStatusFailed))
					Expect(result.NextPhase).To(Equal("human_review"))

					downgraded := extractResult(md)
					Expect(downgraded.Outcome).To(Equal(pkg.ResultOutcomeFailed))
					Expect(downgraded.Error).To(ContainSubstring("GH006"))
					Expect(downgraded.ErrorCategory).
						To(Equal(git.ErrorCategoryProtectedBranchRejected))

					review := extractReview(md)
					Expect(review.Notes).To(ContainSubstring("push failed"))
					Expect(review.FailedChecks).To(ContainElement(pkg.CheckPush))
					Expect(extractReviewWarning(md)).To(BeNil())

					// The consult must pass the BARE tag — LsRemote prepends
					// "refs/tags/" itself.
					_, _, _, tagArg := fakeOps.LsRemoteArgsForCall(0)
					Expect(tagArg).To(Equal("v1.0.0"))

					body, err := md.Marshal(context.Background())
					Expect(err).NotTo(HaveOccurred())
					Expect(body).NotTo(ContainSubstring(`"outcome": "released"`))
					Expect(body).NotTo(ContainSubstring(`"outcome":"released"`))
				},
			)

			It(
				"PushRejectedButRemoteConfirms — push error but tag landed → released kept, human_review",
				func() {
					DeferCleanup(func() { _ = os.RemoveAll(tmpDir) })
					fakeOps.PushReturns(
						errors.New(
							"remote: error: GH006: Protected branch update failed for refs/heads/master",
						),
					)
					fakeOps.LsRemoteReturns(
						"abc1234e3cca37862f4e612a7b14c4e00af6b935",
						nil,
					)

					result, md := runStep(
						taskWithResultFull("abc1234", "v1.0.0", "released", tmpDir),
					)

					Expect(fakeOps.PushCallCount()).To(Equal(1))
					Expect(fakeOps.LsRemoteCallCount()).To(Equal(1))
					Expect(result.Status).To(Equal(agentlib.AgentStatusFailed))
					Expect(result.NextPhase).To(Equal("human_review"))

					kept := extractResult(md)
					Expect(kept.Outcome).To(Equal(pkg.ResultOutcomeReleased))
					Expect(kept.Error).To(BeEmpty())

					review := extractReview(md)
					Expect(review.Notes).To(ContainSubstring("push failed"))
					Expect(review.Notes).To(ContainSubstring("GH006"))
					Expect(extractReviewWarning(md)).To(BeNil())
				},
			)

			It(
				"RemoteCheckErroredFailsClosed — post-push verification error → failed result, human_review",
				func() {
					DeferCleanup(func() { _ = os.RemoveAll(tmpDir) })
					fakeOps.LsRemoteReturns("", errors.New("ls-remote boom"))

					result, md := runStep(
						taskWithResultFull("abc1234", "v1.0.0", "released", tmpDir),
					)

					Expect(fakeOps.PushCallCount()).To(Equal(1))
					Expect(fakeOps.LsRemoteCallCount()).To(Equal(1))
					Expect(result.Status).To(Equal(agentlib.AgentStatusFailed))
					Expect(result.NextPhase).To(Equal("human_review"))

					downgraded := extractResult(md)
					Expect(downgraded.Outcome).To(Equal(pkg.ResultOutcomeFailed))
					Expect(downgraded.Error).To(ContainSubstring("remote verification"))
					Expect(downgraded.ErrorCategory).To(Equal(git.ErrorCategoryUnknown))

					body, err := md.Marshal(context.Background())
					Expect(err).NotTo(HaveOccurred())
					Expect(body).NotTo(ContainSubstring(`"outcome": "released"`))
					Expect(body).NotTo(ContainSubstring(`"outcome":"released"`))
				},
			)

			It(
				"ReviewNotApprovedNoPushRemoteAbsent — rejected review, no push, absent tag → failed result, human_review",
				func() {
					DeferCleanup(func() { _ = os.RemoveAll(tmpDir) })
					driveRejectingFaithfulnessLLM()
					fakeOps.LsRemoteReturns("", nil)

					result, md := runStep(
						taskWithResultFull("abc123", "v1.2.8", "released", tmpDir),
					)

					Expect(fakeOps.PushCallCount()).To(Equal(0))
					// Exactly one consult: the reconciliation consumes the
					// pre-existing observation — a second consult fails here.
					Expect(fakeOps.LsRemoteCallCount()).To(Equal(1))
					Expect(result.Status).To(Equal(agentlib.AgentStatusFailed))
					Expect(result.NextPhase).To(Equal("human_review"))

					review := extractReview(md)
					Expect(review.Approved).To(BeFalse())
					Expect(review.FailedChecks).To(ContainElement(pkg.CheckFaithfulness))
					Expect(extractReviewWarning(md)).To(BeNil())

					downgraded := extractResult(md)
					Expect(downgraded.Outcome).To(Equal(pkg.ResultOutcomeFailed))
					Expect(downgraded.Error).To(ContainSubstring("Faithfulness"))
					Expect(downgraded.ErrorCategory).To(Equal(git.ErrorCategoryUnknown))

					body, err := md.Marshal(context.Background())
					Expect(err).NotTo(HaveOccurred())
					Expect(body).NotTo(ContainSubstring(`"outcome": "released"`))
					Expect(body).NotTo(ContainSubstring(`"outcome":"released"`))
				},
			)

			It(
				"push succeeded but the remote does not carry the tag → ## Result downgraded to failed, task parked",
				func() {
					DeferCleanup(func() { _ = os.RemoveAll(tmpDir) })
					fakeOps.LsRemoteReturns("", nil)

					result, md := runStep(
						taskWithResultFull("abc1234", "v1.0.0", "released", tmpDir),
					)

					Expect(fakeOps.PushCallCount()).To(Equal(1))
					Expect(fakeOps.LsRemoteCallCount()).To(Equal(1))
					Expect(result.Status).To(Equal(agentlib.AgentStatusFailed))
					Expect(result.NextPhase).To(Equal("human_review"))

					downgraded := extractResult(md)
					Expect(downgraded.Outcome).To(Equal(pkg.ResultOutcomeFailed))
					Expect(downgraded.Error).NotTo(BeEmpty())
					Expect(downgraded.Error).To(ContainSubstring("v1.0.0"))
					Expect(downgraded.ErrorCategory).To(Equal(git.ErrorCategoryUnknown))

					body, err := md.Marshal(context.Background())
					Expect(err).NotTo(HaveOccurred())
					Expect(body).NotTo(ContainSubstring(`"outcome": "released"`))
					Expect(body).NotTo(ContainSubstring(`"outcome":"released"`))
				},
			)
		})

		// Spec 004 — the failed-outcome short-circuit asks the remote ONCE
		// about the planned tag before deciding anything. An absent,
		// errored, or unasked remote parks the task; only a positive
		// observation closes it.
		Context("short-circuit remote decision (spec 004)", func() {
			It("ShortCircuitRemoteAbsentParksHumanReview", func() {
				fakeOps.LsRemoteReturns("", nil)

				result, md := runStep(taskWithFailedResult())

				Expect(result.Status).To(Equal(agentlib.AgentStatusDone))
				Expect(result.NextPhase).To(Equal("human_review"))
				Expect(fakeOps.LsRemoteCallCount()).To(Equal(1))

				review := extractReview(md)
				Expect(review.Checks.TagExists).To(BeFalse())
				Expect(review.Checks.TagAtExpectedSHA).To(BeFalse())
				Expect(review.Notes).To(ContainSubstring("short-circuit"))
				Expect(review.Notes).To(ContainSubstring("v0.7.0"))

				_, _, _, tagArg := fakeOps.LsRemoteArgsForCall(0)
				Expect(tagArg).To(Equal("v0.7.0"))
				Expect(md).NotTo(BeNil())
			})

			It("ShortCircuitTagPresentCloses", func() {
				fakeOps.LsRemoteReturns("abc1234e3cca37862f4e612a7b14c4e00af6b935", nil)

				result, md := runStep(taskWithFailedResult())

				Expect(result.Status).To(Equal(agentlib.AgentStatusDone))
				Expect(result.NextPhase).To(Equal("done"))
				Expect(fakeOps.LsRemoteCallCount()).To(Equal(1))

				review := extractReview(md)
				Expect(review.Checks.TagExists).To(BeTrue())
				Expect(review.Checks.TagAtExpectedSHA).To(BeFalse())
				Expect(review.Checks.ImageExpected).To(BeFalse())
				Expect(review.Checks.ImageOptIn).To(Equal(pkg.ImageOptInSkipped))
				Expect(review.Notes).To(ContainSubstring("short-circuit"))
				Expect(review.Approved).To(BeTrue())

				body, err := md.Marshal(context.Background())
				Expect(err).NotTo(HaveOccurred())
				Expect(body).To(ContainSubstring(`"outcome":"failed"`))
			})

			It("ShortCircuitConsultErrorParksHumanReview", func() {
				fakeOps.LsRemoteReturns("", errors.New("ls-remote boom"))

				result, md := runStep(taskWithFailedResult())

				Expect(result.Status).To(Equal(agentlib.AgentStatusDone))
				Expect(result.NextPhase).To(Equal("human_review"))
				Expect(fakeOps.LsRemoteCallCount()).To(Equal(1))

				review := extractReview(md)
				Expect(review.Checks.TagExists).To(BeFalse())
				Expect(review.Checks.TagAtExpectedSHA).To(BeFalse())
				Expect(review.Notes).To(ContainSubstring("short-circuit"))
			})

			It(
				"ShortCircuitSkipGuardParksHumanReview — missing clone_url/ref skips the consult → parked, notes name the skip",
				func() {
					result, md := runStep(taskWithFailedResultNoRemote())

					Expect(result.Status).To(Equal(agentlib.AgentStatusDone))
					Expect(result.NextPhase).To(Equal("human_review"))
					Expect(fakeOps.LsRemoteCallCount()).To(Equal(0))

					review := extractReview(md)
					Expect(review.Checks.TagExists).To(BeFalse())
					Expect(review.Checks.TagAtExpectedSHA).To(BeFalse())
					Expect(review.Notes).To(ContainSubstring("short-circuit"))
					Expect(review.Notes).To(Or(
						ContainSubstring("clone_url"),
						ContainSubstring("ref"),
						ContainSubstring("next-version header"),
					))
				},
			)
		})

		Context("post-push image-existence check", func() {
			const (
				notOptedIn   = "release:\n  autoRelease: true\n"
				autoBuildOff = "dockerBuild:\n  autoBuild: false\n  destinations:\n    - dockerhub\n"
				noDests      = "dockerBuild:\n  autoBuild: true\n  destinations: []\n"
				dockerHub    = "dockerBuild:\n  autoBuild: true\n  destinations:\n    - dockerhub\n"
			)

			// runConfirmedRelease drives a release whose pushed tag the
			// remote confirms, so the image check is reached.
			runConfirmedRelease := func() (*agentlib.Result, *agentlib.Markdown) {
				DeferCleanup(func() { _ = os.RemoveAll(tmpDir) })
				fakeOps.LsRemoteReturns("abc1234e3cca37862f4e612a7b14c4e00af6b935", nil)
				return runStep(taskWithResultFull("abc1234", "v1.0.0", "released", tmpDir))
			}

			It("does not report a failure when the repo never opted in", func() {
				fakeMaintainerConfig.FetchReturns([]byte(notOptedIn), nil)

				result, md := runConfirmedRelease()

				Expect(result.Status).To(Equal(agentlib.AgentStatusDone))
				review := extractReview(md)
				Expect(review.Checks.ImageExpected).To(BeFalse())
				Expect(review.Checks.ImageOptIn).To(Equal(pkg.ImageOptInNone))
				Expect(review.Checks.ImageExists).To(BeFalse())
				Expect(review.FailedChecks).NotTo(ContainElement(pkg.CheckImage))
				Expect(fakeImageRegistry.ManifestExistsCallCount()).To(Equal(0))
			})

			It("does not report a failure when autoBuild is false", func() {
				fakeMaintainerConfig.FetchReturns([]byte(autoBuildOff), nil)

				result, md := runConfirmedRelease()

				Expect(result.Status).To(Equal(agentlib.AgentStatusDone))
				review := extractReview(md)
				Expect(review.Checks.ImageExpected).To(BeFalse())
				Expect(review.Checks.ImageOptIn).To(Equal(pkg.ImageOptInNone))
				Expect(review.Checks.ImageExists).To(BeFalse())
				Expect(review.FailedChecks).NotTo(ContainElement(pkg.CheckImage))
				Expect(fakeImageRegistry.ManifestExistsCallCount()).To(Equal(0))
			})

			It("treats a missing .maintainer.yaml as never opted in, with no note", func() {
				fakeMaintainerConfig.FetchReturns(nil, maintainerconfig.ErrFileNotFound)

				result, md := runConfirmedRelease()

				Expect(result.Status).To(Equal(agentlib.AgentStatusDone))
				review := extractReview(md)
				Expect(review.Checks.ImageExpected).To(BeFalse())
				Expect(review.Checks.ImageOptIn).To(Equal(pkg.ImageOptInNoConfig))
				Expect(review.Checks.ImageExists).To(BeFalse())
				Expect(review.FailedChecks).NotTo(ContainElement(pkg.CheckImage))
				Expect(review.Notes).NotTo(ContainSubstring("image"))
				Expect(fakeImageRegistry.ManifestExistsCallCount()).To(Equal(0))
			})

			It("notes the config gap when autoBuild is true with empty destinations", func() {
				fakeMaintainerConfig.FetchReturns([]byte(noDests), nil)

				result, md := runConfirmedRelease()

				Expect(result.Status).To(Equal(agentlib.AgentStatusDone))
				review := extractReview(md)
				Expect(review.Checks.ImageExpected).To(BeFalse())
				Expect(review.Checks.ImageOptIn).To(Equal(pkg.ImageOptInEmptyDestinations))
				Expect(review.Checks.ImageExists).To(BeFalse())
				Expect(review.FailedChecks).NotTo(ContainElement(pkg.CheckImage))
				Expect(review.Notes).To(ContainSubstring("dockerBuild.destinations is empty"))
				Expect(fakeImageRegistry.ManifestExistsCallCount()).To(Equal(0))
			})

			It("records the image when the primary destination has it", func() {
				fakeMaintainerConfig.FetchReturns([]byte(dockerHub), nil)
				fakeImageRegistry.ManifestExistsReturns(true, nil)

				result, md := runConfirmedRelease()

				Expect(result.Status).To(Equal(agentlib.AgentStatusDone))
				review := extractReview(md)
				Expect(review.Checks.ImageExpected).To(BeTrue())
				Expect(review.Checks.ImageOptIn).To(Equal(pkg.ImageOptInAutoBuild))
				Expect(review.Checks.ImageExists).To(BeTrue())
				Expect(review.FailedChecks).NotTo(ContainElement(pkg.CheckImage))
				Expect(fakeImageRegistry.ManifestExistsCallCount()).To(Equal(1))
				_, probedRef := fakeImageRegistry.ManifestExistsArgsForCall(0)
				Expect(probedRef).To(Equal("docker.io/bborbe/example:v1.0.0"))
			})

			It("waits for a late build instead of reporting a false absence", func() {
				// The in-cluster build is asynchronous: the first probes can
				// answer "not yet" on a release whose image lands seconds
				// later. Only a probe that never succeeds is an absence.
				fakeMaintainerConfig.FetchReturns([]byte(dockerHub), nil)
				fakeImageRegistry.ManifestExistsReturnsOnCall(0, false, nil)
				fakeImageRegistry.ManifestExistsReturnsOnCall(1, false, nil)
				fakeImageRegistry.ManifestExistsReturnsOnCall(2, true, nil)
				pkg.SetImageWaitForTest(step, 200*time.Millisecond, time.Millisecond)

				result, md := runConfirmedRelease()

				Expect(result.Status).To(Equal(agentlib.AgentStatusDone))
				review := extractReview(md)
				Expect(review.Checks.ImageExpected).To(BeTrue())
				Expect(review.Checks.ImageExists).To(BeTrue())
				Expect(review.FailedChecks).NotTo(ContainElement(pkg.CheckImage))
				Expect(fakeImageRegistry.ManifestExistsCallCount()).To(Equal(3))
			})

			It("reports a note, not an absence, when the wait is cancelled", func() {
				// A cancelled wait means we stopped asking before the answer
				// existed. It must never read as "no image was built".
				fakeMaintainerConfig.FetchReturns([]byte(dockerHub), nil)
				ctx, cancel := context.WithCancel(context.Background())
				probes := 0
				fakeImageRegistry.ManifestExistsCalls(
					func(context.Context, string) (bool, error) {
						probes++
						if probes >= 2 {
							cancel()
						}
						return false, nil
					},
				)
				pkg.SetImageWaitForTest(step, time.Hour, time.Millisecond)
				DeferCleanup(cancel)
				fakeOps.LsRemoteReturns("abc1234e3cca37862f4e612a7b14c4e00af6b935", nil)
				DeferCleanup(func() { _ = os.RemoveAll(tmpDir) })

				md, err := agentlib.ParseMarkdown(
					context.Background(),
					taskWithResultFull("abc1234", "v1.0.0", "released", tmpDir),
				)
				Expect(err).NotTo(HaveOccurred())
				result, err := step.Run(ctx, md)
				Expect(err).NotTo(HaveOccurred())

				Expect(result.Status).To(Equal(agentlib.AgentStatusDone))
				review := extractReview(md)
				Expect(review.Checks.ImageExpected).To(BeTrue())
				Expect(review.Checks.ImageExists).To(BeFalse())
				Expect(review.FailedChecks).NotTo(ContainElement(pkg.CheckImage))
				Expect(review.Notes).To(ContainSubstring("cancelled"))
			})

			It("reports the last transport error when the wait expires unreachable", func() {
				// An unreachable registry must not read as an absence: the
				// release closes with a note, and the check does not fail.
				fakeMaintainerConfig.FetchReturns([]byte(dockerHub), nil)
				fakeImageRegistry.ManifestExistsReturns(false, errors.New("dial tcp: refused"))
				pkg.SetImageWaitForTest(step, 20*time.Millisecond, time.Millisecond)

				result, md := runConfirmedRelease()

				Expect(result.Status).To(Equal(agentlib.AgentStatusDone))
				review := extractReview(md)
				Expect(review.Checks.ImageExpected).To(BeTrue())
				Expect(review.Checks.ImageExists).To(BeFalse())
				Expect(review.FailedChecks).NotTo(ContainElement(pkg.CheckImage))
				Expect(review.Notes).To(ContainSubstring("dial tcp: refused"))
				Expect(fakeImageRegistry.ManifestExistsCallCount()).To(BeNumerically(">", 1))
			})

			It("fails the check when the image is genuinely absent", func() {
				fakeMaintainerConfig.FetchReturns([]byte(dockerHub), nil)
				fakeImageRegistry.ManifestExistsReturns(false, nil)

				result, md := runConfirmedRelease()

				Expect(result.Status).To(Equal(agentlib.AgentStatusNeedsInput))
				Expect(result.NextPhase).To(Equal("human_review"))

				review := extractReview(md)
				Expect(review.Checks.ImageExpected).To(BeTrue())
				Expect(review.Checks.ImageOptIn).To(Equal(pkg.ImageOptInAutoBuild))
				Expect(review.Checks.ImageExists).To(BeFalse())
				Expect(review.Checks.ReleaseExists).To(BeTrue())
				Expect(review.Approved).To(BeFalse())
				Expect(review.Overall).To(Equal(pkg.OverallFail))
				Expect(review.FailedChecks).To(ContainElement(pkg.CheckImage))
				Expect(review.Notes).To(ContainSubstring(
					"docker.io/bborbe/example:v1.0.0",
				))
				Expect(result.Message).To(ContainSubstring(
					"docker.io/bborbe/example:v1.0.0",
				))
			})

			It("does not fail the release when the registry errors", func() {
				fakeMaintainerConfig.FetchReturns([]byte(dockerHub), nil)
				fakeImageRegistry.ManifestExistsReturns(false, errors.New("dial tcp: refused"))

				result, md := runConfirmedRelease()

				Expect(result.Status).To(Equal(agentlib.AgentStatusDone))
				review := extractReview(md)
				Expect(review.Checks.ImageExpected).To(BeTrue())
				Expect(review.Checks.ImageExists).To(BeFalse())
				Expect(review.FailedChecks).NotTo(ContainElement(pkg.CheckImage))
				Expect(review.Notes).To(ContainSubstring("dial tcp: refused"))
				Expect(review.Notes).To(ContainSubstring(
					"docker.io/bborbe/example:v1.0.0",
				))
			})

			It("does not run the check when the push is not confirmed", func() {
				fakeMaintainerConfig.FetchReturns([]byte(dockerHub), nil)
				fakeOps.LsRemoteReturns("", nil)
				DeferCleanup(func() { _ = os.RemoveAll(tmpDir) })

				result, _ := runStep(
					taskWithResultFull("abc1234", "v1.0.0", "released", tmpDir),
				)

				Expect(result.Status).To(Equal(agentlib.AgentStatusFailed))
				Expect(fakeMaintainerConfig.FetchCallCount()).To(Equal(0))
				Expect(fakeImageRegistry.ManifestExistsCallCount()).To(Equal(0))
			})
		})

		Context("post-push release creation (spec 005)", func() {
			runConfirmedRelease := func(tag string) (*agentlib.Result, *agentlib.Markdown) {
				DeferCleanup(func() { _ = os.RemoveAll(tmpDir) })
				fakeOps.LsRemoteReturns(
					"abc1234e3cca37862f4e612a7b14c4e00af6b935",
					nil,
				)
				return runStep(taskWithResultFull("abc1234", tag, "released", tmpDir))
			}

			It("CreateReleaseOnConfirmedTag", func() {
				fakeClient.CreateReleaseReturns(true, nil)

				// The step removes the workdir on its terminal transition, so
				// the expected body must be captured before runStep returns.
				content, err := os.ReadFile(filepath.Join(tmpDir, "CHANGELOG.md"))
				Expect(err).NotTo(HaveOccurred())
				expectedBody, err := changelog.ExtractSectionBody(
					context.Background(), content, "v1.0.0",
				)
				Expect(err).NotTo(HaveOccurred())

				result, md := runConfirmedRelease("v1.0.0")

				Expect(result.NextPhase).To(Equal("done"))
				Expect(result.Status).To(Equal(agentlib.AgentStatusDone))

				Expect(fakeClient.CreateReleaseCallCount()).To(Equal(1))
				_, _, _, tagArg, titleArg, bodyArg :=
					fakeClient.CreateReleaseArgsForCall(0)
				Expect(tagArg).To(Equal("v1.0.0"))
				Expect(titleArg).To(Equal("v1.0.0"))
				Expect(bodyArg).To(Equal(expectedBody))

				Expect(extractReview(md).Checks.ReleaseExists).To(BeTrue())
			})

			It("CreateReleaseAlreadyExistsIsSuccess", func() {
				fakeClient.CreateReleaseReturns(false, nil)

				result, md := runConfirmedRelease("v1.0.0")

				review := extractReview(md)
				Expect(review.Checks.ReleaseExists).To(BeTrue())
				Expect(result.NextPhase).To(Equal("done"))
				Expect(review.FailedChecks).NotTo(ContainElement(pkg.CheckRelease))
			})

			It("CreateReleaseUnreachableFailsClosed", func() {
				fakeClient.CreateReleaseReturns(
					false,
					fmt.Errorf(
						"%w: dial tcp: connection refused",
						githubreview.ErrReleaseUnreachable,
					),
				)

				result, md := runConfirmedRelease("v1.0.0")

				Expect(result.Status).To(Equal(agentlib.AgentStatusNeedsInput))
				Expect(result.NextPhase).To(Equal("human_review"))

				review := extractReview(md)
				Expect(review.Checks.ReleaseExists).To(BeFalse())
				Expect(review.FailedChecks).To(ContainElement(pkg.CheckRelease))
				Expect(review.Notes).To(ContainSubstring("could not reach GitHub"))
				Expect(review.Overall).To(Equal(pkg.OverallFail))
				Expect(review.Approved).To(BeFalse())
			})

			It("CreateReleaseRejectedIsDistinctFromUnreachable", func() {
				fakeClient.CreateReleaseReturns(
					false,
					fmt.Errorf(
						"%w: status 403: forbidden",
						githubreview.ErrReleaseRejected,
					),
				)

				result, md := runConfirmedRelease("v1.0.0")

				review := extractReview(md)
				Expect(review.Notes).To(ContainSubstring("rejected the release"))
				Expect(review.Notes).NotTo(ContainSubstring("could not reach GitHub"))
				Expect(review.Checks.ReleaseExists).To(BeFalse())
				Expect(result.NextPhase).To(Equal("human_review"))
			})

			It("CreateReleaseBodyUnreadableStillCreates", func() {
				fakeClient.CreateReleaseReturns(true, nil)
				fakeOps.LsRemoteReturns(
					"abc1234e3cca37862f4e612a7b14c4e00af6b935",
					nil,
				)
				DeferCleanup(func() { _ = os.RemoveAll(tmpDir) })
				taskMD := strings.Replace(
					taskWithResultFull("abc1234", "v1.0.0", "released", tmpDir),
					`"local_tag":"v1.0.0"`,
					`"local_tag":"v9.9.9"`,
					1,
				)

				result, md := runStep(taskMD)

				Expect(result.Status).To(Equal(agentlib.AgentStatusDone))
				Expect(fakeClient.CreateReleaseCallCount()).To(Equal(1))
				_, _, _, _, _, bodyArg := fakeClient.CreateReleaseArgsForCall(0)
				Expect(bodyArg).To(Equal(""))

				review := extractReview(md)
				Expect(review.Notes).To(ContainSubstring("release body could not be read"))
				Expect(review.Checks.ReleaseExists).To(BeTrue())
			})

			It("CreateReleaseNotCalledWhenTagUnconfirmed", func() {
				fakeOps.LsRemoteReturns("", nil)
				DeferCleanup(func() { _ = os.RemoveAll(tmpDir) })

				result, _ := runStep(
					taskWithResultFull("abc1234", "v1.0.0", "released", tmpDir),
				)

				Expect(fakeClient.CreateReleaseCallCount()).To(Equal(0))
				Expect(result.Status).To(Equal(agentlib.AgentStatusFailed))
				Expect(result.NextPhase).To(Equal("human_review"))
			})
		})

		Context("two-run chain through the deliverer (spec 004)", func() {
			// deliverAndUnwrapTask publishes res through the real Kafka
			// deliverer and returns the task object the message carries. The
			// published value is the serialized base.Command, not the
			// CommandObject, so the event is unwrapped via base.ParseEvent.
			deliverAndUnwrapTask := func(md *agentlib.Markdown, res *agentlib.Result) *agentlib.Task {
				output, err := md.Marshal(context.Background())
				Expect(err).NotTo(HaveOccurred())

				syncProducer := &libkafkamocks.KafkaSyncProducer{}
				deliverer := factory.CreateKafkaResultDeliverer(
					syncProducer,
					base.TopicPrefix(""),
					agentlib.TaskIdentifier("gh-release-001"),
					taskWithFailedResult(),
					libtime.CurrentDateTimeGetterFunc(
						func() libtime.DateTime { return libtime.DateTime{} },
					),
				)
				Expect(deliverer.DeliverResult(context.Background(), agentlib.AgentResultInfo{
					Status:    res.Status,
					NextPhase: res.NextPhase,
					Output:    output,
					Message:   res.Message,
				})).To(Succeed())

				Expect(syncProducer.SendMessageCallCount()).To(Equal(1))
				_, msg := syncProducer.SendMessageArgsForCall(0)
				raw, err := msg.Value.Encode()
				Expect(err).NotTo(HaveOccurred())

				var cmd base.Command
				Expect(json.Unmarshal(raw, &cmd)).To(Succeed())

				event, err := base.ParseEvent(context.Background(), cmd.Data)
				Expect(err).NotTo(HaveOccurred())

				eventJSON, err := json.Marshal(event)
				Expect(err).NotTo(HaveOccurred())

				var task agentlib.Task
				Expect(json.Unmarshal(eventJSON, &task)).To(Succeed())
				return &task
			}

			It(
				"TwoRunChainParksHumanReview — two runs over the same page publish in_progress / human_review",
				func() {
					fakeOps.LsRemoteReturns("", nil)

					md, err := agentlib.ParseMarkdown(context.Background(), taskWithFailedResult())
					Expect(err).NotTo(HaveOccurred())

					first, err := step.Run(context.Background(), md)
					Expect(err).NotTo(HaveOccurred())
					Expect(first.Status).To(Equal(agentlib.AgentStatusDone))
					Expect(first.NextPhase).To(Equal("human_review"))

					second, err := step.Run(context.Background(), md)
					Expect(err).NotTo(HaveOccurred())
					Expect(second.NextPhase).To(Equal("human_review"))
					Expect(fakeOps.LsRemoteCallCount()).To(Equal(2))

					task := deliverAndUnwrapTask(md, second)

					Expect(task.Frontmatter["status"]).To(Equal("in_progress"))
					Expect(task.Frontmatter["phase"]).To(Equal("human_review"))
					Expect(task.Frontmatter["status"]).NotTo(Equal("completed"))
					Expect(task.Frontmatter["phase"]).NotTo(Equal("done"))
				},
			)
		})
	})
})

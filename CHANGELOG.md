# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## Unreleased

- chore: update github.com/bborbe/agent to v0.159.3, github.com/bborbe/collection to v1.21.13, github.com/bborbe/cqrs to v0.6.22, github.com/bborbe/errors to v1.7.5, github.com/bborbe/http to v1.29.4, github.com/bborbe/kafka to v1.31.1, github.com/bborbe/maintainer to v0.56.2, github.com/bborbe/sentry to v1.11.5, github.com/bborbe/service to v1.12.6, github.com/bborbe/time to v1.27.34, github.com/bborbe/validation to v1.5.16, github.com/bborbe/vault to v0.13.3, github.com/onsi/ginkgo/v2 to v2.41.2, github.com/onsi/gomega to v1.47.8, github.com/prometheus/common to v0.75.0

## v0.16.2

- test: start the binary with an empty environment in the main suite, so an agent pod's own `TASK_CONTENT` / `TASK_ID` / `BRANCH` cannot reach it

## v0.16.1

- fix: accumulate the previously pushed github_api_* counter values before the run-once Pushgateway push, so increase() counts each run instead of reading a flat series

## v0.16.0

- feat: label `github_api_rate_limited_total` with the rate-limit class returned by the shared `bborbe/http` classifier (`primary`, `secondary` or `unclassified`) instead of hard-coding `unclassified`, reading and restoring the response body so the caller still reads it

## v0.15.0

- refactor: switch vault domain types from github.com/bborbe/vault-cli/pkg/domain to github.com/bborbe/vault/pkg/domain and bump github.com/bborbe/agent to v0.159.1

## v0.14.4

- fix: derive the `hack/build-job.yaml` `vendor` init container's Go image from the built ref's `go.mod` `go` directive (`hack/build-cluster.sh` renders `golang:<directive>`), and bump the template's fallback pin to `golang:1.27.5` to match `go.mod` — a Go bump no longer leaves the build job behind

## v0.14.3

- fix: CLAUDE.md names the new code folder for the flow guide

## v0.14.2

- fix: `ai_review` faithfulness compares the final `## vX.Y.Z` body against the `## Unreleased` body of the commit being cut (HEAD^ in the workdir) instead of the planning-time snapshot at the task's `ref`, so a bullet merged between planning and execution is reported `present` rather than `hallucinated`

## v0.14.1

- fix: bump `bborbe/maintainer` to v0.56.0, whose `DockerBuildConfig` declares `pushSecret` and `deadlineSeconds` — a repo carrying those two keys (the release watcher's own build config owns them) was rejected here as `invalid_config` on every parse, so it could not be released at all

## v0.14.0

- feat(planning): a repo declaring `changelog: from-commits` in `.maintainer.yaml` now builds its release section from the commit range when no `## Unreleased` heading exists. Planning fetches GitHub's compare range, admits only conventional `feat`/`fix`/`perf`/`revert` subjects (suppressing a `Changelog: skip` trailer), buckets entries per merged PR, and records the full `from_commit`/`to_commit` SHAs and any dropped subjects on the plan. Execution inserts the new `## vX.Y.Z` section above the newest version heading, or after the preamble when none exists. The hand-written `## Unreleased` path is unchanged and makes no compare fetch

## v0.13.0

- feat: count every GitHub API HTTP round trip in `pkg/githubapimetrics` and expose it as `github_api_calls_total` and `github_api_rate_limited_total` on the per-run pushgateway registry, split by rate-limit bucket (core, search, graphql) derived from the request path, outcome, App id and a new `CLUSTER` label; the counting transport sits inside the retry transport so each wire attempt is counted

## v0.12.4

- fix: report an unreadable `ai_review` evidence source (missing workdir, `git diff-tree` failure, unreadable CHANGELOG) as `overall: "infra_error"` with an `infra_error` field and an empty `failed_checks`, instead of a content verdict (`UnexpectedFileChange` / `Faithfulness`); an infra error outranks a content failure, and the LLM-unreachable path stays `unknown`

## v0.12.3

- chore: update Go to 1.27.5 and github.com/bborbe/agent to v0.151.0, github.com/bborbe/collection to v1.21.11, github.com/bborbe/errors to v1.7.2, github.com/bborbe/http to v1.29.1, github.com/bborbe/kafka to v1.30.6, github.com/bborbe/sentry to v1.11.3, github.com/bborbe/service to v1.12.3, github.com/bborbe/time to v1.27.32, github.com/bborbe/validation to v1.5.14, github.com/bborbe/vault-cli to v0.209.0, github.com/onsi/ginkgo/v2 to v2.36.0, github.com/onsi/gomega to v1.45.0

## v0.12.2

- chore: update github.com/bborbe/maintainer to v0.53.0 so this agent's strict `.maintainer.yaml` parse accepts `prReviewer.triggerMode`; without the bump a repo that sets the key fails this agent's planning step with `field triggerMode not found`

## v0.12.1

- chore: update github.com/bborbe/agent to v0.150.0, github.com/bborbe/collection to v1.21.10, github.com/bborbe/cqrs to v0.6.19, github.com/bborbe/http to v1.28.3, github.com/bborbe/kafka to v1.30.5, github.com/bborbe/maintainer to v0.52.2, github.com/bborbe/time to v1.27.31, github.com/bborbe/validation to v1.5.13, github.com/bborbe/vault-cli to v0.203.1, github.com/onsi/ginkgo/v2 to v2.35.0

## v0.12.0

- feat: the GitHub API base URL is now configurable per agent via `GITHUB_API_BASE_URL`. Unset, all four clients (`githubtags`, `githubchangelog`, `githubreview`, `maintainerconfig`) keep using `https://api.github.com` exactly as before; set, each client sends its requests to the named base and the retry transport follows it, so a controlled rate-limit probe can point a client at a stub without a code change

## v0.11.6

- fix: the four GitHub HTTP clients (`githubtags`, `githubchangelog`, `githubreview`, `maintainerconfig`) now bound the total retry sleep rather than a single wait. `MaxWait` drops from five seconds to one so the worst case across the default five attempts (5 × 1s = 5s) stays inside the client's 15-second timeout; previously a server sending a repeated short `Retry-After` could accumulate 25 seconds of sleeping and surface `retry wait cancelled: context deadline exceeded` instead of the real 429/403. A wait beyond one second is still deferred immediately, so the rate-limit response is returned promptly

## v0.11.5

- fix: the GitHub HTTP clients (`githubtags`, `githubchangelog`, `githubreview`, `maintainerconfig`) now defer any rate-limit retry whose wait exceeds five seconds, so the caller sees the real 429/403 response promptly instead of blocking until the client's 15-second timeout surfaces a context-deadline error; shorter waits are still slept and retried

## v0.11.4

- fix: all four GitHub HTTP clients (`githubtags`, `githubchangelog`, `githubreview`, `maintainerconfig`) now retry a rate-limited response instead of failing the work item. A 429 or a rate-limiting 403 from `api.github.com` is retried with the wait the response asks for, up to five attempts, through the shared `github.com/bborbe/http` retry round tripper, and each retry logs the attempt, status, class and wait. The dependency is raised to `v1.28.1` so a 429 carrying positive remaining quota classifies as `secondary` rather than `unclassified`
- fix(planning): a release task whose ref is already contained in the effective current version's tag now closes as `completed` instead of re-planning the next version. The "already released?" check previously ran only after a `P1_unreleased_not_first` validation failure, so a healthy re-trigger re-planned forever and never wrote a terminal state — measured across 24 records on 2026-11-08. The check now runs on every planning pass and uses GitHub's compare payload (ref contained in the tag commit) rather than commit equality, which could never fire because the release commit is a child of the task ref. A ref ahead of or diverged from the tag still plans; any lookup or compare error falls through to planning unchanged

## v0.11.3

- chore: update github.com/bborbe/agent to v0.148.3, github.com/bborbe/collection to v1.21.9, github.com/bborbe/cqrs to v0.6.17, github.com/bborbe/errors to v1.7.1, github.com/bborbe/kafka to v1.30.3, github.com/bborbe/maintainer to v0.52.1, github.com/bborbe/sentry to v1.11.1, github.com/bborbe/service to v1.12.2, github.com/bborbe/time to v1.27.29, github.com/bborbe/validation to v1.5.12, github.com/bborbe/vault-cli to v0.200.6

## v0.11.2

- chore: remove orphaned section comments left in `.trivyignore` by the stale-ignore sweep

## v0.11.1

- chore: remove 23 stale vulnerability ignores (withdrawn advisory, module absent from go.mod, or version outside the affected range)
- chore: install Trivy from a pinned release tarball in CI so the job no longer depends on the retired apt-key helper

## v0.11.0

- feat: `make build` resolves `BUILD_TARGET` from a bounded sun probe - sun when reachable, local docker as the fallback. An explicit `BUILD_TARGET` always wins, and the decision prints at parse time so it is visible under `make -n`

## v0.10.2

- chore: update github.com/bborbe/agent to v0.139.7, github.com/bborbe/collection to v1.21.6, github.com/bborbe/errors to v1.6.6, github.com/bborbe/kafka to v1.29.13, github.com/bborbe/maintainer to v0.51.1, github.com/bborbe/sentry to v1.10.7, github.com/bborbe/time to v1.27.26, github.com/bborbe/validation to v1.5.9, github.com/bborbe/vault-cli to v0.191.0, github.com/onsi/ginkgo/v2 to v2.34.0

## v0.10.1

- fix(planning): a release task whose ref is already contained in the effective current version's tag now closes as `completed` instead of re-planning the next version. The "already released?" check previously ran only after a `P1_unreleased_not_first` validation failure, so a healthy re-trigger re-planned forever and never wrote a terminal state — measured across 24 records on 2026-11-08. The check now runs on every planning pass and uses GitHub's compare payload (ref contained in the tag commit) rather than commit equality, which could never fire because the release commit is a child of the task ref. A ref ahead of or diverged from the tag still plans; any lookup or compare error falls through to planning unchanged

## v0.10.0

- feat: the `## Review` block records `image_opt_in` alongside `image_expected`, so a consumer can tell a repo that never opted into `dockerBuild` (`none`) from one whose check never ran (`skipped`), a missing `.maintainer.yaml` (`no_config`), an empty `destinations` list (`empty_destinations`), and a probed build (`auto_build`). `image_expected: false` was previously written for all five causes and could not be counted, so a repo carrying a `Dockerfile` and no opt-in closed `pass` with nothing naming the gap. `hack/report-image-opt-in.py` reads the recorded release reviews and lists every such repo, reconciling the reviewed and unreviewed populations.

## v0.9.2

- fix: a confirmed release now creates the GitHub Release object for its tag in the same run, with the tag as the only input. The `## Review` block records `release_exists`, and an unreachable or rejecting GitHub fails the `Release` check and parks the task at `human_review` instead of closing it. An already-existing release counts as present, so re-running a released task does not fail; a CHANGELOG section that cannot be read is created with an empty body plus a note.

## v0.9.1

- fix: the post-release image check waits for the in-cluster build instead of probing once. The build is asynchronous — the watcher dispatches the Job on its own poll cycle and the build takes ~6-9 minutes, while this step runs seconds after the tag push — so a single probe reported `image_exists: false` on healthy releases and, on the genuine-absence path, parked them at `human_review`. Measured on `bborbe/agent-task-executor` v0.57.5: release task written at 09:17Z, build Job created at 09:21Z. The wait is bounded at 20 min (20 s interval) because the worst observed case is ~4 min of watcher dispatch delay plus a 6-9 min build; a probe that never succeeds is still a failure, and both an unreachable registry and a cancelled wait close the release with a note rather than a false absence

## v0.9.0

- feat: opt into `dockerBuild` (`autoBuild: true`, destination `dockerhub`) so a release tag builds and publishes `docker.io/bborbe/github-releaser-agent:<tag>` in-cluster. The template was fixed in v0.8.2, but without this block the build gate reads `autoBuild` as absent and dispatches nothing — which is why `v0.7.0`, `v0.8.0` and `v0.8.2` all shipped with no image

## v0.8.2

- fix: remove the two build-job template tokens the release-to-image renderer does not know — `__NAMESPACE__` and `__DOCKER_REGISTRY__`. The renderer aborts on any surviving `__TOKEN__` (`ErrUnrenderedToken`, logged `reason=unrendered_token`), so every tag on this repo dispatched and then skipped, and `v0.7.0`/`v0.8.0` shipped with no image. The namespace is forced by the renderer (`build` when the manifest names none), and `DOCKER_REGISTRY` is hardcoded `docker.io` on the same line in `git-rest`, whose template the renderer accepts

## v0.8.1

- chore: restate the do-not-merge contract in the gate workflow

## v0.8.0

- feat: the `## Review` block now records `image_expected` and `image_exists` after the pushed tag is confirmed on the remote. A repo that opts into `dockerBuild.autoBuild` in `.maintainer.yaml` but has no image at the released tag fails the new `Image` check and parks the task at `human_review`; a repo that never opted in, an empty `destinations` list, and an unreachable registry are never reported as a missing image.

## v0.7.0

- feat: build the image inside a cluster via `make build BUILD_TARGET=<cluster>`

## v0.6.3

- fix: a release whose `## Result` is `failed` is no longer recorded as `completed` unless the remote confirms the planned tag. The `ai_review` short-circuit now asks the remote once before any terminal decision, so a tag that is absent, or a remote that cannot be asked, parks the task at `phase: human_review` / `status: in_progress` instead of closing it. The `## Review` block now derives `tag_exists` from the actual observation and reports `tag_at_expected_sha` as not evaluated, instead of hardcoding both to `true`, and a rejected release stays visible instead of being re-triggered into a false completion.

## v0.6.2

- chore: update github.com/bborbe/agent to v0.132.5, github.com/bborbe/cqrs to v0.6.15, github.com/bborbe/errors to v1.6.5, github.com/bborbe/kafka to v1.29.2, github.com/bborbe/maintainer to v0.50.14, github.com/bborbe/sentry to v1.10.6, github.com/bborbe/service to v1.11.2, github.com/bborbe/time to v1.27.19, github.com/bborbe/vault-cli to v0.184.0

## v0.6.1

- fix: git subprocesses now inherit the proxy variables (`HTTPS_PROXY`, `HTTP_PROXY`, `NO_PROXY` and their lowercase spellings) when set, alongside `HOME` and `PATH`. The env allowlist carried only `HOME` and `PATH`, so every clone, `ls-remote` and push connected directly and would be refused in a proxy-only namespace while the rest of the pod reached the network through the proxy. The allowlist stays explicit — no other pod variable reaches git — and a test asserts an unrelated secret-shaped variable is not passed through.

## v0.6.0

- revert: drop the protected-branch pull-request fallback. The releaser pushes the release commit and tag directly, and a branch-protection rejection is not the agent's to solve: on a personal account, classic branch protection has no per-App bypass, so it blocks the App no matter what the ruleset allows. The fix is to delete the classic protection so the ruleset governs — verified 2026-10-21 by a live release landing on `bborbe/notification-controller` immediately after that removal.

## v0.5.0

- fix: When branch protection rejects the direct push (`GH013` / `GH006`), the releaser falls back to a pull request — it pushes the release commit to `release/<tag>`, opens a PR titled `release <tag>` with the CHANGELOG section as the body, pushes the annotated tag, and parks the task at `human_review` with the PR URL instead of failing, leaving the merge to a human and never force-pushing.
- feat: Record the protected-branch fallback on the task page as `path: "pr-merge"` with `pull_request_url`, reusing an already-open `release/<tag>` pull request instead of opening a second one.
## v0.4.20

- chore: update Go to 1.27.3 and github.com/bborbe/agent to v0.112.0, github.com/bborbe/kafka to v1.28.4, github.com/bborbe/vault-cli to v0.177.0

## v0.4.19

- chore: update github.com/bborbe/agent to v0.104.0, github.com/bborbe/sentry to v1.10.5, github.com/bborbe/vault-cli to v0.176.1

## v0.4.18

- chore: update github.com/bborbe/agent to v0.103.1, github.com/bborbe/kafka to v1.28.3, github.com/bborbe/maintainer to v0.50.12, github.com/bborbe/service to v1.11.0, github.com/bborbe/time to v1.27.17, github.com/bborbe/vault-cli to v0.174.0

## v0.4.17

- chore: update github.com/bborbe/maintainer to v0.50.10

## v0.4.16

- chore: update Go to 1.27.2 and github.com/bborbe/agent to v0.100.0, github.com/bborbe/cqrs to v0.6.12, github.com/bborbe/errors to v1.6.3, github.com/bborbe/kafka to v1.27.1, github.com/bborbe/maintainer to v0.50.9, github.com/bborbe/sentry to v1.10.4, github.com/bborbe/service to v1.10.16, github.com/bborbe/time to v1.27.16, github.com/bborbe/vault-cli to v0.168.4, github.com/onsi/ginkgo/v2 to v2.33.1, github.com/onsi/gomega to v1.44.0, github.com/prometheus/client_golang to v1.25.0

## v0.4.15

- fix: bump `osv-scanner` to v2.6.0 and `golang.org/x/net` to v0.60.0 so the Linux vulnerability gates stop failing. v2.3.1 pins `golang.org/x/tools` v0.38.0, whose SSA builder aborts with `unexpected expr: *ast.KeyValueExpr` on the promoted-field composite-literal key Go 1.27 permits in the Linux stdlib, so a repo on the old pin passes locally on darwin and fails only in Linux CI. `x/net` v0.58.0 carries `GO-2026-6603/6610/6611/6612/6617`, which fail both `vulncheck` and `trivy`.

## v0.4.14

- docs: Remove the dark-factory approval gate from this repo's `CLAUDE.md`. It contradicted the global `execution-phase-no-reask` carve-out and would have stopped every spec and prompt approval.

## v0.4.13

- fix: **the JSON verdict parsers tolerate a backslash that is not a valid JSON escape, so a changelog bullet quoting a regex no longer fails its own release.** All three parsers (`ParseFaithfulnessResponse`, `ParseRewriteVerdict`, `ParseBumpVerdict`) hand `encoding/json` a document a model produced, and the model is asked to echo changelog lines verbatim. A bullet quoting a regex character class therefore came back carrying a raw backslash escape that JSON does not define; `encoding/json` rejected the whole document, and the `ai_review` Faithfulness check discarded the model's **passing** verdict, recording the run as `failed checks: Faithfulness`. Observed 2026-10-04 on `bborbe/claude-supervisor`: three identical pod failures, release parked at `human_review`. The new `unmarshalLenient` doubles only backslashes that cannot begin a valid escape, leaving the quote, newline, tab, backslash and slash forms untouched, so a document that was already correct decodes to exactly the value it did before. The unicode form is passed through only when its four hex digits are well formed — a malformed one, such as a brace-form regex escape, is repaired too, rather than left to fail the parse one input later. ⚠️ **The backspace escape is deliberately NOT repaired** — it is valid JSON, and the parser cannot tell a regex word-boundary the model wrote from a backspace the model meant; the residual is pinned by its own spec rather than silently repaired. ⚠️ **This bullet deliberately avoids quoting the offending regex literally**: the production releaser cutting *this* release is still the unfixed one, so a literal invalid escape here could block the very fix that removes it. The change is a knowing departure from `maintainer` spec 074's "parse-or-discard, not parse-or-repair" constraint — that prohibition targets the ambiguous double-quote repair it wrestled with, whereas a backslash that begins no valid escape has no ambiguity at all: doubling it is the unique repair.

## v0.4.12

- fix: `LsRemote` queries `refs/tags/<tag>*` instead of the exact ref, so git emits the peeled `refs/tags/<tag>^{}` line. With an exact ref, git returns a single line for an **annotated** tag carrying the TAG OBJECT sha — and `ai_review` compares that value against a commit sha (`strings.HasPrefix(obs.SHA, result.CommitSHA)`), which can never match a tag-object sha. Every release was therefore mis-verdicted `superseded` and reported `failed` even though the tag had landed, and the controller's retries then failed with `unreleased_not_found` because `## Unreleased` was already consumed. Since `GitOps.Tag` supports annotated tags only, this affected every release. Same failure shape as the v0.4.11 short-vs-full SHA fix one layer down: there the two values differed in length, here in object kind, so the prefix comparison does not rescue it. Widening the pattern is safe — `parseLsRemoteOutput` matches on the exact `refs/tags/<tag>` / `^{}` suffixes, so siblings the glob also matches (e.g. `v2.40.0-rc0`) are discarded.

## v0.4.11

- fix: execution post-check compares the observed full remote SHA against the recorded short SHA by prefix instead of exact equality, so a landed release is verdicted `released` rather than mis-verdicted `superseded` (the short SHA from `git rev-parse --short HEAD` can never equal the remote's 40-char SHA)
- fix: ai-review verifies the pushed tag against the remote before claiming a release — after `Push` it consults `refs/tags/<tag>` once, and `## Result` reads `released` only when the observed remote SHA prefix-matches the recorded `commit_sha`. A push that reported success but whose tag the remote does not confirm is downgraded to the `failed` shape and parked for a human; a push error whose tag the remote does confirm keeps `released` and records the push error on the review. An unreachable remote is fail-closed (non-success, parked). The `!approved` review-override path reconciles from the observation it already made and never re-asks the remote.

## v0.4.10

- chore: update Go to 1.27.1 and github.com/bborbe/agent to v0.87.4, github.com/bborbe/errors to v1.6.1, github.com/bborbe/kafka to v1.25.15, github.com/bborbe/maintainer to v0.50.7, github.com/bborbe/service to v1.10.13, github.com/bborbe/time to v1.27.14, github.com/bborbe/vault-cli to v0.126.3

## v0.4.9

- fix: `make build` refuses to stamp a version onto a tree that is not that version's tag (`check-version-tag`, escape hatch `ALLOW_UNTAGGED_BUILD=1`). `VERSION` defaults to the newest tag repo-wide, so an operator-run build from an untagged or older tree silently republishes under the newest tag. The guard compares `git describe --exact-match HEAD` against `$(VERSION)` and exits non-zero on mismatch.

## v0.4.8

- chore: update github.com/bborbe/agent to v0.85.1, github.com/bborbe/cqrs to v0.6.10, github.com/bborbe/errors to v1.6.0, github.com/bborbe/kafka to v1.25.11, github.com/bborbe/maintainer to v0.50.5, github.com/bborbe/sentry to v1.10.1, github.com/bborbe/service to v1.10.11, github.com/bborbe/time to v1.27.12, github.com/bborbe/vault-cli to v0.121.0, github.com/onsi/gomega to v1.43.0

## v0.4.7

- chore: update go module dependencies

## v0.4.6

- chore: update github.com/bborbe/agent to v0.83.1, github.com/bborbe/errors to v1.5.21, github.com/bborbe/maintainer to v0.50.3, github.com/bborbe/vault-cli to v0.116.2

## v0.4.5

- chore: update Go to 1.27.0 and github.com/bborbe/agent to v0.83.0, github.com/bborbe/cqrs to v0.6.8, github.com/bborbe/errors to v1.5.20, github.com/bborbe/kafka to v1.25.9, github.com/bborbe/maintainer to v0.50.1, github.com/bborbe/sentry to v1.9.27, github.com/bborbe/service to v1.10.9, github.com/bborbe/time to v1.27.10, github.com/bborbe/vault-cli to v0.116.1

## v0.4.4

- chore(build): run `gofmt -w` last in the `format` target so golines' wrapping is normalized before the gofmt lint check; bump `GOLANGCI_LINT_VERSION` v2.12.2 → v2.13.1 and `ERRCHECK_VERSION` v1.10.0 → v1.20.0 in `tools.env` for Go 1.27 toolchain compatibility

## v0.4.3

- chore: update dependencies (bborbe/agent v0.81.3, cqrs v0.6.7, errors v1.5.18, kafka v1.25.8, maintainer v0.49.1, sentry, service, time, vault-cli)

## v0.4.2

- fix(build): bump the Dockerfile build stage `golang:1.26.5` → `golang:1.26.6` to match `go.mod`. The maintainer v0.49.0 bump in v0.4.1 pulled that library's `go 1.26.6` requirement in via `go mod tidy`, but the image still pinned 1.26.5, so `make buca` failed with `go.mod requires go >= 1.26.6 (running go 1.26.5; GOTOOLCHAIN=local)`. `make precommit` could not catch it — it builds with the host toolchain, and only the container pins a Go version. v0.4.1 therefore has a git tag but no publishable image

## v0.4.1

- fix: bump `github.com/bborbe/maintainer` v0.48.0→v0.49.0, whose `ParseStrict` ignores unknown top-level namespaces instead of rejecting them. The agent's `maintainerconfig.Parse` aliases that strict parser, so any namespace newer than the pinned lib failed the whole config: `goUpdate:` produced `field goUpdate not found`, planning returned `error_category=invalid_config`, and the cleared assignee left the release task unretried — `bborbe/github-update-go-watcher` and `bborbe/go-skeleton` both stopped releasing silently on 2026-08-16. Second occurrence of this class after `release.allowFork`; typos inside a known namespace still fail loudly

## v0.4.0

- feat(githubtags): add `TagsFetcher.CommitSHAForTag` — resolves a tag name to the commit SHA it points at via the tags-list endpoint (`commit.sha` is already dereferenced for annotated tags, so no second request), with an `ErrTagNotFound` sentinel for the tag-absent case and a shared `collectTags` pagination pass
- feat(planning): close a release task as `completed` instead of escalating when the task ref is the commit the effective current version's tag already points at — a release check re-fired against a release commit is nothing to release, not a malformed changelog. The tag's commit SHA is consulted only after a `P1_unreleased_not_first` validation failure, matched hex-only, case-insensitively, at 7 characters or more, and every other case (different commit, absent tag, lookup error, short or non-hex ref, any other precondition) escalates byte-identically to before

## v0.3.2

- fix(deps): bump `github.com/bborbe/maintainer` v0.45.0 → v0.48.0 so `release.allowFork` parses. The agent's `maintainerconfig.Parse` aliases the lib's `ParseStrict` (`KnownFields(true)`), so a repo that opted a fork into auto-release with `allowFork: true` failed the whole config with `field allowFork not found in type maintainerconfig.ReleaseConfig` and dropped the release task into `human_review`. Hit live on `bborbe/tts-mcp` after `github-release-watcher` v0.3.1 shipped the fork gate — the watcher parses leniently and was unaffected, so the break only surfaced at the agent. Adds a regression test pinning the strict-parse behaviour for `allowFork`.

## v0.3.1

- fix(deps): bump `github.com/klauspost/compress` v1.18.6 → v1.18.7 (GO-2026-5841, OOB read in `s2`). Master CI was green at 9bebd96 on 2026-07-21 and went red purely from vuln-DB drift — no code changed — blocking every PR in the repo
- docs(readme): add a `## License` section pointing at the root `LICENSE` file (BSD-style), satisfying `go-licensing/readme-license-section-required`
- docs(readme): drop `REPO_ALLOWLIST` from the env table — the binary never reads it (zero non-README hits outside `vendor/`), so the entry advertised a scope boundary that enforced nothing. Repo scope is enforced upstream by `github-release-watcher` plus IAT identity, as `pkg/git/error_classifier.go` already documents. The dead `agent.env.REPO_ALLOWLIST` values entries were removed from quant in parallel

## v0.3.0

- feat: Add `pkg/githubtags` package — read-only GitHub REST API fetcher that returns the highest-semver tag from a repository's tag list, with pagination across all pages, `ErrNoTags` sentinel for empty/non-semver repos, and full counterfeiter mock
- feat: Add `semver.IsValid(v string) bool` and `semver.Highest(names []string) (string, bool)` pure-Go helpers for strict three-component semver validation and numeric comparison
- feat(planning): resolve `current_version` from the target repo's highest remote semver tag at plan time (spec 001), falling back to the emit-time snapshot only on no-tags or transient-error — fixes the stale-snapshot collision that silently dropped releases
- fix(planning): resolve `current_version` from the target repo's latest remote semver tag at plan time instead of the emit-time frontmatter snapshot, so a repo tagged between task emit and run (e.g. a second release cut for a different `## Unreleased` item) bumps above the true latest tag and cuts the correct next version rather than colliding with an existing tag and dropping the release as `superseded`. On zero remote tags (fresh repo) planning falls back to the snapshot cleanly; on a transient tag-fetch error it degrades to the snapshot and surfaces a non-fatal warning on the `## Plan` block — never fail-closed. The missing-`current_version` escalation contract is unchanged.

## v0.2.0

- feat(planning): clamp a disallowed `major` bump down to `minor` instead of escalating to `human_review`. When major is not permitted (no `.maintainer.yaml` `release.allowMajorBump` and no `--allow-major`/`ALLOW_MAJOR` override), a would-be breaking release now ships as a minor — a release never stalls in `human_review` solely because a major bump is disallowed. Two layers: the bump-classification prompt is told at call time not to return `major` (soft guidance), and the planning code caps `major`→`minor` deterministically (hard guarantee). The pre-1.0 cap and the full range when major IS allowed are unchanged.
- fix(build): make `ROOTDIR` resolution git-optional (`git rev-parse … || $(CURDIR)`) in `Makefile.variables` + `Makefile.precommit`, so `make precommit` works inside a gitless container / git worktree — unblocks the dark-factory container preflight.

## v0.1.2

- fix(security): clear the precommit vulnerability baseline — bump Go 1.26.4 → 1.26.5 (GO-2026-5856, stdlib) and `golang.org/x/text` v0.38.0 → v0.40.0 (CVE-2026-56852); ignore the unfixable `golang.org/x/crypto/openpgp` advisory GO-2026-5932 (`VULNCHECK_IGNORE` + `.trivyignore`, package unmaintained by design).

## v0.1.1

- refactor: import the shared library from its new root module path `github.com/bborbe/maintainer` (was `github.com/bborbe/maintainer/lib`) and bump to `@v0.45.0`. The maintainer repo flattened `lib/` to its root to match the `bborbe/agent` layout. No behavior change.

## v0.1.0

- Extracted from the `bborbe/maintainer` monorepo (`agent/github-releaser`) into a standalone
  publish-only repository. Shared code now comes from the versioned
  `github.com/bborbe/maintainer/lib` module instead of a local `replace`. Builds and
  publishes `docker.io/bborbe/github-releaser-agent:<version>` via `make buca`.

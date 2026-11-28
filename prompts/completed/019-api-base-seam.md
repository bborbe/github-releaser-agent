---
status: completed
summary: Made the GitHub API base URL configurable via GITHUB_API_BASE_URL in all four HTTP clients, with tests and a CHANGELOG entry
execution_id: releaser-seam-exec-019-api-base-seam
dark-factory-version: v0.198.17
created: "2026-11-28T19:06:39Z"
queued: "2026-11-28T19:06:39Z"
started: "2026-11-28T19:07:55Z"
completed: "2026-11-28T19:09:57Z"
---

<summary>
- Each GitHub client's API base URL can now be overridden by an environment variable
- Unset, every client uses the production GitHub API exactly as today
- Set, the client talks to whatever base the variable names, which is what lets a probe point an agent at a stub
- The retry transport follows the overridden base, so a stub host is retried too
- Nothing changes for any deployment that does not set the variable
</summary>

<objective>
Make the GitHub API base URL configurable per agent, so a controlled rate-limit probe can point a client at a stub without a code change at probe time.
</objective>

<context>
Read CLAUDE.md for project conventions.

Four packages build GitHub clients and each hard-codes the base:

- `pkg/githubtags/tags.go` — `NewHTTPTagsFetcher` sets `apiBase: "https://api.github.com"` and `Transport: retryTransportFor(...)`.
- `pkg/githubchangelog/fetcher.go` — `NewHTTPFetcher`, same shape.
- `pkg/githubreview/client.go` — `NewHTTPClient` delegates to `newHTTPClientWithBase(token, "https://api.github.com")`.
- `pkg/maintainerconfig/fetcher.go` — `NewHTTPFetcher`, same shape.

Each package already carries a `retryTransportFor(apiBase string) http.RoundTripper` helper that derives `RetryHosts` from the base URL, so the retry transport follows whatever base is used.

**Why this is needed:** a controlled rate-limit probe cannot be done with `hostAliases` alone — redirecting DNS still leaves the request on `https://api.github.com`, and a stub cannot present a certificate the pod trusts. Pointing the base at `http://api.github.com:8080/` keeps the hostname as `api.github.com` (so `RetryHosts` still matches, since the library compares `req.URL.Hostname()`) while carrying plain HTTP to the stub. That is the mechanism the sibling's watchers already use.
</context>

<requirements>
1. In each of the four packages, add one unexported helper:

   ```go
   // apiBaseFromEnv returns GITHUB_API_BASE_URL when set, so a probe can point
   // this client at a stub, and the production GitHub API otherwise.
   func apiBaseFromEnv() string {
       if v := os.Getenv("GITHUB_API_BASE_URL"); v != "" {
           return v
       }
       return "https://api.github.com"
   }
   ```

   Add `os` to the imports where missing. Name it `apiBaseFromEnv` in every package so the four are recognisably the same construct.

2. In each **production** constructor, read the base once and use it for both fields:

   ```go
   func NewHTTPTagsFetcher(token string) TagsFetcher {
       apiBase := apiBaseFromEnv()
       return &httpTagsFetcher{
           client: &http.Client{
               Timeout:   15 * time.Second,
               Transport: retryTransportFor(apiBase),
           },
           token:   token,
           apiBase: apiBase,
       }
   }
   ```

   Apply the same shape to `githubchangelog.NewHTTPFetcher` and `maintainerconfig.NewHTTPFetcher`. For `githubreview.NewHTTPClient`, pass the env value through its existing delegation: `return newHTTPClientWithBase(token, apiBaseFromEnv())`.

   Read the base **once per constructor** and use the same value for `apiBase` and `retryTransportFor`, so a host cannot differ between the request and the retry hosts.

3. Do **not** change the `*WithBase` test seams — they take an explicit base and must keep doing so.

4. Do not change request building, pagination, header sets, error wording, sentinel errors, or any exported signature. The variable is additive: unset must behave exactly as today.

5. Add one test per package proving the seam, using the package's existing `export_test.go` alias:
   a. **Unset uses production.** With `GITHUB_API_BASE_URL` unset (`os.Unsetenv` in a `DeferCleanup`-restored helper), construct via the production constructor and assert the client's requests go to `api.github.com` — simplest observable: the transport's retry hosts, or a request that fails to reach a local stub.
   b. **Set uses the override.** `t.Setenv("GITHUB_API_BASE_URL", <httptest server URL>)`, construct via the production constructor, issue one request, and assert **the stub received it**.

   If a package exposes no way to observe the constructed client's base without exporting something new, test through behaviour (b) only and say so in the completion report — do not add an exported accessor just for the test.

6. Update `CHANGELOG.md` with one `## Unreleased` bullet describing the env-configurable base URL. If no `## Unreleased` section exists, create one directly above the newest released `## vX.Y.Z` heading.

7. Before finishing, re-run `<verification>` and confirm it passes; then walk each numbered requirement against the change and report any that is unmet.
</requirements>

<constraints>
- Do NOT commit — dark-factory handles git
- Existing tests must pass unchanged
- Do not change the `*WithBase` constructors, the client timeouts, `retryTransportFor`'s body, or any exported signature
- The variable must be additive: no deployment that leaves it unset may change behaviour
- Add no dependency
</constraints>

<verification>
Run `ROOTDIR=/workspace make precommit` -- must pass.
</verification>

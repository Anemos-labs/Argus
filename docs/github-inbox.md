# Review an open GitHub pull request

You can start a review from a private console without exposing a webhook port.
Argus needs outbound access to GitHub, an installed App, an enabled project
and an available reviewer. Private projects can also use [outbound checks](outbound-reviews.md) or [signed webhooks](webhooks.md).

1. Choose **Run review**. Open pull requests load automatically for the
   selected project. Switching projects loads the new repository’s list.
2. Filter by number, title, target branch or head commit. Choose a row. You can also enter a PR number directly.
3. Choose **Preview revision**, then check the full head, base and target
   branch. For each manual review, confirm those exact commits and select
   **Start review**. A new revision requires fresh confirmation.
4. If Argus shows [supply-chain checks](supply-chain.md) from a prior review of
   the exact same commits, verify each item independently before completing
   the [checklist](verification-checklist.md). Leave every item unchecked
   to run another review with verification still pending.

A public repository, fork, bot or unverifiable contribution requires
[restricted review](evidence.md). The console blocks these reviews on
deployments without the file-only worker. Check the publication notice
before approving. Restricted findings stay local by default. If the project
enables [GitHub reports](review-trust.md#github-reports-for-restricted-reviews),
the preview shows whether approval covers a summary and individual inline
discussions. Each screened finding can have its own GitHub thread.

Browsing alone never starts a review, calls a model or writes to a repository.
Choose **Refresh list** to fetch current entries. Filtering uses only the rows already
loaded.

## What the list reads

Argus requests a [GitHub installation token](https://docs.github.com/en/rest/apps/apps#create-an-installation-access-token-for-an-app)
for the selected repository with only `metadata:read` and `pull_requests:read`.
Argus authenticates the token request with a signed App JWT. The inbox client then
[reads repository metadata](https://docs.github.com/en/rest/repos/repos?apiVersion=2022-11-28#get-a-repository)
and [lists open pull requests](https://docs.github.com/en/rest/pulls/pulls?apiVersion=2022-11-28#list-pull-requests)
by most recent update. The review worker uses separate credentials.

The authenticated admin endpoint `GET /api/projects/{id}/pulls` returns a
transient response with `Cache-Control: no-store`. It verifies the saved
repository ID and full name before listing, even for an empty project, and
checks the base repository on each PR. The webhook listener has no inbox route.

```json
{
  "pulls": [
    {
      "number": 42,
      "title": "Update the import guide",
      "draft": false,
      "head": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
      "base": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
      "baseRef": "main",
      "updatedAt": "2026-01-02T12:34:56Z"
    }
  ],
  "partial": false
}
```

GitHub can include descriptions, authors and URLs in the upstream response.
The inbox decoder skips those fields. Argus keeps the list out of the project
catalog and review history. Treat titles and branch names as untrusted text.
The list limits titles to 1,024 bytes and normalizes whitespace and control
characters for display.

The confirmation dialog sends the number (for example `{"number":42}`) to
`POST /api/projects/{id}/preview`. A second read-only request to GitHub
verifies the full revision, current project identity and origin. A permitted
response contains a one-use value that expires in five minutes. It is held in
memory and consumed on submission, even if the queue refuses the job.
On restricted previews, `githubReports` indicates publication. When
`githubThreads` is also true, the approval covers individual diff discussions.
A settings change requires a fresh preview.
`POST /api/projects/{id}/run` takes the number and `permit`. For explicit
verification include both `supplyRun` and `supplyChecks`, the ordered list
of confirmed check IDs from the preview. Omit both for a review without
verification. Never log these requests.
For Astra, the preview also accepts an optional integer `passes` from 1 to 1,000.
Changing the limit requires a fresh preview. Only the server can attach the
approved limit to the job. Never submit it to the run endpoint. Heimdallm
uses the remaining dollar budget across passes. See [large changes](evidence.md#large-changes).

A default-branch map still uses `{"number":0}` without a permit.

The worker verifies current permissions before starting. It rechecks the
project, both commits and policy before publishing. Start again from the
preview when a revision moves or access changes.

## Limits and recovery

Argus requests up to four pages of 25 rows, with an 8 MiB limit per response.
It reads [pagination relations](https://docs.github.com/en/rest/using-the-rest-api/using-pagination-in-the-rest-api)
and builds each request locally. The token request has an eight-second
deadline. Repository lookup and listing share a 20-second deadline.

| Result | Meaning |
| --- | --- |
| `200`, empty list | GitHub returned no open PRs for the verified project. |
| `200`, `partial: true` | More results may exist at the limit, or the list changed across pages. Duplicate PR numbers appear once. Enter a missing number directly. |
| `404` | Refresh the project list. The project ID is unknown. |
| `409` | Check the connection and project status. Access may have changed during loading. |
| `502` | Check GitHub App access and refresh project metadata before retrying. Invalid or unavailable pages discard all rows. |

Pagination is a live view. A change that leaves no duplicate or ordering
discrepancy can go undetected.

Run the local synthetic client and console tests without GitHub credentials
or a model provider.

```sh
go test -race -run 'TestInbox|TestConsoleGitHubInbox' ./internal/github ./internal/console
```

Measure decoding time and allocations for 25 synthetic rows with 256-byte
and 64 KiB descriptions. The benchmark excludes GitHub latency and model work.

```sh
go test -run '^$' -bench '^BenchmarkInboxDecodePage$' -benchmem ./internal/github
```

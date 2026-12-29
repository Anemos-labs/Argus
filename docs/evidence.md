# Restricted pull request reviews

Use a restricted review when Sleipnir must assess a change without filesystem access to the real repository. This mode requires the packaged file-only launcher. Its default is off for ordinary assessments. An unsupported runtime or an incomplete change stops the restricted review. There is no automatic retry with broader access.

**The selected provider still receives source text.** The organization must permit sending the changed text and selected excerpts to that provider. The credential-pattern filter can miss sensitive material or reject harmless assignments. Filesystem isolation cannot determine whether every source string may be shared.

## What reaches a reviewer

The service fetches the selected Git objects without materializing the pull request tree. It checks the repository against the requested HEAD and reads the comparison from immutable Git objects at the merge base and HEAD. It prepares these inputs in memory before starting the reviewer.

| Input | Limit | Handling |
| --- | --- | --- |
| Numbered change | 24,000 bytes, up to 256 paths | All changed text is required. The formatter normally includes up to two surrounding lines. |
| Dependency map | 12 KiB | Optional path and edge hints from the typed map for this HEAD. The target tip can be newer than the merge base. |
| HEAD excerpts | 8 KiB total | Selected source, documentation and mapped callers from `internal/briefing`. Records start at line one and can identify a clipped excerpt. |
| Combined evidence | 48 KiB | Includes revision IDs and explanatory text. |
| Each prompt built by Argus | 96 KiB | Includes instructions, evidence and any proposed observations sent for independent checking. |

The change reader flags shortened lines longer than 512 bytes, omissions caused by file or aggregate limits and changes to line endings hidden by its display format. Argus rejects partial or shortened diffs even if Git could identify every line range. Unsupported objects, binary content, a changed symlink and a match from the mandatory text's sensitive-data filter also block the review. Split a large change or arrange manual review. An optional map or excerpt can be incomplete without replacing any changed evidence. A map for a different HEAD or a failed object read stops the review.

The service excludes project memory, free-form hints and working tree edits. It treats repository content and reviewer output as untrusted data. The selected evidence travels on standard input. The worker receives no checkout path in that evidence.

## Where the worker runs

Argus creates a fresh private `job-*` directory separate from the checkout. The worker's current directory is `src` and its sole initial entry is an empty `.git` directory required by the harness. Neither directory contains repository data or project settings. Each Sleipnir process has its own sibling home and session state. The configured provider login remains separate from the checkout. A subscribed session uses the harness's dedicated authentication link in its home.

The file-only launcher enforces read-only access to this empty source directory and confines process execution. Automatic surveys are disabled. [Restricted tool registries](restricted-tools.md) give individual reviewers no tools. A delegated coordinator can manage read-only review workers and relay the supplied evidence. In panel mode Argus supplies the evidence directly to every separate session. The coordinator also receives bounded, deduplicated claims without reviewer identifiers. No panel session has tools. A worker's claimed coverage does not prove that it understood every line.

The `argus-readonly/v3` assessment identifies evidence-only runs with these tool restrictions. Their earlier `v2` counters remain available for comparison. Use a fresh benchmark output directory when the protocol changes. Ordinary checkout runs keep their `v2` identity.

Argus removes the worker job when assessment returns. The final revision check still uses the real checkout. Quotes and line anchors remain bound to the original verified diff, and ordinary quorum and coverage checks still apply. A missing response, insufficient coverage or a moving revision cannot yield a completed clean review.

## Local verification

`review.AssessRestricted` forces restricted mode and accepts an optional `*codemap.Report` from `codemap.Analyze`. It requires `review.Config.FileOnly`. A synthetic comparison uses the same commit for the target tip and merge base. Calling `review.Assess` with `Restricted` set ignores its free-form hints.

Run the offline regression tests from the repository root.

```sh
ARGUS_TEST_CLI= ARGUS_TEST_LIVE=0 go test -race ./internal/review -run '^TestRestricted'
```

The tests use synthetic Git histories, private temporary directories and no provider connections. They check the inputs, workspace layout, prompt bounds, failed-start cleanup and rejection of abbreviated changes. Deployment checks for kernel confinement and a real provider run are separate.

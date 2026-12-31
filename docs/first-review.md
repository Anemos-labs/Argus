# Your first review

If you have an Argus checkout, try the sample below. If you have a live console and a project already, [choose a PR](#review-a-real-pr).

## Learn the controls with sample data

From the Argus directory, use the [Go version in go.mod](../go.mod).

```sh
go run ./cmd/argus demo
```

Open the local URL shown in your terminal. The demo serves only the interface and synthetic data. It has no admin service, provider or GitHub connection. Press Ctrl+C when you're done.

Already at a sign-in screen? **Explore sample data** opens the same examples. **Exit preview** returns to sign-in or to your signed-in workspace.

### What blocks this PR?

Choose **Inspect the failed check**. The review of checkout #830 completed, but the merge check failed. Filter **Finding severity** to **High**. One finding remains. A retry could record a second order in `service.go` at line 22.

There is a second reason this PR cannot pass. **Require service tests** needs a test change in the same PR. A fix without a test would still fail this rule. [See what else can block a merge](how-reviews-work.md#decide-what-blocks-a-merge).

### Did the reviewers get anything beyond the edits?

On the same example, choose **Context from 3 other files**. The sample
includes lines from two other code files and one test. Open **5 excerpts
and search details** to see how a file can supply more than one excerpt.
[See how the counts work](briefing.md#what-did-argus-include).

### What should I test?

Choose **What should I test?** from the guide, or choose **Trace the test path** on Overview. In **Repository scan**, `pricing.go` is already selected. A test in `service_test.go` reaches the changed code through `service.go`.

Change **Search depth** to one link. The test disappears because the service sits between the two files. Try two links to bring it back. Use [local checks](local-check.md) to do this for your work before a PR exists.

Choose **Compare scans** to see an effect outside the edited file.
The sample test changed. The receipt renderer stayed the same, but the
map no longer connects the two. [Follow the missing connection](repository-scan.md#compare-scans)
to decide what to test next.

### What changed after a push?

Choose **Compare the two reviews**. In orbit-api #824, expand **Since
the previous review**. The latest push touched `service.go`. Now open
[**Lost test links**](review-workflow.md#lost-test-links). The test
used to reach `pricing.go` through that service. Check whether another
test exercises pricing before concluding that coverage dropped.

### Why is it still running?

Choose **Why is it still running?** or open **See reviewer progress** on Overview. In orbit-api #832, six reviewers have replied and two are active. Argus still has to verify their answers. The example is frozen. A live review updates while you watch.

A project with room for 128 reviewers assigns at most eight independent reviewers to one file at once. Extra lookups, verification, retries and additional passes can raise the number of provider calls. [Understand the counters](operations.md#why-is-my-review-taking-so-long).

## Connect a project

You need a [live installation](isolation.md#live-review) to review a PR. The [offline container](isolation.md#offline-install) supports administration and setup only. Keep the admin console private. Its token grants access across all connected organizations.

1. Open **Settings → Review providers** on a managed installation. [Connect ChatGPT through Sleipnir or add a Heimdallm key](provider-setup.md). **Recheck runtime** checks local files and isolation without calling a model.
2. [Register or connect a GitHub App](github-registration.md). Start with webhooks off. Install it on a repository where you can run a test review. Protect the state volume. The service stores App credentials entered through the console in a private, unencrypted file. Credentials supplied by the deployment lock these controls.
3. Choose **Projects → Add project**. Check the organization, repository and visibility. Leave the project in **Manual** mode. **Build code map** indexes the default branch without using model credits.

For another organization, use [Add organization](github-registration.md#add-another-organization) and refresh the repository list. Keep the existing App credentials.

## Review a real PR

1. Choose an open PR whose code you can send to the configured provider. Open **Run review** and select a PR from the list, or paste the PR link into **Search**.
2. Choose **Preview revision**. Check the repository, PR number, head commit and target branch and commit. If you see **Same commits**, [inspect the earlier run](review-workflow.md#deciding-whether-to-run-again) before spending credits again.
3. Check the selected provider, time limit and who will see the result. **Start review** can spend provider credits and post to GitHub. [Restricted reviews](review-trust.md#restricted-reviews) need explicit approval on each revision. They keep findings in Argus by default.
4. Approve the exact revision and choose **Start review**. Follow it in **Overview → Live activity**. You can close the tab while it runs.
5. Open the [report](review-workflow.md#reading-a-report). Check the verified files and any gaps before relying on a zero-finding result. Inspect high-severity findings and project rules. Run the relevant tests. If Argus posted discussions, [reply with a reason and resolve them](review-trust.md#replying-to-a-finding) before a fresh review.

## Choose what happens next

- **Review only when asked.** Stay in Manual mode. Private projects can [refresh the map daily](codemap.md#daily-checks) without running AI reviews.
- **Review automatically.** Eligible private projects can [check GitHub automatically](outbound-reviews.md) or receive [signed webhooks](webhooks.md). The default daily limit is four unattended starts per project in UTC. Commands also require **Allow @argus review commands** and signed comment delivery.
- **Require a merge check.** Try the [project policy preview](review-workflow.md#trying-project-settings) first. Then [configure GitHub to require Argus](review-trust.md#enforcing-a-check-on-github).
- **Stop new model work.** Use [Settings → Emergency pause](model-control.md). It applies to all organizations.

[Documentation](README.md) · [How reviews work](how-reviews-work.md) · [Back to Argus](../README.md)

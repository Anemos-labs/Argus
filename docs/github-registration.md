# Connect a GitHub organization

Keep the admin console private. Manual reviews and [automatic outbound
checks](outbound-reviews.md) need access to GitHub and the configured model
provider. Both work without a public endpoint or webhook delivery.

## Register and install

1. In a signed-in, live Argus console, open **Settings → Register App**.
   This optional shortcut appears when the console manages credentials and
   has no App yet. If your organization already has an App for Argus, skip
   registration and use **Connect GitHub**.
2. Enter the organization handle and check the owner shown. **Open GitHub**
   opens a [prefilled form](https://docs.github.com/en/apps/sharing-github-apps/registering-a-github-app-using-url-parameters)
   in a new tab. The link contains the handle, the organization's GitHub
   homepage and fixed settings. Argus sends no project list, credentials,
   console address or return URL.
3. An organization owner or authorized App manager can
   [register the App](https://docs.github.com/en/apps/creating-github-apps/registering-a-github-app/registering-a-github-app).
   Choose a unique name and verify the settings before creating it.
   Select **Only on this account**, read access to Metadata and Contents,
   and read/write access to Pull requests for publishing reviews. Select
   Checks write if you plan to publish [merge checks](review-trust.md).
   Leave webhooks, user authorization and other permissions off.
4. [Install the App](https://docs.github.com/en/apps/using-github-apps/installing-your-own-github-app)
   on selected repositories. Get owner approval if GitHub requests it.
   A [private App](https://docs.github.com/en/apps/creating-github-apps/registering-a-github-app/making-a-github-app-public-or-private)
   can only serve its owning account. Argus uses one App per deployment.
   To cover multiple organizations, use separate private deployments or
   deliberately choose an App available to other accounts and
   [approve each installation](https://docs.github.com/en/apps/using-github-apps/installing-a-github-app-from-a-third-party).

## Add another organization

1. Open **Projects → Add organization** or **Settings → GitHub App → Add organization**. Argus checks the connected App even when credentials are managed by the deployment. You can also start from **Add project**.
2. If the App appears private, check **App settings → Advanced** on GitHub. A private App can only be installed on the owning account. [Making it public](https://docs.github.com/en/apps/maintaining-github-apps/modifying-a-github-app-registration#changing-the-visibility-of-a-github-app) lets anyone install it. GitHub prevents switching it back while other accounts have it installed. Argus never changes that setting.
3. Choose **Install on GitHub**, select the second organization and choose the repositories. If approval is required, wait for the organization owner to approve the request.
4. Return to Argus, choose **Refresh repositories** and add the desired project. Existing credentials and project policies stay in place. Review settings are per project and new projects start in manual mode.

## Connect and verify

Generate a [private key](https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/managing-private-keys-for-github-apps).
Return to **Settings → Connect GitHub** with the numeric App ID and downloaded
RSA PEM. On GitHub, clear **Active** under **Webhook** and leave the URL
and secret blank. In Argus leave **Use signed webhooks** off. Argus keeps
an internal random secret and disables the handler. Protect the state
volume. The console stores the credentials in
a private, unencrypted file.

In **Projects → Add project**, select one authorized repository. Build a
code map and [preview a known PR](github-inbox.md). Starting a review sends
source evidence to the provider and can publish comments on GitHub.

For unattended private reviews, select **Check GitHub automatically**
in the project's review mode. You can close the dashboard afterward.

## Optional signed webhooks

If you operate a [separate webhook endpoint](isolation.md), you can choose
**Signed webhooks**. Subscribe to **Pull request** for PR updates. Add
**Issue comment** for review commands and **Push** for default-branch map
refreshes. Argus requests **Issues write** for optional command reactions.
Save the App credentials with a fresh random 32–512 byte webhook secret
matching GitHub. Route only HTTPS
`POST /webhook` to the webhook socket. Review [delivery controls](webhooks.md)
and [optional merge checks](review-trust.md). Change repository access or
suspend the installation [on GitHub](https://docs.github.com/en/apps/using-github-apps/reviewing-and-modifying-installed-github-apps).

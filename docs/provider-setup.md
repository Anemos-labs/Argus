# Connect review providers in Argus

Open the private Argus dashboard, sign in, and go to **Settings → Review providers**. The [managed profile](managed-upgrade.md) makes the two connections editable. Other profiles show their availability and a local recheck. A console administrator manages connections for **every organization** on this installation. Use dedicated accounts and confirm your projects may share review evidence with the selected providers.

## ChatGPT through Sleipnir

1. Open Argus with its existing private forwarding address, such as `http://127.0.0.1:7381/`. The numeric loopback address and original port must be preserved. A hostname alias, HTTPS origin or privileged port cannot receive this sign-in.
2. Select **Sign in with ChatGPT**, then **Open ChatGPT**. A new tab opens through a local handoff page. If your browser blocks messages between tabs, choose **Continue to ChatGPT** only if you just started sign-in yourself. Sign in on OpenAI with the authorized account. Keep passwords, verification codes and browser URLs out of Argus.
3. Return to Settings in the original tab. Choose **Confirm email** and type the intended account email. It stays masked. The native Sleipnir flow must verify the account and match that email before replacing the active profile.
4. Wait for **Login saved**. For a replacement, a failed account match leaves the old profile in place. Start over if you cancel, sign out or take longer than five minutes.

The [native adapter](sleipnir-login-adapter.md) uses the [Sleipnir login flow](https://github.com/Anemos-labs/Sleipnir/blob/v1.22.2/internal/chatgptauth/login.go). It opens no extra listener. A single-use redirect returns through the existing private console. The login window, account confirmation and cancel control belong to the initiating administrator session. The dashboard never receives the provider tokens, account name or stored address. A browser may briefly display the provider's redirect. Avoid copying URLs or recording the sign-in.

## Heimdallm

1. Use [Heimdallm account keys](https://staging.heimdallm.com/account?tab=keys) to obtain a dedicated inference key. The native account flow here uses an API key. Never enter an account password or a management credential.
2. Select **Add API key** and enter it in the masked field. Confirm the paid-service notice and choose **Save key**. Only this explicit submission contacts [the key endpoint](https://staging.heimdallm.com/docs/api/account). It checks the account key without inference. Argus discards the returned metadata.
3. In **Projects**, edit the intended repository and choose Heimdallm. Set the model roster and worker count. Confirm each model is appropriate for the project. Billing and availability depend on your account. Adding a key alone leaves the project selection unchanged.

## What readiness means

Local readiness verifies the packaged runtime and credential file requirements. It cannot confirm plan quota, paid credits or future model availability. **Recheck runtime** performs local checks only. Saving credentials never sends a test prompt. Automatic reviews already enabled on a project can use the new login as soon as work resumes.

Argus waits for active reviews and evaluations to finish before permitting a change. While a change is pending, Argus prevents new model work, invalidates unused PR confirmations and expires pending evaluation approvals. Code maps remain available. A failed local write can leave the replacement visible. Inspect the saved connection state and recheck the runtime before retrying. Avoid resubmitting an uncertain request until you check the dashboard.

**Disconnect** deletes the selected local file. Revoke access in the provider account separately if needed. Installed credentials are private, service-owned files with mode `0600`. They are unencrypted at rest. Restrict host access, protect the underlying storage and exclude credentials from logs, support bundles and source control.

The automated tests use synthetic issuer, key, session and profile fixtures. A successful local check or test suite cannot establish that a particular live account will complete authentication.

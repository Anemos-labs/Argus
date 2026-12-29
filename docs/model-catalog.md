# Browse Heimdallm models

On a live deployment with Heimdallm enabled, select **Heimdallm** as the project's review provider and choose **Browse models**. Search the loaded list by name or ID, optionally select **Tools listed**, then choose **Add to team**. Review the IDs before saving project settings. You can also enter IDs manually if the list is unavailable or incomplete.

Browsing sends no code, project details, API keys or user credentials to Heimdallm. It launches no model and changes no saved settings. Reviews with a saved Heimdallm team can send project context to external providers and incur charges. See the [review harness](harness.md#optional-heimdallm-roster) for model selection, data handling and budget limits.

## What the list means

Argus uses [Heimdallm's public model metadata](https://staging.heimdallm.com/docs/api/models). It includes models that declare a positive live endpoint count, the chat completions endpoint and text input and output. Argus validates the full `heimdallm/author/model` ID against the same rules used for reviews, removes duplicates and sorts by ID.

| Field | Interpretation |
| --- | --- |
| `id` | Full model ID used for selection. |
| `title` | Display name of up to 96 characters. An unsafe or missing name falls back to the provider ID. |
| `contextWindow` | Largest declared context length in tokens. Omitted if unknown. |
| `tools` | True if the declared parameter list includes `tools`, false if the list omits it. Omitted if the list is unavailable. |

Capabilities can vary by endpoint. The public listing cannot confirm your account's access, which endpoint will serve a review or whether tool calls work for that route.

## Requests and freshness

The UI requests `GET /api/models/heimdallm` only when you open the picker. Search, filtering and pagination operate locally. The server makes no startup or background requests. A refresh sends one anonymous GET to `https://api-staging.heimdallm.com/api/v1/models` with a five-second deadline. It follows neither redirects nor pagination links. Deployment egress rules must allow that host.

The server holds one shared snapshot in memory. Simultaneous requests share a refresh. `fetchedAt` records the last successful fetch in UTC and `ageSeconds` gives its age when served.

- `fresh` means the snapshot is less than five minutes old.
- `stale` means a refresh failed. Argus can show the previous snapshot until it reaches one hour of age. It waits 30 seconds after a failure before allowing another refresh.
- Without a usable snapshot, the picker reports that the catalogue is unavailable.

Argus accepts up to 8 MiB of JSON and examines up to 4,096 source rows. It skips rows larger than 128 KiB and returns at most 1,000 model IDs. The `truncated` flag warns about skipped malformed or oversized rows, row limits and additional provider pages. Search covers only the returned IDs.

## Offline verification

Run `go test -race ./internal/modelcatalog`. The tests supply synthetic HTTP responses through an in-memory transport and use no live accounts, network requests or inference.

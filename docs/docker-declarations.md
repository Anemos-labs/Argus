# Base image declaration changes

Argus compares literal `FROM` declarations in complete Dockerfile and Containerfile snapshots. The report lists these images under [Dependencies and builds](supply-chain.md). A declaration gives no assurance about image contents, provenance or availability. Argus performs no build, image pull, registry lookup or argument expansion.

## Reading the inventory

The section is `FROM`. Each row names a displayable image repository and the canonical file type. The original directory, filename variant, registry address, stage alias and raw digest stay out of the report. Empty **Before** or **After** means a declaration was absent on that side.

| Declaration change | Displayed result |
| --- | --- |
| `FROM node:20-alpine` becomes `FROM node:22-alpine` | `node` changes from `20-alpine` to `22-alpine`. |
| A SHA-256 digest changes while the explicit tag stays `3.12` | Both versions show `3.12`. The checksum change flag is set. |
| A digest changes on an image with no tag | Both versions show the fixed algorithm label `sha256`. The checksum change flag is set. |
| Only the explicit registry or port changes for the same repository | The registry change flag is set. |

The two flags compare declarations present on both sides. Adding or removing a digest on a supported tagged image also changes the checksum flag. A registry change reflects the written authority, including a transition from an implicit registry to an explicit one. Check the original diff for exact details.

## Coverage

- Names match case-insensitively, including `Dockerfile.release`, `Containerfile-ci`, `Dockerfile_test`, `api.dockerfile` and `worker.containerfile`. Documentation suffixes `.md`, `.mdx` and `.rst` are excluded.
- Supported references use short, conservative lowercase repository labels and numeric tags with up to three components. Some literal variants such as `v1.2.3-rc.1`, `22-alpine3.20` and `3.12-slim-bookworm` are supported. Digest references require a lowercase SHA-256 declaration. A literal `latest` tag is displayable only alongside a digest.
- The parser skips `scratch` and earlier stage references. It accepts literal platform selectors and optional stage aliases. Identical pins for the same repository count once, regardless of stage names or order. Other instructions, including `COPY --from`, contribute no image rows.
- An untagged image without a digest or an unsupported literal tag makes the inventory partial. Argus withholds that repository's comparison to avoid inferring a removal. Other supported changes can still appear.
- Ambiguous input on either side suppresses the file's entire comparison. Examples include dynamic references, conflicting pins for one repository, unsafe labels, heredocs, continued `FROM` lines, custom escape directives and unsupported frontends. This deliberately narrow parser accepts printable ASCII and tabs with LF or CRLF line breaks. It does not validate other instructions or determine which stages a build would execute.
- Each side is limited to 1 MiB, 8,192 bytes per physical or joined instruction line and 8,192 stages. The summary displays up to 64 distinct changes and marks an abbreviated result partial.

## Offline checks

```sh
go test -race -run '^TestDocker' ./internal/supply
go test -run '^$' -bench '^BenchmarkDockerInventory$' -benchmem ./internal/supply
```

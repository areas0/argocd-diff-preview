# argo-diff viewer

Read-only web view of the `diff.json` files that the diff preview keeps on blob storage (`padoastgargodiff/diffs/<owner>/<repo>/pr-<n>/<head sha>/<root>/diff.json`, deleted after 15 days).

```
Browser (SSO) -> Traefik -> nginx:alpine
                            ├─ /          static files (web/)
                            ├─ /blob/list a list of the diffs container, prefix and marker only
                            └─ /blob/get/ one diff.json or diff.md
```

nginx adds the read and list SAS (`ARGODIFF_READ_SAS`) to the storage requests, so the browser never sees it and the storage account needs no CORS. Only `GET` is allowed and only paths ending in `diff.json` or `diff.md`.

The page keeps no state. The route is in the URL hash (`#/` for the PR list, `#/pr/<owner>/<repo>/<n>[/<sha>]` for one PR). The theme and the expand/collapse choice are the only things stored, in `localStorage`.

Not in the blob yet, so shown as placeholders: the PR title and author, and the Opéra summary. The header uses the number, the head sha and a GitHub link built from the path.

## Files

| Path | Purpose |
|------|---------|
| `web/adapt.js` | Pure functions: blob list to PR index, `diff.json` to the render model |
| `web/app.js`, `web/style.css` | Rendering, ported from the mockup |
| `test/adapt.test.js` | `node --test viewer/test/adapt.test.js`, uses the Go golden files in `pkg/diff/testdata/json` |
| `nginx/`, `Dockerfile` | Image `padoa.azurecr.io/padoa-tools/argo-diff-viewer` |
| `chart/` | Helm chart (Deployment, Service, Ingress with SSO, VaultSecret for the SAS) |

## Build and run

```sh
docker build -t argo-diff-viewer:local viewer
docker run --rm -p 8080:8080 -e ARGODIFF_READ_SAS='sv=...&sp=rl&sig=...' argo-diff-viewer:local
```

The SAS is in Vault at `secret/staging/infra/argocd-diff-preview`, key `diffs-sas-token-ui-read`.

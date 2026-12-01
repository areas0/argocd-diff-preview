# Output formats

## Markdown

The tool creates a Markdown file at `./output/diff.md`.

![](./assets/article-banner.png)


## HTML

The tool creates an HTML file at `./output/diff.html`.

![](./assets/html-example.png)

## JSON

With `--json-output`, the tool also writes `./output/diff.json`. It holds the same changes as `diff.md`, as structured fields, so other tools can read them without parsing Markdown. The format is described by the JSON Schema in [`diff.schema.json`](./diff.schema.json); the `schema` field (`argocd-diff-preview/v1`) identifies the version.

- `totals` and each app's `kinds` match the numbers in the `diff.md` summary and per-Kind tables.
- `apps` keep the same order as `diff.md`. Each app has a stable `id` (`<name>@<sourcePath>`), a `status` (`added`, `modified` or `deleted`) and an `emptyReason` (`none`, `no-resources` or `hidden-diff`).
- With `--traverse-app-of-apps`, child apps carry `parent`: the name of the Application that rendered them. Root apps have no `parent` but a `sourcePath`. A `parent` can name an app that is not in `apps`, because unchanged apps are not listed.
- Each resource has its raw unified diff in `diff` (the content of the `diff.md` code block without the `@@ Resource ... @@` line). Resources that `diff.md` does not count (skipped by `--ignore-resources`, or without changed lines) are not listed.
- Nothing is truncated: `--max-diff-length` only applies to `diff.md`.
- `warnings` lists the apps that failed to render when `--render-errors-as-warnings` is set.

## Fully rendered manifests

The tool can optionally write the fully rendered manifests to disk via two flags:

### `--output-branch-manifests`

Writes all application manifests for each branch concatenated into a single file:

- `./output/base-branch.yaml`
- `./output/target-branch.yaml`

These files are always created when the flag is set - even if all applications rendered to empty output (the file will be empty in that case). You can pipe this output into any tool you like. For example, you could feed those files into [kube-score](https://github.com/zegl/kube-score) to check whether the score of your new branch goes up or down.

### `--output-app-manifests`

Writes each application's manifests to its own file, organised into branch-specific folders:

- `./output/base/<app-id>`
- `./output/target/<app-id>`

A file is written for every application, even if it rendered to empty output - so you can see at a glance which applications existed on each branch.
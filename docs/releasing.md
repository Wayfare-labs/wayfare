# Releasing `wayfared` and `ladder`

`.github/workflows/release.yml` builds tagged releases. Pushing a tag that
starts with `v` cross-compiles `wayfared` and `ladder` for four targets:

- `linux/amd64`
- `linux/arm64`
- `darwin/arm64`
- `windows/amd64`

The build sets `CGO_ENABLED=0` and `-trimpath`, and stamps every binary with
the code commit (`buildinfo.codeCommit`) and the commit of `data/`
(`buildinfo.dataCommit`). It writes `SHA256SUMS` covering every binary and
attaches all of them to a GitHub release using the workflow's `GITHUB_TOKEN`.
No other token is needed.

## Cutting a release

1. Make sure `main` is green and contains the data you want to ship.
2. Create and push a tag:

   ```sh
   git checkout main
   git pull
   git tag v0.1.0
   git push origin v0.1.0
   ```

3. Watch the **Release** workflow in the Actions tab. When it finishes, the
   release page has `wayfared-*`, `ladder-*` and `SHA256SUMS` attached.

The release job has `contents: write`; every other workflow keeps the default
read-only token. Actions are pinned by commit SHA.

## Verifying a download

Download the binary for your platform and `SHA256SUMS` from the release, then:

```sh
sha256sum -c --ignore-missing SHA256SUMS
```

On macOS use `shasum -a 256 -c --ignore-missing SHA256SUMS`.

Check that the binary reports the expected provenance:

```sh
./wayfared-linux-amd64 -version
```

`code_commit` must match the commit the tag points at, and `data_commit` must
match `git log -1 --format=%H <tag> -- data/`.

Verify the embedded history chain:

```sh
./wayfared-linux-amd64 -verify-store
```

Windows binaries carry the `.exe` suffix; the same `-version` and
`-verify-store` commands work there.

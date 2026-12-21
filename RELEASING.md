# Releasing pathshape

Push an annotated tag to run the [Release workflow](.github/workflows/release.yml).
A verified `vX.Y.Z-rc.N` publishes automatically as a GitHub pre-release.
A verified `vX.Y.Z` stays in draft for maintainer review and publication.
Each version component is decimal with no leading zeros.

## Prerequisites (one-time repository setup)

Configure these in `org-infra` / GitHub repository settings before the first signed tag:

1. **Repository variable `APPLE_TEAM_ID`**: ten-character Apple Developer Team ID used by `check-mac`.
2. **GitHub environment `public-release`** (deployment branches/tags: `v*`, required reviewer):
   - Apple Developer ID & notarization secrets: `APPLE_DEVELOPER_ID_P12`, `APPLE_DEVELOPER_ID_P12_PASSWORD`, `APPLE_NOTARY_KEY`, `APPLE_NOTARY_KEY_ID`, `APPLE_NOTARY_ISSUER`.
   - Azure Artifact Signing secrets: `AZURE_TENANT_ID`, `AZURE_CLIENT_ID`, `AZURE_SIGNING_ENDPOINT`, `AZURE_SIGNING_ACCOUNT`, `AZURE_SIGNING_PROFILE`.
3. **Optional PyPI publishing:**
   - Register `varveio/pathshape` (workflow `release.yml`, environment `pypi`) as a PyPI Trusted Publisher.
   - Create GitHub environment `pypi` with a required reviewer (so PyPI upload waits until you approve it after reviewing the draft GitHub release), and set repository variable `PYPI_PUBLISH=true`.

## Dry run (unsigned)

Run **Actions -> Release -> Run workflow** with a full 40-character commit SHA.
Manual runs skip `codesign`, build unsigned 6-platform archives and Python wheels, verify checksums, and upload workflow artifacts without drafting a GitHub release.

## Cut a release

1. Qualify a commit on `origin/main` that passed full CI:

   ```bash
   repo=varveio/pathshape
   tag=v0.1.0
   git fetch origin main
   release_commit=$(git rev-parse 'origin/main^{commit}')
   scripts/release/main-ci.sh "$repo" "$release_commit"
   ```

2. Create and push the annotated tag only after qualification passes (Go module proxies cache tagged versions as soon as the tag is public):

   ```bash
   git tag -a "$tag" "$release_commit" -m "pathshape $tag"
   git push origin "refs/tags/$tag"
   ```

3. Open **Actions -> Release**, inspect the run, and approve the `public-release` deployment so `codesign` signs and notarizes the Darwin binaries and Authenticode-signs the Windows binaries.
4. Wait for `check-mac`, `check-windows`, `draft`, and `verify` to succeed:
   - `check-mac` verifies strict Developer ID signature + online Apple notarization ticket on `macos-latest`.
   - `check-windows` verifies valid Authenticode signature, `CN=Varve Systems Ltd, O=Varve Systems Ltd, L=Tel Aviv, C=IL` signer subject, and RFC 3161 timestamp on `windows-latest`.
   - `verify` downloads the stored GitHub Release assets, checks `SHA256SUMS`, and verifies every GitHub Artifact Attestation (`gh attestation verify`).
5. For a final `vX.Y.Z` release, review the draft notes in **Releases** and publish it.

## Verify public downloads

```bash
(
  set -e
  download=$(mktemp -d)
  cd "$download"
  base="https://github.com/$repo/releases/download/$tag"
  for file in SHA256SUMS pathshape_{linux,darwin}_{amd64,arm64}.tar.gz pathshape_windows_{amd64,arm64}.zip; do
    curl -fLSs "$base/$file" -o "$file"
  done
  sha256sum -c SHA256SUMS
  for file in SHA256SUMS pathshape_*.tar.gz pathshape_*.zip; do
    gh attestation verify "$file" --repo "$repo" \
      --signer-workflow "$repo/.github/workflows/release.yml" \
      --source-ref "refs/tags/$tag" --source-digest "$release_commit"
  done
)
```

## Update Homebrew tap

After publishing a final `vX.Y.Z` release, update `Formula/pathshape.rb` in `varveio/homebrew-tap` with the new version and SHA-256 digests from `SHA256SUMS` (matching `varve.rb` and `swath.rb`).

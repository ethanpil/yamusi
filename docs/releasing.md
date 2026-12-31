# Release yamusi

GitHub builds a release only when you ask for it. There are no builds for each push: check and try
everything on your own computer first.

## Prepare

1. In `CHANGELOG.md`, change `## [Unreleased]` to the version and today's date, such as
   `## [0.0.1] - 2026-12-31`, and add an empty `## [Unreleased]` above it. The section becomes the
   text of the release.
1. Run `make web build test lint e2e`.
1. Try the release. This needs Linux with GNU tar, zip, and Docker:

   ```sh
   make release-check VERSION=0.0.1
   make release-files VERSION=0.0.1
   make release-image VERSION=0.0.1 PLATFORMS=linux/amd64
   ```

1. Commit, and push to the default branch.

## Publish

Do one of these:

- On GitHub, open **Actions** > **Release** > **Run workflow**, and enter the version without a `v`.
  The workflow creates the tag.
- Push a tag: `git tag v0.0.1 && git push origin v0.0.1`.

The image is public, like the repository. If people can't download it without signing in, open the package `yamusi` on your
GitHub profile, then **Package settings** > **Change visibility** > **Public**. This can't be undone.

## Repeat a failed release

Nothing is final until the last job, which creates the release. Until then:

- If GitHub or a download failed, open the run and select **Re-run failed jobs**.
- If something must be fixed, push the fix and run the workflow again. If a tag started the release,
  delete the tag first: `git push origin :refs/tags/v0.0.1 && git tag -d v0.0.1`.

The image can already be there from the failed run. The next run replaces it.

Never build a version again after its release: people already use its image. The workflow refuses.
Don't write the release on GitHub by hand either. The workflow replaces a draft for the same version,
and refuses if the release exists.

GitHub refuses to create a release if a workflow file changed on the default branch meanwhile. Run
the workflow again from the start.

## What a release contains

| What | Where |
|---|---|
| Programs for Linux (amd64, arm64, armv7), macOS (amd64, arm64), and Windows (amd64), with licenses | Release |
| Source code of TagLib and go-taglib, which their license asks for | Release |
| `SHA256SUMS` | Release |
| Docker image for linux/amd64, linux/arm64, and linux/arm/v7, with provenance | `ghcr.io/ethanpil/yamusi` |

The image gets the tags `0.0.1`, `0.0`, and `latest`. Releases come only from
the default branch, so fixes go into the next version, and not into an older one.

## After changing dependencies

- Run `make notices`. `make lint` fails if `THIRD_PARTY_NOTICES.txt` is out of date.
- After an update of go-taglib, look up which TagLib it contains. Change the version and checksum in
  `scripts/release`, and the texts in `internal/tools/notices`.
- Actions in `.github/workflows/release.yml` are named by commit, with the version beside it. Change
  both together.

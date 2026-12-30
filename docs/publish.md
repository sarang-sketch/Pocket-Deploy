# Publish PocketDeploy on GitHub

This guide is for maintainers distributing the desktop app. If you want to
put a website online, [deploy your exported site instead](deploy-site.md).

## First release

Start from a clean checkout of the candidate commit. Follow the
[contributor checks](../CONTRIBUTING.md#before-opening-a-pull-request), confirm
that the first line of [the release notes](release-notes.md) is
`# PocketDeploy vMAJOR.MINOR.PATCH` with the intended version, and record the
commit ID. A push sends committed files only.

1. Sign in to GitHub and [create an empty repository](https://github.com/new).
   Choose the owner and name. Leave the README, .gitignore and license options
   unchecked because this project includes them. Choose **Public** for an
   open-source release.
2. From the PocketDeploy repository, replace the URL below with the HTTPS URL
   GitHub shows for the new repository:

   ```sh
   git remote add origin https://github.com/YOUR-ACCOUNT/YOUR-REPOSITORY.git
   git push -u origin main
   ```

   If you already have an origin, check it with `git remote -v` and skip
   `git remote add`. If you downloaded the source ZIP, extract it first and
   run `git init -b main`, `git add .` and `git commit -m "Initial release"`
   in the folder containing `go.mod` before connecting the remote.
3. In **Actions → Release → Run workflow**, select `main`, enter a new version
   such as `v0.4.0` and run it. The workflow tests on Windows, Linux and macOS,
   runs the browser flow on Linux, builds the six archives and verifies their
   contents. It creates a **draft** in **Releases**. The repository must allow
   GitHub Actions and the release job's `contents: write` permission.
4. Open the draft. Check the target commit and release notes. Download the
   archive for your computer and `SHA256SUMS.txt`. Verify your download, open
   the sample and send a note. Choose **Publish release** when ready.

GitHub supplies the source archives separately. The project does not need a
running cloud server or custom deployment secrets. Keep local build output,
private projects, live review links and feedback out of the repository.

## Verify a download

Run the appropriate command in your downloads folder, adjusting the file
name for your architecture. Compare the result with the matching line in
`SHA256SUMS.txt`. Letter case does not matter.

```powershell
Get-FileHash .\pocketdeploy-windows-amd64.zip -Algorithm SHA256
```

```sh
shasum -a 256 pocketdeploy-macos-arm64.tar.gz
sha256sum pocketdeploy-linux-amd64.tar.gz
```

## Later releases

Update [the release notes](release-notes.md) and use the same draft workflow
with an unused version. As an alternative, pushing a tag such as `v0.4.1`
**publishes automatically** after checks pass. Use only one route per version.
If a draft already exists, edit it in Releases or delete that draft before
trying the same version again. Do not move an existing published tag.

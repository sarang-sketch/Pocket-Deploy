# PocketDeploy

**Test a static site on a real phone before you publish it.**

When someone says “the checkout button is cut off on my phone,” PocketDeploy
shows you where they tapped. Click the dimensions under their note to resize
your preview to match and see the marked spot.

One executable runs the dashboard and serves your site over local Wi-Fi.
Reviewers use their browser. No account, public URL or phone app required.
When the site is ready, export the reviewed files as a ZIP for your static host.

[Get started](#get-pocketdeploy) · [Engineering & UX guide](project.md) · [Deploy a website](docs/deploy-site.md) · [Publish PocketDeploy](docs/publish.md)

![PocketDeploy dashboard with the Weekend vote preview, phone sharing controls and feedback inbox](docs/dashboard.png)

## Get PocketDeploy

**From a release:** On GitHub, look under **Releases → Assets** for the
archive for your computer. **Code → Download ZIP** contains the source.
Choose `amd64` for Intel or AMD and `arm64` for Apple silicon or an ARM PC.

| Computer | Archive | After extracting |
| --- | --- | --- |
| Windows | `pocketdeploy-windows-<arch>.zip` | Double-click `pocketdeploy.exe` |
| macOS | `pocketdeploy-macos-<arch>.tar.gz` | Run `./pocketdeploy` in Terminal |
| Linux | `pocketdeploy-linux-<arch>.tar.gz` | Run `./pocketdeploy` in a terminal |

**From source:** With Go 1.26 or newer, run `go run .` from the repository
root. To build all six archives in `dist/`, see the [release guide](CONTRIBUTING.md#check-release-packages-locally).
Keep the terminal open while you review.

## Try your first review

The dashboard opens with [Weekend vote](internal/web/sample). Choose how to
open the reviewer view:

- **On a phone:** Connect both devices to the same trusted Wi-Fi. Choose that
  network in the dashboard, click **Start sharing** and scan the QR code.
- **On one computer:** Click **Try a review on this computer**, then
  **Open reviewer tab**. This works without Wi-Fi. It opens a separate copy
  of the preview on this computer only.

1. Before voting, choose **Send feedback**. Type “How far is the hike?”,
   choose **Mark a spot**, tap **Forest hike**, then select **Send note**.
2. Return to the dashboard. Click the dimensions under the note to match the
   reviewer's preview size and see a ring where they tapped.
3. Choose **Stop sharing** or **End local review** to retire the link.
   Click **Save** to download your notes as Markdown before clearing them,
   changing projects or quitting.

The mark records a position in the visible preview, not a screenshot.
If the reviewer scrolled or changed pages, navigate to the same spot first.
Votes stay on each device, so voting on the phone won't change the dashboard.

## Preview your own site

Use **Open project** for a self-contained HTML file, a built folder or a ZIP.
If the page needs scripts, styles or images, include them alongside
`index.html` in the folder or ZIP. For a framework project, build it first
and choose the output directory, often `dist/` or `out/`.

PocketDeploy takes a snapshot. Click the project name to enable **Single-page
app routing** for routes like `/checkout`. Reloading the preview rereads the
snapshot. Use **Open project** to pick up changes from disk.

### Check a fix without losing the note

1. Edit your site, rebuild it and open the changed output. Choose **Update
   build** to keep feedback and routing. The old review link stops working.
2. Select the original dimensions again and check your fix. Each note shows
   the build it came from. Use **Resolve** or **Reopen** to track your work.
3. **Hide resolved** filters the list. **Save** downloads all notes and their
   statuses. Save before quitting: the inbox lives in the running app.

For a different site, choose **Start fresh** to reset feedback and routing.
Try the [full walkthrough](project.md#try-the-workflow) with Weekend vote.

### Export the reviewed site

Choose **Export site → View files** to check exactly what will ship. Review
warnings, choose **Download site ZIP** and extract it. Upload the folder
containing `index.html` to a static host. The ZIP excludes notes and review
links. [Deployment guide and SPA routing](docs/deploy-site.md).

For another example, open [the standalone quote](examples/quote/PocketDeploy-Reply.html)
in PocketDeploy and try changing the photography package on your phone.

### Command line

Run these from the extracted directory. Replace `./my-site` with the folder
containing your site's `index.html`. In PowerShell, replace `./pocketdeploy`
with `.\pocketdeploy.exe`.

```sh
./pocketdeploy ./my-site                    # Preview a built folder
./pocketdeploy --no-open --port 8080        # Print the dashboard URL
./pocketdeploy check ./my-site              # Inspect files without starting a server
./pocketdeploy pack --strict -o site.zip ./my-site  # Stop on warnings; never overwrite
./pocketdeploy --spa site.zip               # Use index.html for client-side routes
```

Add `--strict` to `check` or `pack` to fail on warnings. By default, a
warning is advisory. Sharing starts only from the dashboard. Press **Ctrl+C** in the terminal
to quit. Closing the browser tab leaves PocketDeploy running.

## What works locally

- **Static sites and browser apps.** The sample works without internet.
  External fonts, APIs and sign-in still need their own services. PocketDeploy
  does not run a backend, proxy API calls or enable service workers.
- **Up to 2,000 files and 64 MiB.** The size limit applies to both the upload
  and the expanded site. Leave out source maps, hidden files and dependency
  folders such as `node_modules`.
- **Trusted networks and projects.** The dashboard stays on your computer.
  Sharing uses unencrypted HTTP on the private IPv4 address you choose.
  Anyone who can reach it and has the link can access the included site files.
  Review them first: import checks can catch common mistakes but cannot
  identify every secret or prevent a site from contacting external services.

## Troubleshooting

| Symptom | What to try |
| --- | --- |
| The phone can’t connect | Keep the computer awake. Check the selected network and allow PocketDeploy on your private network if prompted. Guest Wi-Fi may isolate devices; try a personal hotspot. |
| The page loads without styles or images | Open the whole build folder or ZIP, then check project warnings for missing files. |
| It works on the laptop but the phone can’t load data | On the phone, `localhost` means the phone itself. Point the app at an API the phone can reach. |
| Refreshing a route gives a 404 | If your app handles routes in JavaScript, enable **Single-page app routing** in project settings. |

## Contributing

If a preview behaves differently on your device, try reproducing it with
Weekend vote and include the browser, device and steps in your issue.
Keep QR codes, private URLs and project data out of public reports.

[Contributor guide](CONTRIBUTING.md) · [MIT license](LICENSE) · [Third-party notices](THIRD_PARTY_NOTICES.md)

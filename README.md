# PocketDeploy

**Test a static site on a real phone before you publish it.**

When someone says “the checkout button is cut off on my phone,” PocketDeploy
shows you where they tapped. Click the dimensions under their note to resize
your preview to match and see the marked spot.

One executable runs the dashboard and serves your site over local Wi-Fi.
Reviewers use their browser. No account, public URL or phone app required.

![PocketDeploy dashboard with the Weekend vote preview, phone sharing controls and feedback inbox](docs/dashboard.png)

## Try it with a phone

**From an archive:** Choose the package for your computer. Local release
builds put these files in `dist/`. For `<arch>`, look for `amd64` on Intel or
AMD computers and `arm64` on Apple silicon or an ARM PC.

| Computer | Archive | After extracting |
| --- | --- | --- |
| Windows | `pocketdeploy-windows-<arch>.zip` | Double-click `pocketdeploy.exe` |
| macOS | `pocketdeploy-macos-<arch>.tar.gz` | Run `./pocketdeploy` in Terminal |
| Linux | `pocketdeploy-linux-<arch>.tar.gz` | Run `./pocketdeploy` in a terminal |

**From source:** With Go 1.26 or newer, run `go run .` from the repository
root. Either way, keep the terminal open while you review.

1. The dashboard opens with [Weekend vote](internal/web/sample). Try the
   phone, tablet and desktop layouts.
2. Connect your phone and computer to the same trusted Wi-Fi. Choose the
   matching network in the dashboard, then click **Start sharing**.
3. Scan the QR code with the phone’s camera. Cast a vote, then tap
   **Send feedback**. Choose **Mark a spot**, tap the preview and describe what
   you see. Votes stay on the device; the note goes to the dashboard.
4. Click the dimensions under the note. You get the same preview width and
   height in CSS pixels, with a ring where the reviewer tapped. The mark is a
   screen position, not a screenshot. The browser, page state and scroll
   position can differ.
5. Click **Stop sharing** to retire the link. Your notes remain available
   until you clear them, replace the project or quit. Click **Save** to
   download them as Markdown before you move on.

## Preview your own site

Use **Open project** for a self-contained HTML file, a built folder or a ZIP.
If the page needs scripts, styles or images, include them alongside
`index.html` in the folder or ZIP. For a framework project, build it first
and choose the output directory, often `dist/` or `out/`.

PocketDeploy takes a snapshot. After a rebuild, open the project again to
pick up changes. Replacing a project ends the current share and clears its
feedback. Click the project name to download a ZIP of the files being
previewed or enable **Single-page app routing** for routes like `/checkout`.

For another example, open [the standalone quote](examples/quote/PocketDeploy-Reply.html)
in PocketDeploy and try changing the photography package on your phone.

### Command line

Run these from the extracted directory. In PowerShell, replace
`./pocketdeploy` with `.\pocketdeploy.exe`.

```sh
./pocketdeploy ./dist                    # Preview a built folder
./pocketdeploy --spa site.zip            # Use index.html for client-side routes
./pocketdeploy --no-open --port 8080     # Print the dashboard URL
./pocketdeploy check ./dist              # Inspect files without starting a server
./pocketdeploy pack -o site.zip ./dist   # Write a new ZIP; never overwrite one
```

Sharing starts only from the dashboard. Press **Ctrl+C** in the terminal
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

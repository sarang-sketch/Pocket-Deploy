**Check a fix against the original feedback.** Open the rebuilt site and
choose **Update build** to keep notes, marked positions and routing. Resolve
or reopen individual notes, hide completed work and save the full Markdown
report. **Start fresh** resets the review for a different project.

The dashboard now prioritizes local review when there is no suitable network.
It warns before clearing feedback if another note arrived while you were
deciding. A new automated check serves the exported site after PocketDeploy
stops, including a two-vote test from a fresh browser.

| Computer | Download |
| --- | --- |
| Windows on Intel or AMD | `pocketdeploy-windows-amd64.zip` |
| Windows on ARM | `pocketdeploy-windows-arm64.zip` |
| Mac with Apple silicon | `pocketdeploy-macos-arm64.tar.gz` |
| Intel Mac | `pocketdeploy-macos-amd64.tar.gz` |
| Linux on Intel or AMD | `pocketdeploy-linux-amd64.tar.gz` |
| Linux on ARM64 | `pocketdeploy-linux-arm64.tar.gz` |

Extract the archive and open **START-HERE.txt**. Double-click
`pocketdeploy.exe` on Windows or run `./pocketdeploy` in a terminal on
macOS and Linux. The binaries are unsigned. SHA-256 checksums are in
`SHA256SUMS.txt`.

**First review:** Choose **Try a review on this computer** or start sharing
on trusted Wi-Fi and scan the QR code. Send a note on the Weekend vote
sample, then click its dimensions on the dashboard. Save feedback as
Markdown before quitting.

**Ready to publish your site?** Open your built folder, check **Export site**
and download the site ZIP for your static host. Only the website files are
included. Backend services and authentication still need their own hosting.

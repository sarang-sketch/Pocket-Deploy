"""Build local archives for all supported platforms. No upload or Git operations."""

import hashlib
import os
from pathlib import Path
import re
import subprocess
import sys
import tarfile
import tempfile
import zipfile

ROOT = Path(__file__).resolve().parents[1]
OUT = ROOT / "dist"
NOTICES = [ROOT / "LICENSE", ROOT / "THIRD_PARTY_NOTICES.md", ROOT / "internal/web/static/DM-Sans-OFL.txt"]
BUNDLED_EXAMPLES = ("fullstack-board", "offline-checklist", "review")
SKIP_EXAMPLE_PARTS = {".pocketdeploy-data", "__pycache__"}


def example_files():
    """Return deterministic (source_path, archive_rel_path) pairs for bundled examples."""
    items = []
    for name in BUNDLED_EXAMPLES:
        base = ROOT / "examples" / name
        if not base.is_dir():
            raise SystemExit(f"Missing example directory: {base}")
        for path in sorted(base.rglob("*")):
            if not path.is_file():
                continue
            rel = path.relative_to(ROOT)
            if any(part in SKIP_EXAMPLE_PARTS for part in rel.parts) or path.suffix == ".pyc":
                continue
            items.append((path, rel.as_posix()))
    return items


def first_run(version, windows, staging):
    launch = (
        "Double-click pocketdeploy.exe."
        if windows else "Open a terminal in this folder and run ./pocketdeploy"
    )
    cmd = ".\\pocketdeploy.exe" if windows else "./pocketdeploy"
    guide = staging / "START-HERE.txt"
    guide.write_text(
        f"""PocketDeploy {version}

{launch}
Keep the terminal open. If the dashboard doesn't open automatically,
copy the Dashboard address from the terminal into your browser.

Try the Weekend vote sample, or choose Open project for your own site.
Use a trusted, built static site in the browser importer.

Try a saved review on this computer (no phone or Python needed):
1. In a fresh Weekend vote session, choose Feedback > Open, select
   examples/review/weekend-vote.pocketreview and choose Restore review.
2. Click the dimensions under the note to see the mark on Forest hike.
3. Choose Open project > HTML or ZIP file, select
   examples/review/weekend-vote-v2.zip and choose Update build.
4. Choose Recheck this page, then Compare. Only Build 2 should say
   "4 km waterfall trail". Choose Resolve after checking the change.

Track B full-stack quickstart (included in this archive):
- Prerequisite: Python 3.10+ on PATH (`python --version` or `python3 --version`).
  If Python is missing, run `{cmd} manifest check examples/fullstack-board`
  to inspect runtime status and install Python 3.10+ before starting.
- Launch from a terminal inside this extracted folder:
  {cmd} run examples/fullstack-board

Open the reviewer view:
- On a phone: Connect both devices to the same trusted Wi-Fi network.
  Choose Start sharing and scan the QR code with your phone's camera.
  Anyone on that network with the link can view the site over plain HTTP.
- On this computer only: Choose Try a review on this computer, then
  Open reviewer tab. No Wi-Fi needed.

In Weekend vote, before voting, choose Send feedback. Type a note,
choose Mark a spot, tap Forest hike, optionally add route/category/steps,
then choose Send note.
Return to the dashboard and click the dimensions under your note to see
the mark. Choose Stop sharing or End local review to retire the link.

To check a fix, edit and rebuild your site, then open the changed output.
Choose Update build to keep your feedback and routing, compare Build 1 vs
Build 2 side by side, and choose Resolve or Reopen. Save downloads a
Markdown report; Packet exports a portable .pocketreview file.
Start fresh resets the review for a different project.

More CLI workflows (all bundled examples work inside this extracted folder):
- Offline single-file HTML (persistent checklist example):
  {cmd} bundle-html --strict --portable-data -o checklist.html examples/offline-checklist
- Merge portable data backups:
  {cmd} data merge --local a.json --incoming b.json -o merged.json
- Validate full-stack manifest:
  {cmd} manifest check examples/fullstack-board
- Multi-project workspace:
  {cmd} ./site-a ./site-b ./site-c ./site-d
- MCP server for AI agents:
  {cmd} mcp

To publish your static site:
1. Choose Export site, check View files and inspect offline compatibility.
2. Choose Download site ZIP and extract it into an empty folder.
3. Upload the folder containing index.html to a static host. If you use
   single-page app routing, configure the host to serve index.html for
   app routes. PocketDeploy and your review notes stay on this computer.

Save notes or a .pocketreview packet before changing projects or quitting.
Press Ctrl+C in the terminal to quit (this also stops any supervised
backend and retires active QR links). Closing the browser tab alone
doesn't stop PocketDeploy.
""",
        encoding="utf-8",
        newline="\r\n" if windows else "\n",
    )
    return guide


def package(version, system, arch, staging):
    name = f"pocketdeploy-{'macos' if system == 'darwin' else system}-{arch}"
    windows = system == "windows"
    binary = staging / ("pocketdeploy.exe" if windows else "pocketdeploy")
    print(f"Building {name}", flush=True)
    subprocess.run(
        [
            "go", "build", "-mod=readonly", "-trimpath", "-buildvcs=false",
            "-ldflags", f"-s -w -X main.version={version}", "-o", binary, ".",
        ],
        cwd=ROOT,
        env={**os.environ, "CGO_ENABLED": "0", "GOOS": system, "GOARCH": arch},
        check=True,
    )

    top_files = [binary, first_run(version, windows, staging), *NOTICES]
    entries = [(path, path.name) for path in top_files] + example_files()
    if windows:
        archive = staging / (name + ".zip")
        with zipfile.ZipFile(archive, "w", zipfile.ZIP_DEFLATED) as z:
            for path, arcname in entries:
                z.write(path, arcname)
    else:
        archive = staging / (name + ".tar.gz")
        with tarfile.open(archive, "w:gz") as tar:
            for path, arcname in entries:
                info = tar.gettarinfo(str(path), arcname=arcname)
                # A tarball built on Windows must still be executable on Unix.
                info.mode = 0o755 if path == binary else 0o644
                info.uid = info.gid = 0
                info.uname = info.gname = ""
                with path.open("rb") as source:
                    tar.addfile(info, source)
    return archive


def main(version):
    for path in NOTICES:
        if not path.is_file():
            raise SystemExit(f"Missing {path.name}")
    OUT.mkdir(exist_ok=True)
    with tempfile.TemporaryDirectory(dir=OUT) as work:
        staging = Path(work)
        archives = [
            package(version, system, arch, staging)
            for system in ("windows", "darwin", "linux")
            for arch in ("amd64", "arm64")
        ]
        checksums = staging / "SHA256SUMS.txt"
        with checksums.open("w", encoding="ascii", newline="\n") as out:
            for archive in archives:
                digest = hashlib.sha256(archive.read_bytes()).hexdigest()
                out.write(f"{digest}  {archive.name}\n")
        for path in [*archives, checksums]:
            path.replace(OUT / path.name)
    print(f"Ready: {OUT}")


if __name__ == "__main__":
    if len(sys.argv) != 2 or not re.fullmatch(r"v[0-9]+\.[0-9]+\.[0-9]+", sys.argv[1]):
        raise SystemExit("Usage: python scripts/release.py vMAJOR.MINOR.PATCH")
    main(sys.argv[1])

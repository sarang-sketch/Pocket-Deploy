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


def first_run(version, windows, staging):
    launch = (
        "Double-click pocketdeploy.exe."
        if windows else "Open a terminal in this folder and run ./pocketdeploy"
    )
    guide = staging / "START-HERE.txt"
    guide.write_text(
        f"""PocketDeploy {version}

{launch}
Keep the terminal open. If the dashboard doesn't open automatically,
copy the Dashboard address from the terminal into your browser.

Try the Weekend vote sample, or choose Open project for your own site.
Use a trusted, built static site. PocketDeploy doesn't run backend code.

Open the reviewer view:
- On a phone: Connect both devices to the same trusted Wi-Fi network.
  Choose Start sharing and scan the QR code with your phone's camera.
  Anyone on that network with the link can view the site over plain HTTP.
- On this computer only: Choose Try a review on this computer, then
  Open reviewer tab. No Wi-Fi needed.

In Weekend vote, before voting, choose Send feedback. Type a note,
choose Mark a spot, tap Forest hike, then choose Send note.
Return to the dashboard and click the dimensions under your note to see
the mark. Choose Stop sharing or End local review to retire the link.

To check a fix, edit and rebuild your site, then open the changed output.
Choose Update build to keep your feedback and routing. Recheck the original
mark, then choose Resolve or Reopen. Save downloads a Markdown report of all
notes. Start fresh resets the review for a different project.

To publish your site:
1. Choose Export site, check View files and review any warnings.
2. Choose Download site ZIP and extract it into an empty folder.
3. Upload the folder containing index.html to a static host. If you use
   single-page app routing, configure the host to serve index.html for
   app routes. PocketDeploy and your review notes stay on this computer.

Save any notes you need before changing projects or quitting.
Press Ctrl+C in the terminal to quit. Closing the browser tab alone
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

    files = [binary, first_run(version, windows, staging), *NOTICES]
    if windows:
        archive = staging / (name + ".zip")
        with zipfile.ZipFile(archive, "w", zipfile.ZIP_DEFLATED) as z:
            for path in files:
                z.write(path, path.name)
    else:
        archive = staging / (name + ".tar.gz")
        with tarfile.open(archive, "w:gz") as tar:
            for path in files:
                info = tar.gettarinfo(str(path), arcname=path.name)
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

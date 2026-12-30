"""Prepare just the public browser review files in an empty directory."""
from pathlib import Path
import shutil
import sys
import zipfile

ROOT = Path(__file__).resolve().parents[1]


def build(target):
    if target.exists() and any(target.iterdir()):
        raise SystemExit("Choose an empty output directory.")
    target.mkdir(parents=True, exist_ok=True)
    for name in ("index.html", "app.css", "app.js", "llms.txt"):
        shutil.copyfile(ROOT / "web" / name, target / name)
    for name in ("logo.svg", "dm-sans.woff2", "DM-Sans-OFL.txt"):
        shutil.copyfile(ROOT / "internal/web/static" / name, target / name)
    for name in ("LICENSE", "THIRD_PARTY_NOTICES.md"):
        shutil.copyfile(ROOT / name, target / name)
    sample = ROOT / "internal/web/sample"
    (target / ".nojekyll").touch()
    (target / "before").mkdir()
    (target / "after").mkdir()
    with zipfile.ZipFile(ROOT / "examples/review/weekend-vote-v2.zip") as archive:
        for name in ("index.html", "vote.js", "vote.css", "weekend.svg",
                     "picnic.svg", "hike.svg", "beach.svg"):
            shutil.copyfile(sample / name, target / "before" / name)
            (target / "after" / name).write_bytes(archive.read(name))


if __name__ == "__main__":
    if len(sys.argv) != 2:
        raise SystemExit("Usage: python scripts/build_web.py EMPTY_DIRECTORY")
    build(Path(sys.argv[1]))

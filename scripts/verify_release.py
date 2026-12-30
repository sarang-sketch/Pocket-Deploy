"""Check all release downloads and run the native build from its extracted archive."""

import hashlib
import json
import os
from pathlib import Path
import platform
import subprocess
import sys
import tarfile
import tempfile
import zipfile

from release import BUNDLED_EXAMPLES, NOTICES, OUT, ROOT, example_files


def require(condition, message):
    if not condition:
        raise SystemExit(message)


def expected_map(binary):
    ex = {arcname: src.read_bytes() for src, arcname in example_files()}
    top = {binary, "START-HERE.txt", *(p.name for p in NOTICES)}
    return top, ex


def contents(path, binary):
    top, ex = expected_map(binary)
    expected = top | set(ex.keys())
    if path.suffix == ".zip":
        with zipfile.ZipFile(path) as archive:
            require(sorted(archive.namelist()) == sorted(expected), f"Unexpected files: {path}")
            return {name: archive.read(name) for name in expected}
    with tarfile.open(path, "r:gz") as archive:
        require(sorted(archive.getnames()) == sorted(expected), f"Unexpected files: {path}")
        require(all(item.isfile() for item in archive), f"Non-file entry: {path}")
        require(archive.getmember(binary).mode == 0o755, f"Not executable: {path}")
        for arcname in ex:
            require(archive.getmember(arcname).mode == 0o644, f"Bad example permissions: {arcname} in {path}")
        return {name: archive.extractfile(name).read() for name in expected}


def check_platform(data, system, arch):
    arm = arch == "arm64"
    if system == "windows":
        offset = int.from_bytes(data[60:64], "little")
        return (data[:2] == b"MZ" and data[offset:offset+4] == b"PE\0\0"
                and int.from_bytes(data[offset+4:offset+6], "little") == (0xaa64 if arm else 0x8664))
    if system == "linux":
        return (data[:5] == b"\x7fELF\x02"
                and int.from_bytes(data[18:20], "little") == (183 if arm else 62))
    return (data[:4] == bytes.fromhex("cffaedfe")
            and int.from_bytes(data[4:8], "little") == (0x100000c if arm else 0x1000007))


def smoke_test(archive_path, binary, version):
    with tempfile.TemporaryDirectory() as work:
        work_path = Path(work)
        if archive_path.suffix == ".zip":
            with zipfile.ZipFile(archive_path) as archive:
                archive.extractall(work_path)
        else:
            with tarfile.open(archive_path, "r:gz") as archive:
                archive.extractall(work_path)
        exe = work_path / binary
        exe.chmod(0o755)

        def run(*args, env=None):
            return subprocess.check_output([str(exe), *args], cwd=work_path, text=True, timeout=30, env=env)

        require(run("--version").strip() == f"PocketDeploy {version}", "Wrong executable version")

        # Exercise the extracted examples purely from work_path (no repo checkout involved).
        man_out = run("manifest", "check", "--json", "examples/fullstack-board")
        man_json = json.loads(man_out)
        require(man_json.get("valid") is True, f"Bundled FieldBoard manifest invalid: {man_out}")

        # Simulate missing Python interpreter on PATH to verify clear recovery reporting.
        clean_env = {k: v for k, v in os.environ.items() if k.upper() != "PATH"}
        clean_env["PATH"] = str(work_path)
        no_py_out = run("manifest", "check", "--json", "examples/fullstack-board", env=clean_env)
        no_py_json = json.loads(no_py_out)
        require(no_py_json.get("runtime", {}).get("available") is False,
                f"Expected runtime.available=false without Python on PATH: {no_py_out}")
        require(any("python" in str(i.get("field", "")).lower() or "runtime" in str(i.get("field", "")).lower()
                    for i in no_py_json.get("issues", [])),
                f"Expected runtime remediation issue without Python: {no_py_out}")

        # Exercise bundled offline checklist example from extracted directory.
        run("bundle-html", "--strict", "--portable-data", "-o", "checklist.html", "examples/offline-checklist")
        require((work_path / "checklist.html").stat().st_size > 0, "Bundled offline-checklist export empty")

        # Verify sample ZIP packaging matches repository sample byte-for-byte.
        site = ROOT / "internal" / "web" / "sample"
        run("pack", "--strict", "-o", "site.zip", str(site))
        run("check", "--strict", "site.zip")
        packet = "examples/review/weekend-vote.pocketreview"
        review = json.loads(run("review", "verify", "--json", "--packet", packet, "site.zip"))
        require(review.get("matched") and review.get("openNotes") == 1,
                "Demo packet must reopen on Weekend vote with one open note")
        revised = "examples/review/weekend-vote-v2.zip"
        run("check", "--strict", revised)
        with zipfile.ZipFile(work_path / "site.zip") as archive:
            expected = {p.relative_to(site).as_posix(): p.read_bytes()
                        for p in site.rglob("*") if p.is_file()}
            require({n: archive.read(n) for n in archive.namelist()} == expected,
                    "Sample site changed during export")
        with zipfile.ZipFile(work_path / revised) as archive:
            require(b"Follow the waterfall trail" in expected["index.html"], "Demo text no longer present")
            expected["index.html"] = expected["index.html"].replace(
                b"Follow the waterfall trail", b"4 km waterfall trail")
            require({n: archive.read(n) for n in archive.namelist()} == expected,
                    "Demo update must only change the hiking distance")


def main(version, directory=OUT):
    machine = platform.machine().lower()
    arch = {"x86_64": "amd64", "amd64": "amd64", "arm64": "arm64", "aarch64": "arm64"}.get(machine)
    system = {"Darwin": "macos", "Linux": "linux", "Windows": "windows"}.get(platform.system())
    require(arch and system, "Run on a supported platform to test its executable")
    manifest = (directory / "SHA256SUMS.txt").read_text(encoding="ascii").splitlines()
    require(len(manifest) == 6, "Expected six checksums")
    for target in ("windows", "macos", "linux"):
        binary = "pocketdeploy.exe" if target == "windows" else "pocketdeploy"
        extension = "zip" if target == "windows" else "tar.gz"
        for cpu in ("amd64", "arm64"):
            path = directory / f"pocketdeploy-{target}-{cpu}.{extension}"
            digest = hashlib.sha256(path.read_bytes()).hexdigest()
            require(f"{digest}  {path.name}" in manifest, f"Checksum mismatch: {path}")
            files = contents(path, binary)
            for notice in NOTICES:
                require(files[notice.name] == notice.read_bytes(), f"Incorrect {notice.name}: {path}")
            _, ex = expected_map(binary)
            for arcname, raw in ex.items():
                require(files[arcname] == raw, f"Incorrect {arcname}: {path}")
            guide = files["START-HERE.txt"].decode("utf-8")
            require(guide.splitlines()[0] == f"PocketDeploy {version}", f"Wrong guide: {path}")
            require("Python 3.10+" in guide and all(f"examples/{name}" in guide for name in BUNDLED_EXAMPLES),
                    f"Guide missing prerequisite or bundled examples: {path}")
            require(check_platform(files[binary], target, cpu), f"Wrong platform: {path}")
            if (target, cpu) == (system, arch):
                smoke_test(path, binary, version)
                print(f"Native version, examples, pack, check, bundle-html and site contents passed: {target}-{cpu}")
            print(f"Verified {path.name}")


if __name__ == "__main__":
    if len(sys.argv) not in (2, 3):
        raise SystemExit("Usage: python scripts/verify_release.py vMAJOR.MINOR.PATCH [DIRECTORY]")
    main(sys.argv[1], Path(sys.argv[2]).resolve() if len(sys.argv) == 3 else OUT)

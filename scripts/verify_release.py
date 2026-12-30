"""Check all release downloads and run the native build from its archive."""

import hashlib
from pathlib import Path
import platform
import subprocess
import sys
import tarfile
import tempfile
import zipfile

from release import NOTICES, OUT, ROOT


def require(condition, message):
    if not condition:
        raise SystemExit(message)


def contents(path, binary):
    expected = {binary, "START-HERE.txt", *(p.name for p in NOTICES)}
    if path.suffix == ".zip":
        with zipfile.ZipFile(path) as archive:
            require(sorted(archive.namelist()) == sorted(expected), f"Unexpected files: {path}")
            return {name: archive.read(name) for name in expected}
    with tarfile.open(path, "r:gz") as archive:
        require(sorted(archive.getnames()) == sorted(expected), f"Unexpected files: {path}")
        require(all(item.isfile() for item in archive), f"Non-file entry: {path}")
        require(archive.getmember(binary).mode == 0o755, f"Not executable: {path}")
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


def smoke_test(binary, data, version):
    with tempfile.TemporaryDirectory() as work:
        exe = Path(work) / binary
        exe.write_bytes(data)
        exe.chmod(0o755)

        def run(*args):
            return subprocess.check_output([str(exe), *args], cwd=work, text=True, timeout=30)

        require(run("--version").strip() == f"PocketDeploy {version}", "Wrong executable version")
        site = ROOT / "internal" / "web" / "sample"
        run("pack", "--strict", "-o", "site.zip", str(site))
        run("check", "--strict", "site.zip")
        with zipfile.ZipFile(Path(work) / "site.zip") as archive:
            expected = {p.relative_to(site).as_posix(): p.read_bytes()
                        for p in site.rglob("*") if p.is_file()}
            require({n: archive.read(n) for n in archive.namelist()} == expected,
                    "Sample site changed during export")


def main(version):
    machine = platform.machine().lower()
    arch = {"x86_64": "amd64", "amd64": "amd64", "arm64": "arm64", "aarch64": "arm64"}.get(machine)
    system = {"Darwin": "macos", "Linux": "linux", "Windows": "windows"}.get(platform.system())
    require(arch and system, "Run on a supported platform to test its executable")
    manifest = (OUT / "SHA256SUMS.txt").read_text(encoding="ascii").splitlines()
    require(len(manifest) == 6, "Expected six checksums")
    for target in ("windows", "macos", "linux"):
        binary = "pocketdeploy.exe" if target == "windows" else "pocketdeploy"
        extension = "zip" if target == "windows" else "tar.gz"
        for cpu in ("amd64", "arm64"):
            path = OUT / f"pocketdeploy-{target}-{cpu}.{extension}"
            digest = hashlib.sha256(path.read_bytes()).hexdigest()
            require(f"{digest}  {path.name}" in manifest, f"Checksum mismatch: {path}")
            files = contents(path, binary)
            for notice in NOTICES:
                require(files[notice.name] == notice.read_bytes(), f"Incorrect {notice.name}: {path}")
            guide = files["START-HERE.txt"].decode("utf-8")
            require(guide.splitlines()[0] == f"PocketDeploy {version}", f"Wrong guide: {path}")
            require(check_platform(files[binary], target, cpu), f"Wrong platform: {path}")
            if (target, cpu) == (system, arch):
                smoke_test(binary, files[binary], version)
                print(f"Native version, pack, check and site contents passed: {target}-{cpu}")
            print(f"Verified {path.name}")


if __name__ == "__main__":
    if len(sys.argv) != 2:
        raise SystemExit("Usage: python scripts/verify_release.py vMAJOR.MINOR.PATCH")
    main(sys.argv[1])

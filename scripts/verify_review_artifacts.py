"""Check downloaded CI artifacts using only the synthetic Weekend vote review."""

import json
from pathlib import Path
import sys


def verify(downloads):
    sample = Path(__file__).resolve().parents[1] / "examples/review/weekend-vote.pocketreview"
    packet = sample.read_bytes()
    note = json.loads(packet)["notes"][0]["message"].encode()
    for case in ("absent", "default", "shared", "mismatch", "invalid"):
        folder = downloads / f"weekend-{case}"
        files = {p.name: p.read_bytes() for p in folder.iterdir() if p.is_file()}
        expected = {"check-report.json"}
        if case != "absent":
            expected.add("verify-report.json")
        shared = {"review.pocketreview", "review-report.md"} if case == "shared" else set()
        if {p.name for p in folder.iterdir()} != expected | shared:
            raise SystemExit(f"{case}: unexpected artifact contents")
        if {name for name, data in files.items() if note in data} != shared:
            raise SystemExit(f"{case}: reviewer text missing or included without permission")
        if case == "shared" and files["review.pocketreview"] != packet:
            raise SystemExit("Uploaded packet differs from the verified sample")
        if case != "absent":
            report = json.loads(files["verify-report.json"])
            if case == "invalid":
                if not report.get("error"):
                    raise SystemExit("Expected a packet error")
            elif report.get("matched") != (case != "mismatch"):
                raise SystemExit(f"{case}: unexpected verification result")
        print(f"Verified {folder.name}")


if __name__ == "__main__":
    verify(Path(sys.argv[1]))

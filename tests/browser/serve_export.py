"""Serve the browser test's exported site independently of PocketDeploy."""

from functools import partial
from http.server import SimpleHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
import sys
from zipfile import ZipFile


def main(archive: Path):
    source = archive.parent / "revised"
    output = archive.parent / "published"
    expected = {p.relative_to(source).as_posix(): p.read_bytes()
                for p in source.rglob("*") if p.is_file()}
    with ZipFile(archive) as site:
        if sorted(site.namelist()) != sorted(expected):
            raise ValueError("Site ZIP has missing, duplicate or unexpected files")
        for name, data in expected.items():
            if site.read(name) != data:
                raise ValueError(f"Export changed {name}")
        site.extractall(output)

    handler = partial(SimpleHTTPRequestHandler, directory=str(output))
    with ThreadingHTTPServer(("127.0.0.1", 0), handler) as server:
        print(f"Static: http://127.0.0.1:{server.server_port}/", flush=True)
        server.serve_forever()


if __name__ == "__main__":
    main(Path(sys.argv[1]))

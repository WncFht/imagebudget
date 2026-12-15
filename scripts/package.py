"""Package four prebuilt binaries without host paths, usernames or timestamps."""

import gzip
import hashlib
import io
import subprocess
import sys
import tarfile
from pathlib import Path


def add(archive, name, data, mode=0o644):
    info = tarfile.TarInfo(name)
    info.mode = mode
    info.size = len(data)
    archive.addfile(info, io.BytesIO(data))


def main(version):
    folder = Path("dist", version)
    files = (
        subprocess.check_output(
            [
                "git",
                "ls-files",
                "-z",
                "--",
                "docs",
                "examples",
                "bench",
                "*.md",
                "LICENSE",
                "THIRD_PARTY_NOTICES.txt",
            ]
        )
        .decode()
        .split("\0")
    )
    docs = sorted(f for f in files if f and not f.startswith(".github/"))
    checksums = []
    for os_name in ("darwin", "linux"):
        for arch in ("amd64", "arm64"):
            platform = f"{os_name}-{arch}"
            name = f"imagebudget-{version}-{platform}"
            out = folder / f"{name}.tar.gz"
            with (
                out.open("wb") as raw,
                gzip.GzipFile(filename="", fileobj=raw, mode="wb", mtime=0) as gz,
                tarfile.open(fileobj=gz, mode="w") as archive,
            ):
                exe = folder / f"imagebudget-{platform}"
                add(archive, f"{name}/imagebudget", exe.read_bytes(), 0o755)
                for f in docs:
                    add(archive, f"{name}/{f}", Path(f).read_bytes())
            sha = hashlib.sha256(out.read_bytes()).hexdigest()
            checksums.append(f"{sha}  {out.name}\n")
    (folder / "SHA256SUMS.txt").write_text("".join(checksums))


if __name__ == "__main__":
    main(sys.argv[1])

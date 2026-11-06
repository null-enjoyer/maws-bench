#!/usr/bin/env python3
"""Build the benchmark executable with local library source provenance."""

import argparse
import base64
import hashlib
import json
import os
from pathlib import Path
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parent.parent
LIBRARY = "github.com/null-enjoyer/maws"
STAMP_FLAG = "-X=github.com/null-enjoyer/maws-bench/internal/report.SourceStamp="


def output(*args, cwd=ROOT):
    return subprocess.check_output(args, cwd=cwd, text=True).strip()


def source_snapshot(directory):
    revision = output("git", "rev-parse", "HEAD", cwd=directory)
    dirty = bool(output("git", "status", "--porcelain", "--untracked-files=all", cwd=directory))
    names = output("git", "ls-files", "-z", "--cached", "--others", "--exclude-standard", cwd=directory)
    digest = hashlib.sha256()
    for name in sorted(set(names.split("\0"))):
        path = directory / name
        if not name or not path.is_file():
            continue
        data = path.read_bytes()
        digest.update(name.encode() + b"\0" + str(len(data)).encode() + b"\0" + data)
    return {"revision": revision, "dirty": dirty, "sha256": digest.hexdigest()}


def build(destination):
    module = json.loads(output("go", "list", "-m", "-json", LIBRARY))
    sources = {}
    directory = None
    replacement = module.get("Replace", {})
    if module.get("Main") or (replacement and not replacement.get("Version")):
        directory = Path(module["Dir"])
        sources[LIBRARY] = source_snapshot(directory)
    stamp = base64.b64encode(json.dumps(sources, sort_keys=True, separators=(",", ":")).encode()).decode()
    destination = destination.resolve()
    destination.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix=".bench-build-", dir=destination.parent) as temp:
        binary = Path(temp) / "bench"
        subprocess.run(["go", "build", "-ldflags", STAMP_FLAG + stamp, "-o", str(binary), "."], cwd=ROOT, check=True)
        if directory and source_snapshot(directory) != sources[LIBRARY]:
            raise RuntimeError("local maws source changed during build; retry on a stable checkout")
        os.replace(binary, destination)
    print(f"built {destination}")
    if sources:
        print(json.dumps({"local_sources": sources}, sort_keys=True))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output", type=Path, default=ROOT / "bench")
    args = parser.parse_args()
    build(args.output)


if __name__ == "__main__":
    main()

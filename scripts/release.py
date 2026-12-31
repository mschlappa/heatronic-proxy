"""Build Linux and macOS archives from a fixed file list, with no host metadata."""
import gzip
import hashlib
import io
import os
from pathlib import Path
import re
import subprocess
import sys
import tarfile
import tempfile

ROOT = Path(__file__).resolve().parents[1]
OUT = ROOT / "dist"
# Archive suffix -> GOOS, GOARCH, optional GOARM.
TARGETS = {
    "linux-armv6": ("linux", "arm", "6"),
    "linux-armv7": ("linux", "arm", "7"),
    "linux-arm64": ("linux", "arm64", ""),
    "linux-amd64": ("linux", "amd64", ""),
    "macos-arm64": ("darwin", "arm64", ""),
    "macos-amd64": ("darwin", "amd64", ""),
}
FILES = ["LICENSE", "THIRD-PARTY-NOTICES.txt", "SECURITY.md", "README.md", "README.en.md",
         "docs/installation.md", "docs/installation.en.md", "docs/wws.md", "docs/wws.en.md",
         "examples/read.py", "examples/wws.py", "deploy/heatronic-proxy.service"]


def archive(path, binary, go_license, version):
    files = {name: (ROOT / name).read_bytes() for name in FILES}
    # The source tree is not part of a binary download.
    link = ("https://github.com/mschlappa/heatronic-proxy/blob/" + version + "/docs/development.md").encode()
    for name in ("README.md", "README.en.md", "docs/wws.md", "docs/wws.en.md"):
        files[name] = re.sub(rb"\]\((?:docs/)?development\.md", b"](" + link, files[name])
    files["GO-LICENSE"] = go_license
    files["heatronic-proxy"] = binary
    with path.open("wb") as raw, gzip.GzipFile(filename="", mode="wb", fileobj=raw, mtime=0) as gz:
        with tarfile.open(fileobj=gz, mode="w") as tar:
            for name, data in files.items():
                entry = tarfile.TarInfo("heatronic-proxy/" + name)
                entry.mode = 0o755 if name == "heatronic-proxy" else 0o644
                entry.size = len(data)
                tar.addfile(entry, io.BytesIO(data))


def main(version):
    os.chdir(ROOT)
    OUT.mkdir(exist_ok=True)
    goroot = subprocess.check_output(["go", "env", "GOROOT"], text=True).strip()
    go_license = (Path(goroot) / "LICENSE").read_bytes()
    checksums = []
    with tempfile.TemporaryDirectory() as work:
        binary = Path(work) / "heatronic-proxy"
        for target, (system, arch, arm) in TARGETS.items():
            env = dict(os.environ, GOOS=system, GOARCH=arch, CGO_ENABLED="0",
                       GOFLAGS="", GOAMD64="v1", GOARM64="v8.0", GOWORK="off")
            if arm:
                env["GOARM"] = arm
            subprocess.run(["go", "build", "-buildvcs=false", "-trimpath",
                            "-ldflags", "-s -w -X main.version=" + version,
                            "-o", str(binary), "./cmd/heatronic-proxy"], env=env, check=True)
            out = OUT / ("heatronic-proxy-" + target + ".tar.gz")
            archive(out, binary.read_bytes(), go_license, version)
            checksums.append(hashlib.sha256(out.read_bytes()).hexdigest() + "  " + out.name)
    (OUT / "SHA256SUMS").write_text("\n".join(checksums) + "\n")
    print("\n".join(checksums))


if __name__ == "__main__":
    if len(sys.argv) != 2 or not re.fullmatch(r"v\d+\.\d+\.\d+", sys.argv[1]):
        raise SystemExit("Usage: python3 scripts/release.py vX.Y.Z")
    main(sys.argv[1])

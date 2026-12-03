#!/usr/bin/env python3
"""Build and verify Launchpad distribution assets; does not tag, upload or publish."""
import argparse
import gzip
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import stat
import subprocess
import sys
import tarfile
import tempfile
import zipfile
import zlib

TARGETS = (("linux", "amd64"), ("linux", "arm64"), ("darwin", "amd64"),
           ("darwin", "arm64"), ("windows", "amd64"))
GO_PIN = "1.27.4"
MODULE = "github.com/kkjorsvik/launchpad/platform/version"
VERSION_RE = re.compile(r"v(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\Z")
REVISION_RE = re.compile(r"[0-9a-f]{40}\Z")
ROOT = Path(__file__).resolve().parents[2]


def run(*args, **kwargs):
    return subprocess.run(args, check=True, **kwargs)


def capture(*args, **kwargs):
    return run(*args, stdout=subprocess.PIPE, text=True, **kwargs).stdout.strip()


def digest(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def validate_version(version):
    if not VERSION_RE.fullmatch(version):
        raise ValueError("version must be a stable vMAJOR.MINOR.PATCH tag")


def go_environment(os_name=None, arch=None):
    env = dict(os.environ)
    env.update(GOENV="off", GOFLAGS="", GOWORK="off", GOTOOLCHAIN="local",
               CGO_ENABLED="0", GOEXPERIMENT="", GOAMD64="v1", GOARM64="v8.0")
    for key in ("GOOS", "GOARCH", "GOROOT", "GO386", "GOARM", "GOMIPS", "GOMIPS64"):
        env.pop(key, None)
    if os_name:
        env.update(GOOS=os_name, GOARCH=arch)
    return env


def go_version():
    actual = capture("go", "env", "GOVERSION", env=go_environment())
    # Some local distributions annotate the pinned toolchain with an
    # experiment suffix. Record it, never claim identical bytes to stock Go.
    if actual != f"go{GO_PIN}" and not actual.startswith(f"go{GO_PIN}-X:"):
        raise ValueError(f"Go {GO_PIN} required")
    return actual


def archive_name(version, os_name, arch):
    return f"launchpad-report-{version}-{os_name}-{arch}.zip"


def source_name(version):
    return f"launchpad-platform-{version}-source.tar.gz"


def asset_names(version):
    return sorted([archive_name(version, *target) for target in TARGETS]
                  + [source_name(version), "release-manifest.json"])


def json_bytes(value):
    return (json.dumps(value, sort_keys=True, indent=2) + "\n").encode()


def zip_entry(archive, name, data, mode):
    info = zipfile.ZipInfo(name, (1980, 1, 1, 0, 0, 0))
    info.create_system = 3
    info.external_attr = (stat.S_IFREG | mode) << 16
    info.compress_type = zipfile.ZIP_STORED
    archive.writestr(info, data)


def build(version, ref, output):
    validate_version(version)
    revision = capture("git", "rev-parse", "--verify", "--end-of-options",
                       ref + "^{commit}", cwd=ROOT)
    if not REVISION_RE.fullmatch(revision):
        raise ValueError("invalid revision")
    toolchain = go_version()
    output = output.absolute()
    if output.exists() or output.is_symlink() or not output.parent.is_dir():
        raise ValueError("output must be a new directory with an existing parent")

    # Extract an exact committed snapshot, not a working tree containing local
    # configuration or generated binaries. Build outside the source directory.
    with tempfile.TemporaryDirectory(prefix=".launchpad-release-", dir=output.parent) as temporary:
        work = Path(temporary)
        source = work / "source"
        source.mkdir()
        assets = work / "assets"
        assets.mkdir()
        source_tar = work / "source.tar"
        with source_tar.open("wb") as stream:
            run("git", "archive", "--format=tar", f"--prefix=launchpad-{version}/",
                revision, cwd=ROOT, stdout=stream)
        with tarfile.open(source_tar, "r:") as archive:
            archive.extractall(source, filter="data")
        snapshot = source / f"launchpad-{version}"
        platform = snapshot / "platform"

        with source_tar.open("rb") as original, (assets / source_name(version)).open("wb") as packed:
            with gzip.GzipFile(filename="", mode="wb", fileobj=packed, mtime=0, compresslevel=9) as compressed:
                shutil.copyfileobj(original, compressed)

        manifest = {"schema": 1, "version": version, "revision": revision,
                    "go_version": toolchain, "python_version": sys.version.split()[0],
                    "zlib_version": zlib.ZLIB_RUNTIME_VERSION,
                    "targets": [{"os": os_name, "arch": arch,
                                 "archive": archive_name(version, os_name, arch)}
                                for os_name, arch in TARGETS],
                    "platform_source": source_name(version)}
        for os_name, arch in TARGETS:
            binary_name = "launchpad-report.exe" if os_name == "windows" else "launchpad-report"
            binary = work / binary_name
            run("go", "build", "-trimpath", "-buildvcs=false", "-mod=readonly",
                f"-ldflags=-s -w -buildid= -X {MODULE}.Version={version} -X {MODULE}.Revision={revision}",
                "-o", str(binary), "./cmd/launchpad-report",
                cwd=platform, env=go_environment(os_name, arch))
            metadata = {"version": version, "revision": revision, "go_version": toolchain,
                        "os": os_name, "arch": arch}
            with zipfile.ZipFile(assets / archive_name(version, os_name, arch), "w") as archive:
                zip_entry(archive, binary_name, binary.read_bytes(), 0o755)
                zip_entry(archive, "BUILD.json", json_bytes(metadata), 0o644)
                zip_entry(archive, "README.md", (platform / "reporting/README.md").read_bytes(), 0o644)
            binary.unlink()
        (assets / "release-manifest.json").write_bytes(json_bytes(manifest))
        (assets / "SHA256SUMS").write_text(
            "".join(f"{digest(assets / name)}  {name}\n" for name in asset_names(version)), encoding="ascii")
        verify(assets, native_smoke=False)
        assets.rename(output)
    print(f"packaged {version} ({revision})")


def verify(directory, native_smoke):
    directory = directory.absolute()
    manifest = json.loads((directory / "release-manifest.json").read_text(encoding="utf-8"))
    version, revision, toolchain = manifest["version"], manifest["revision"], manifest["go_version"]
    validate_version(version)
    if manifest["schema"] != 1 or not REVISION_RE.fullmatch(revision):
        raise ValueError("invalid release manifest")
    expected = asset_names(version)
    if sorted(p.name for p in directory.iterdir()) != sorted(expected + ["SHA256SUMS"]):
        raise ValueError("unexpected distribution files")
    for name in expected + ["SHA256SUMS"]:
        if not (directory / name).is_file() or (directory / name).is_symlink():
            raise ValueError("distribution must contain only regular files")
    sums = (directory / "SHA256SUMS").read_text(encoding="ascii")
    if sums != "".join(f"{digest(directory / name)}  {name}\n" for name in expected):
        raise ValueError("distribution checksum mismatch")
    if manifest["targets"] != [{"os": os_name, "arch": arch,
                               "archive": archive_name(version, os_name, arch)} for os_name, arch in TARGETS]:
        raise ValueError("incorrect target matrix")
    if manifest["platform_source"] != source_name(version):
        raise ValueError("incorrect source bundle")
    with tempfile.TemporaryDirectory(prefix="launchpad-verify-") as temporary:
        work = Path(temporary)
        host_os = capture("go", "env", "GOHOSTOS", env=go_environment())
        host_arch = capture("go", "env", "GOHOSTARCH", env=go_environment())
        smoked = False
        for os_name, arch in TARGETS:
            binary_name = "launchpad-report.exe" if os_name == "windows" else "launchpad-report"
            with zipfile.ZipFile(directory / archive_name(version, os_name, arch)) as archive:
                if archive.namelist() != [binary_name, "BUILD.json", "README.md"]:
                    raise ValueError("unexpected archive entries")
                if archive.testzip() is not None:
                    raise ValueError("invalid ZIP")
                expected_meta = {"version": version, "revision": revision, "go_version": toolchain,
                                 "os": os_name, "arch": arch}
                if json.loads(archive.read("BUILD.json")) != expected_meta:
                    raise ValueError("archive metadata mismatch")
                info = archive.getinfo(binary_name)
                if info.external_attr >> 16 != stat.S_IFREG | 0o755:
                    raise ValueError("binary mode mismatch")
                binary = work / binary_name
                binary.write_bytes(archive.read(binary_name))
                binary.chmod(0o755)
                # Cross-target build settings are inspectable without executing
                # foreign binaries. The native version command checks linker metadata.
                settings = capture("go", "version", "-m", str(binary), env=go_environment())
                if f"GOOS={os_name}" not in settings or f"GOARCH={arch}" not in settings:
                    raise ValueError("wrong binary target")
                if native_smoke and (os_name, arch) == (host_os, host_arch):
                    if json.loads(capture(str(binary), "version")) != expected_meta:
                        raise ValueError("executable metadata mismatch")
                    if "observation submit" not in capture(str(binary), "--help"):
                        raise ValueError("executable help unavailable")
                    smoked = True
                binary.unlink()
        if native_smoke and not smoked:
            raise ValueError("no native target for smoke test")

        # A release source tarball must contain the self-hosted packaging,
        # cross-linked docs, platform module and version package, not secrets.
        with tarfile.open(directory / source_name(version), "r:gz") as archive:
            names = set(archive.getnames())
            prefix = f"launchpad-{version}/"
            for path in ("platform/go.mod", "platform/version/version.go",
                         "packaging/platform/compose.yaml", "packaging/platform/Dockerfile",
                         "packaging/platform/README.md", "platform/reporting/README.md"):
                if prefix + path not in names:
                    raise ValueError("incomplete platform source bundle")
            for name in names:
                if Path(name).name == ".env" or (Path(name).name.startswith(".env.") and not name.endswith(".example")):
                    raise ValueError("unexpected local configuration")
    print(f"verified {version}: five reporter archives and platform source bundle")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="command", required=True)
    package = sub.add_parser("build")
    package.add_argument("--version", required=True)
    package.add_argument("--ref", default="HEAD")
    package.add_argument("--output", type=Path, required=True)
    check = sub.add_parser("verify")
    check.add_argument("directory", type=Path)
    check.add_argument("--native-smoke", action="store_true")
    args = parser.parse_args()
    if args.command == "build":
        build(args.version, args.ref, args.output)
    else:
        verify(args.directory, args.native_smoke)


if __name__ == "__main__":
    main()

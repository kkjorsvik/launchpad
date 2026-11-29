"""Exercise publishing failures with fake executables; no cloud or Docker access."""

import os
import subprocess
import sys
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[3]
DIGEST = "sha256:" + "a" * 64


@pytest.mark.parametrize(
    "scenario",
    [
        "new",
        "existing",
        "lookup_failure",
        "login_failure",
        "push_failure",
        "mismatch",
        "bad_digest",
    ],
)
def test_publish_script(tmp_path, scenario):
    fake = """import os, sys
from pathlib import Path
args = sys.argv[1:]
name = Path(sys.argv[0]).name
root = Path(os.environ['FAKE_ROOT'])
scenario = os.environ['SCENARIO']
digest = 'sha256:' + 'a' * 64
with (root / 'calls').open('a') as f:
    f.write(name + ' ' + ' '.join(args) + '\\n')
if name == 'aws':
    if args[0] == 'sts':
        print('123456789012')
    elif args[1] == 'get-login-password':
        if scenario == 'login_failure': sys.exit(1)
        print('fake-token')
    else:
        if scenario == 'lookup_failure': sys.exit(1)
        count_file = root / 'count'
        count = int(count_file.read_text()) if count_file.exists() else 0
        count_file.write_text(str(count + 1))
        if count == 0:
            print(digest if scenario == 'existing' else 'invalid' if scenario == 'bad_digest' else 'None')
        else:
            print('sha256:' + 'b' * 64 if scenario == 'mismatch' else digest)
else:
    if args[0] == 'login': sys.stdin.read()
    if args[0] == 'push' and scenario == 'push_failure': sys.exit(1)
    if args[0] == 'inspect':
        print('123456789012.dkr.ecr.us-east-1.amazonaws.com/launchpad/dev/status-api@' + digest)
"""
    for name in ("aws", "docker"):
        p = tmp_path / name
        p.write_text(f"#!{sys.executable}\n" + fake)
        p.chmod(0o700)
    env = {
        **os.environ,
        "PATH": str(tmp_path) + os.pathsep + os.environ["PATH"],
        "FAKE_ROOT": str(tmp_path),
        "SCENARIO": scenario,
        "LOCAL_IMAGE": "launchpad-status:publish",
        "AWS_REGION": "us-east-1",
        "ECR_REPOSITORY": "launchpad/dev/status-api",
        "GITHUB_SHA": "c" * 40,
        "GITHUB_OUTPUT": str(tmp_path / "output"),
        "GITHUB_STEP_SUMMARY": str(tmp_path / "summary"),
    }
    result = subprocess.run(
        ["bash", str(ROOT / "tools/release/scripts/publish-image.sh")],
        env=env,
        capture_output=True,
        text=True,
        timeout=10,
    )
    calls = (tmp_path / "calls").read_text()
    if scenario in ("new", "existing"):
        assert result.returncode == 0, result.stderr
        assert (tmp_path / "output").read_text() == f"digest={DIGEST}\n"
        assert "123456789012" not in (tmp_path / "summary").read_text()
    else:
        assert result.returncode != 0
        assert not (tmp_path / "output").exists()
        assert not (tmp_path / "summary").exists()
    if scenario in ("existing", "lookup_failure", "bad_digest", "login_failure"):
        assert "docker push" not in calls
    if scenario in ("new", "mismatch", "push_failure", "login_failure"):
        assert "docker logout" in calls
    assert "::add-mask::123456789012" in result.stdout

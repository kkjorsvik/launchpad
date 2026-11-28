import json
import stat

import pytest

from launchpad_release.record import ReleaseRecord, write_record
from launchpad_release.redact import redact


def make():
    return ReleaseRecord(
        environment="dev",
        commit="c" * 40,
        image_digest="sha256:" + "d" * 64,
        status="deployed",
        started_at="2026-11-28T05:00:00Z",
        finished_at="2026-11-28T05:01:30Z",
    )


def test_record_is_written_private_and_readable(tmp_path):
    path = write_record(tmp_path / "records", make())
    assert stat.S_IMODE(path.stat().st_mode) == 0o600
    data = json.loads(path.read_text())
    assert data["status"] == "deployed" and data["schema"] == 1
    assert path.name.startswith("release-20261128T050130Z-ccccccc-deployed")


def test_record_never_overwrites(tmp_path):
    write_record(tmp_path, make())
    with pytest.raises(FileExistsError):
        write_record(tmp_path, make())


def test_redact_hides_account_ids_only():
    text = "arn:aws:ecs:us-east-1:123456789012:service/x and 9999999999999 and 42"
    cleaned = redact(text)
    assert "123456789012" not in cleaned and "<ACCOUNT>" in cleaned
    assert "9999999999999" in cleaned and "42" in cleaned

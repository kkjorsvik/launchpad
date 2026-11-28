"""Release records: what was deployed, how it went, and how long it took."""

import json
import os
from dataclasses import asdict, dataclass, field
from datetime import UTC, datetime
from pathlib import Path


def utc_now() -> datetime:
    return datetime.now(UTC)


@dataclass
class ReleaseRecord:
    environment: str
    commit: str
    image_digest: str
    status: str  # planned | no_change | deployed | rolled_back | failed | refused
    started_at: str
    finished_at: str
    previous_digest: str | None = None
    previous_commit: str | None = None
    plan_summary: str | None = None
    expected_plan: str | None = None
    failure_reason: str | None = None
    durations_s: dict[str, float] = field(default_factory=dict)
    verification: dict | None = None
    rollback: dict | None = None
    schema: int = 1


def write_record(directory: Path, record: ReleaseRecord) -> Path:
    """Write the record as JSON with owner-only permissions; return its path."""
    directory.mkdir(parents=True, exist_ok=True)
    stamp = record.finished_at.replace(":", "").replace("-", "")
    path = directory / f"release-{stamp}-{record.commit[:7]}-{record.status}.json"
    payload = json.dumps(asdict(record), indent=2, sort_keys=True) + "\n"
    descriptor = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(descriptor, "w", encoding="utf-8") as handle:
        handle.write(payload)
    return path

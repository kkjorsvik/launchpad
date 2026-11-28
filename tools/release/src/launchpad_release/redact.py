"""Keep account identifiers out of anything printed or recorded."""

import re

_ACCOUNT_ID = re.compile(r"(?<![0-9])[0-9]{12}(?![0-9])")


def redact(text: str) -> str:
    """Replace 12-digit AWS account IDs with a placeholder."""
    return _ACCOUNT_ID.sub("<ACCOUNT>", text)

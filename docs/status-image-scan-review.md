# Status image scan review — November 29, 2026

The first published status image's Linux amd64 manifest was scanned by ECR basic
scanning. Result: COMPLETE, zero critical/high findings, one medium and one with
undefined severity. Undefined does not mean harmless. No exception or deployment
risk acceptance has been granted.

| Finding | Installed package | Upstream status | Next action |
| --- | --- | --- | --- |
| CVE-2026-124851 | libzstd 1.5.7+dfsg-1 | Debian trixie fix: 1.5.7+dfsg-1+deb13u1 | Update the image to include the fix, verify the installed package, publish a new commit and rescan. |
| CVE-2026-91094 | dpkg 1.22.22 | Debian lists trixie as vulnerable with no DSA planned (minor issue); unstable has a fix | Recheck stable availability, assess applicability, and obtain an explicit decision before runtime deployment if it remains open. |

Sources checked during this review:
[Debian libzstd advisory](https://lists.debian.org/debian-security-announce/2026/msg00579.html),
[Debian dpkg tracker](https://security-tracker.debian.org/tracker/CVE-2026-91094).
Do not mix unstable Debian packages into the stable base merely to clear a scanner.

The image is built from `python:3.13-slim`; rebuilding alone is not proof that a
fixed package is present. Image remediation is separate from execution-role and
log-group infrastructure work. Neither finding was fixed by that infrastructure PR.

Query scans for the runnable manifest inside an OCI image index. The top-level
index and its attestation manifest are not runnable image scan targets. The first
index scan lookup returned ScanNotFound and an attempted manual scan was rejected;
the runnable child already had a completed automatic scan. No account-wide scanning
rules were changed. Record the image digest and findings again after remediation.

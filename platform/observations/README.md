# Deployment observation — increment 1

Implements the storage-only O1 foundation from the deployment-observation
architecture, using machine identities and credentials from #83/#85.

## Evidence and identity

ObservationRun and ObservationEvent are separate from deployment requests,
approvals, jobs and attempts. There is no existing lifecycle change. A run's
natural key is organization, registered source system/instance, external run ID,
attempt (defaults to 1), job, service and environment. The reporter is frozen to
the first authenticated machine, not the credential (rotation is allowed).
A second machine with the same source cannot take over the run. The immutable
header records deploy/rollback intent, reported release and optional previous
release, reported destination, and optional explicit binding reference.
All later events must repeat the canonical header; reordered artifact/source
arrays and equivalent normalized timestamps are accepted. Names remain part
of the canonical reported header even though artifact correlation ignores names.

Reported claims live in the header and event data. Derived correlation and
projection are server-only. Provenance is always externally_observed and
authorization assessment not_evaluated. Independent Verification.Performed
(in the Verified evidence object) is false; a reporter's claimed verification
or verified rollback remains reported, not an independent Launchpad check.
No observation implies deployment permission or an approval.

The internal typed input deliberately excludes run URLs, arbitrary provider
details, free-text messages, summaries and durations until closed HTTP schemas,
redaction, retention and rendering rules are implemented. It accepts bounded
identifier/stage/failure tokens, typed terminal claims, source revisions and
artifact identities, and the existing closed destination locator schemas.
Repository URLs are display-only, must be HTTPS without credentials/query/
fragment, are never fetched, and must match catalog canonical URLs for
correlation. No raw credentials or opaque request bodies are stored.

## State and event protocol

1–20 events per batch, at most 200 per run. Event ID and positive sequence
are independently unique within a run. SHA-256 of canonical typed input
(including event ID, sequence, kind, normalized source instant and data) makes
identical retries no-ops. Same ID/different body or same sequence/different ID
returns a fixed conflict and rolls back the whole batch. A replay does not
advance receipt time, event count, or audit metadata. Receipt time comes from
the database under the organization lock at acceptance, not the reporter.
Source timestamp is stored in UTC as a database timestamp and in the canonical
payload (nanosecond precision). The original textual offset/spelling is not
retained; the instant is. Source time more than 24 hours ahead is rejected;
5-minute future and 15-minute delay flags remain advisory.

Project is a pure function of the immutable event set, frozen header/correlation,
and explicit clock/threshold. It is recomputed on every read, not cached in
mutable state columns. No event arrival order decides terminal state. Multiple
distinct results yield disputed; matching terminal results yield that result
and duplicate_terminal. Lowest (sequence, event ID) selects reported terminal
details; contradictions are retained and flagged. Earliest start source time
and missing_start/sequence_gap derive from the full set; delayed events can
close gaps without changing a terminal result. Failed reports require a failure
code. Automatic rolled_back requires attempted and reporter-verified rollback,
restored effect and failure code; unverified rollback is failed/unknown with
rollback_failed. Manual rollback is a different run kind. The reported resulting
release is preserved and definite disagreement with successful/no-change target
identity is flagged. Stale is an advisory read-time boolean for a nonterminal
run since first receipt; default **24h** (requested, differs from proposal's
6h), positive override in internal reads. It never becomes failed.

## Correlation

At first accepted receipt, release matching considers only immutable releases
of the exact organization/service. An indexed digest lookup identifies
candidates; match compares multiset of type + digest (names are display labels),
then source commits and canonical URLs. A source match disambiguates exact
artifact candidates; several equally good candidates yield ambiguous with
no linked release. Exact artifacts with absent/unattributable/different source
claims yield artifacts_only, with mismatch flag where definite. A partial
subset/superset is artifacts_only but never links to a release or artifact ID;
this is deliberately more conservative than guessing from partial evidence.
Explicit known release ID must agree with supplied artifacts and any definite
source claims, otherwise reject; a bare known ID is reference_only (new
classification, no digest assertion). Unknown/foreign IDs are recorded as
unmatched without consulting other organizations or falling back to a different
ID. No automatic release registration or SCM calls. Exact matched artifact
IDs are derived from that immutable release and stored in the immutable run;
the release FK guarantees organization/service scope. Artifact IDs are a
server-owned JSON array (not editable associations). Previous/resulting
releases remain claims until later association/verification work.

Destination correlation compares the explicit historical binding revision
when supplied; it must exist for the exact target pair, otherwise reject with
no current-revision fallback. Without an explicit reference, pin the current
revision at first accepted receipt, or no_binding. Always retain the separate
reported destination type and locator; mismatch/disabled/missing is evidence,
not a rejection. Later binding changes never rewrite the correlation. Terminal
events compare the pinned revision with the current one on receipt to flag
binding_changed_during_run (also flags an explicitly historical revision already
superseded at first receipt). No auto-association if a previously missing binding
appears. Correlation does not verify actual cloud or Kubernetes resources.

## Persistence and authorization

Migration 000017 adds immutable run and append-only event tables, natural-key
and event uniqueness, scoped service/environment, release, historical binding,
machine and credential FKs, target/display indexes and artifact digest index.
The binding composite unique constraint permits pair-scoped correlation.
No existing rows are rewritten or observations backfilled. Immutable event and
run triggers reject update/delete. Projection has no mutable columns, and
retention/purge/annotation implementation is deferred.

IngestDeploymentObservation requires a trusted already authenticated opaque
MachinePrincipal. Read-committed transaction locks the organization before
rechecking active credential/identity, registered source and exact
deployment.observation.report grant via #85's helper. This serializes all admin
mutations, same-run submissions and first-receipt correlation with revisions;
rechecks expiry again before commit. A new report or replay cannot use an
unscoped/revoked/disabled principal. Organization and reporter are derived from
principal, service/environment must match its grant. No arbitrary identity
from report input, no authentication middleware. Coarse organization locking
is a deliberate simple baseline, not a high-throughput design.

Run, all new events, and machine-attributed audit events (creation, first
terminal acceptance, first disputed state) commit atomically. Audit records
carry the run ID and machine/credential actor, not payloads. Progress and
replays do not generate audits. Rejection audits, rate limiting and searchable
external-run audit detail are deferred to the bounded HTTP integration;
failed batches leave no state or success audits.

GetDeploymentObservation and bounded ListDeploymentObservations are internal
organization-admin diagnostics (including all states); public service.view
reads, filtering/cursor pagination and HTTP response mapping are deferred.
Storage loads only scoped records and recomputes projections using DB time.
All database errors exposed by the observation path use fixed classifications.

## Reporting and read API (increment 2)

See [the implemented HTTP contract](../api/deployment-observations.md) for
closed DTOs, machine authentication and transactional scope validation, human
service visibility, pagination, rate limits and accepted-report diagnostics.
The historical descriptions above are the Increment 1 baseline.

## Follow-up

HTTP closed DTOs, machine authentication accessor/federation and corroborated
claims, rate limits, service-scoped human read authorization, retention,
annotations, association events, last-successful-report diagnostics, and
independent runtime inspection are future increments. Candidate release lookups
may need more targeted indexes/bounded query planning at scale. No external
calls or provider clients are implemented. Cloud execution remains disabled.

Ownership: platform/domain/observation.go, platform/observations,
platform/storage/postgres observation files and migration 000017. No API,
worker, startup, authentication, deployment pipelines or packaging edits.

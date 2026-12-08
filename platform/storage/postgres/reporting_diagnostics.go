package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/kkjorsvik/launchpad/platform/domain"
)

// The same exact scope predicates and live grant intersection as
// checkMachinePrincipalAuthorization. No verifier, source endpoint or token is
// selected. Lifecycle precedence is revoked, then expired, then active.
const diagnosticCredentialCTE = `WITH scoped AS MATERIALIZED (
 SELECT c.id,c.created_at,c.expires_at,c.revoked_at,c.last_used_at,
 CASE WHEN c.revoked_at IS NOT NULL THEN 'revoked' WHEN c.expires_at <= $5 THEN 'expired' ELSE 'active' END AS lifecycle,
 coalesce(bool_or(g.revoked_at IS NULL AND g.id IS NOT NULL),false) AS live_grants,
 coalesce(bool_or(g.capability='release.register' AND g.service_id=$3 AND g.environment_id IS NULL AND g.revoked_at IS NULL),false) AS release_live,
 coalesce(bool_or(g.capability='release.register' AND g.service_id=$3 AND g.environment_id IS NULL AND g.revoked_at IS NOT NULL),false) AS release_revoked,
 coalesce(bool_or(g.capability='deployment.observation.report' AND g.service_id=$3 AND g.environment_id=$4 AND g.revoked_at IS NULL),false) AS observation_live,
 coalesce(bool_or(g.capability='deployment.observation.report' AND g.service_id=$3 AND g.environment_id=$4 AND g.revoked_at IS NOT NULL),false) AS observation_revoked
 FROM machine_credentials c
 LEFT JOIN machine_credential_grants cg ON cg.organization_id=c.organization_id AND cg.machine_identity_id=c.machine_identity_id AND cg.credential_id=c.id
 LEFT JOIN machine_grants g ON g.organization_id=cg.organization_id AND g.machine_identity_id=cg.machine_identity_id AND g.id=cg.grant_id
 WHERE c.organization_id=$1 AND c.machine_identity_id=$2 GROUP BY c.id
 ), assessed AS (
 SELECT *, (lifecycle='active' AND live_grants AND $6::boolean) AS authentication_eligible FROM scoped
 ) `

// GetReportingDiagnostics is strictly read-only. The same transaction guard
// used by machine management enforces an active administrator in the
// configured organization, and every resource read is scoped to that tenant.
func (store *Store) GetReportingDiagnostics(ctx context.Context, actor domain.UserID, org domain.OrganizationID, id domain.MachineIdentityID, q domain.ReportingDiagnosticsQuery) (domain.ReportingDiagnostics, error) {
	var out domain.ReportingDiagnostics
	if id == "" || q.Validate() != nil {
		return out, domain.ErrInvalidReportingDiagnostics
	}
	tx, err := store.connectionTransaction(ctx, actor, org, false)
	if err != nil {
		return out, machineError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	m, err := scanMachine(tx.QueryRow(ctx, `SELECT `+machineColumns+` FROM machine_identities WHERE organization_id=$1 AND id=$2`, org, id))
	if err != nil {
		return out, err
	}
	// Missing/foreign resource IDs are indistinguishable. Existing but
	// unassociated resources are valid selections and a configuration issue.
	var serviceExists, envExists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM services WHERE organization_id=$1 AND id=$2),
 EXISTS(SELECT 1 FROM environments WHERE organization_id=$1 AND id=$3),
 EXISTS(SELECT 1 FROM service_environments WHERE organization_id=$1 AND service_id=$2 AND environment_id=$3),
 clock_timestamp()`, org, q.ServiceID, q.EnvironmentID).Scan(&serviceExists, &envExists, &out.Associated, &out.AsOf); err != nil {
		return out, machineError(err)
	}
	if !serviceExists || !envExists {
		return out, domain.ErrNotFound
	}
	out.AsOf = out.AsOf.UTC()
	out.ServiceID = q.ServiceID
	out.EnvironmentID = q.EnvironmentID
	out.Machine = domain.DiagnosticIdentity{ID: m.ID, Status: m.Status, LastAuthenticatedAt: m.LastUsedAt, LastAcceptedReportAt: m.LastReportedAt}
	if m.Source != nil {
		out.Machine.Source = &domain.DiagnosticSource{System: m.Source.System, Instance: m.Source.Instance}
	}
	var destination domain.DiagnosticDestination
	err = tx.QueryRow(ctx, `SELECT b.id,r.revision,r.destination_type,r.enabled`+bindingJoin+`WHERE b.organization_id=$1 AND b.service_id=$2 AND b.environment_id=$3`, org, q.ServiceID, q.EnvironmentID).Scan(&destination.ID, &destination.Revision, &destination.Type, &destination.Enabled)
	if err == nil {
		out.Destination = &destination
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return out, machineError(err)
	}

	out.ReleaseGrant.Capability = domain.MachineCapabilityRegisterRelease
	out.ObservationGrant.Capability = domain.MachineCapabilityReportDeployment
	if err = tx.QueryRow(ctx, `SELECT
 min(id) FILTER(WHERE capability='release.register' AND revoked_at IS NULL),
 count(*) FILTER(WHERE capability='release.register' AND revoked_at IS NOT NULL),
 min(id) FILTER(WHERE capability='deployment.observation.report' AND revoked_at IS NULL),
 count(*) FILTER(WHERE capability='deployment.observation.report' AND revoked_at IS NOT NULL)
 FROM machine_grants WHERE organization_id=$1 AND machine_identity_id=$2 AND service_id=$3
 AND ((capability='release.register' AND environment_id IS NULL) OR (capability='deployment.observation.report' AND environment_id=$4))`, org, id, q.ServiceID, q.EnvironmentID).Scan(&out.ReleaseGrant.ActiveGrantID, &out.ReleaseGrant.RevokedCount, &out.ObservationGrant.ActiveGrantID, &out.ObservationGrant.RevokedCount); err != nil {
		return out, machineError(err)
	}

	args := []any{org, id, q.ServiceID, q.EnvironmentID, out.AsOf, m.Status == domain.MachineIdentityActive && m.Source != nil && m.Source.Validate() == nil}
	c := &out.Credentials.Counts
	if err = tx.QueryRow(ctx, diagnosticCredentialCTE+`SELECT count(*),
 count(*) FILTER(WHERE lifecycle='active'),count(*) FILTER(WHERE lifecycle='expired'),count(*) FILTER(WHERE lifecycle='revoked'),
 count(*) FILTER(WHERE authentication_eligible),
 count(*) FILTER(WHERE lifecycle='active' AND release_live),
 count(*) FILTER(WHERE lifecycle='active' AND observation_live),
 count(*) FILTER(WHERE lifecycle='active' AND release_live AND observation_live) FROM assessed`, args...).Scan(&c.Total, &c.Active, &c.Expired, &c.Revoked, &c.AuthenticationEligible, &c.ActiveWithReleaseScope, &c.ActiveWithObservationScope, &c.ActiveWithBothScopes); err != nil {
		return out, machineError(err)
	}

	// Stable cursor anchored to immutable creation metadata, resolved only
	// inside this identity. The aggregate counts always cover all credentials.
	var anchor *time.Time
	if q.After != "" {
		var created time.Time
		err = tx.QueryRow(ctx, `SELECT created_at FROM machine_credentials WHERE organization_id=$1 AND machine_identity_id=$2 AND id=$3`, org, id, q.After).Scan(&created)
		if errors.Is(err, pgx.ErrNoRows) {
			return out, domain.ErrInvalidReportingDiagnostics
		}
		if err != nil {
			return out, machineError(err)
		}
		anchor = &created
	}
	rows, err := tx.Query(ctx, diagnosticCredentialCTE+`SELECT id,lifecycle,created_at,expires_at,revoked_at,last_used_at,
 CASE WHEN release_live THEN 'active' WHEN release_revoked THEN 'revoked' ELSE 'missing' END,
 CASE WHEN observation_live THEN 'active' WHEN observation_revoked THEN 'revoked' ELSE 'missing' END,
 live_grants,authentication_eligible FROM assessed
 WHERE ($7::timestamptz IS NULL OR created_at<$7 OR (created_at=$7 AND id>$8))
 ORDER BY created_at DESC,id ASC LIMIT $9`, append(args, anchor, q.After, q.Limit+1)...)
	if err != nil {
		return out, machineError(err)
	}
	out.Credentials.Items = make([]domain.DiagnosticCredential, 0, q.Limit)
	for rows.Next() {
		var v domain.DiagnosticCredential
		if err = rows.Scan(&v.ID, &v.Status, &v.CreatedAt, &v.ExpiresAt, &v.RevokedAt, &v.LastAuthenticatedAt, &v.ReleaseScope, &v.ObservationScope, &v.HasLiveGrants, &v.AuthenticationEligible); err != nil {
			rows.Close()
			return out, machineError(err)
		}
		out.Credentials.Items = append(out.Credentials.Items, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, machineError(err)
	}
	if len(out.Credentials.Items) > q.Limit {
		out.Credentials.Items = out.Credentials.Items[:q.Limit]
		last := out.Credentials.Items[len(out.Credentials.Items)-1].ID
		out.Credentials.NextAfter = &last
	}

	// The most recently accepted event (not merely newest first-received run)
	// wins within the exact machine/service/environment. No arbitrary window,
	// no rejected requests, no raw payload or external locator.
	var report domain.DiagnosticAcceptedReport
	err = tx.QueryRow(ctx, `SELECT o.id,o.first_received_at,receipt.last_received_at,o.release_id,o.release_match,o.binding_id,o.binding_revision,o.binding_match
 FROM deployment_observations o
 JOIN LATERAL (SELECT max(e.received_at) AS last_received_at FROM deployment_observation_events e
 WHERE e.organization_id=o.organization_id AND e.run_id=o.id AND e.reporter_identity_id=o.reporter_identity_id) receipt ON receipt.last_received_at IS NOT NULL
 WHERE o.organization_id=$1 AND o.reporter_identity_id=$2 AND o.service_id=$3 AND o.environment_id=$4
 ORDER BY receipt.last_received_at DESC,o.id DESC LIMIT 1`, org, id, q.ServiceID, q.EnvironmentID).Scan(&report.ObservationID, &report.FirstReceivedAt, &report.LastReceivedAt, &report.ReleaseID, &report.ReleaseMatch, &report.BindingID, &report.BindingRevision, &report.BindingMatch)
	if err == nil {
		out.Reporting.Latest = &report
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return out, machineError(err)
	}
	out.AssessConfiguration()
	if err = tx.Commit(ctx); err != nil {
		return out, machineError(err)
	}
	return out, nil
}

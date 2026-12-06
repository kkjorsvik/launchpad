import { describe, expect, it } from "vitest";
import { parseEnvironmentMetadata, parseObservationEvent, parseObservationRun, parsePage, parseProjects, parseRegisteredReleases, parseServices, parseTeams } from "../src/api/contract";
import { ContractError } from "../src/api/errors";
import { environments, eventJson, finishEventJson, ociArtifactJson, page, releaseJson, runJson, services, staticArtifactJson } from "./fixtures";

describe("parseObservationRun", () => {
  it("reads a full run view as documented", () => {
    const run = parseObservationRun(runJson());
    expect(run.id).toBe("obs_example");
    expect(run.provenance).toBe("externally_observed");
    expect(run.authorizationAssessment).toBe("not_evaluated");
    expect(run.identity.source).toEqual({ system: "github-actions", instance: "github.com" });
    expect(run.reported.run).toEqual({ id: "repo-example:987", attempt: 1, job: "deploy" });
    expect(run.reported.release.artifacts[0]?.type).toBe("oci-image");
    expect(run.reported.terminal?.result).toBe("succeeded");
    expect(run.derived.release).toEqual({ id: "rel_example", match: "matched", artifactIds: ["art_1"], sourceMismatch: false });
    expect(run.derived.binding.reference).toEqual({ id: "binding_example", revision: 2 });
    expect(run.verified).toEqual([]);
  });

  it("accepts a run that is still in progress (no terminal, null times, no binding)", () => {
    const run = parseObservationRun(runJson({ reported: { finished_at: null, terminal: undefined }, derived: { state: "in_progress", binding: { reference: null, match: "no_binding" }, flags: ["missing_start"] } }));
    expect(run.reported.finishedAt).toBeNull();
    expect(run.derived.binding.reference).toBeNull();
    expect(run.derived.flags).toEqual(["missing_start"]);
  });

  it("tolerates omitted empty slices and unknown enum values from a newer server", () => {
    const json = runJson({ derived: { state: "quarantined", flags: ["a_flag_from_the_future"], release: { match: "fuzzy" } } });
    delete json.reported.release.sources;
    delete json.derived.release.artifact_ids;
    const run = parseObservationRun(json);
    expect(run.derived.state).toBe("quarantined");
    expect(run.derived.release.match).toBe("fuzzy");
    expect(run.reported.release.sources).toEqual([]);
    expect(run.derived.release.artifactIds).toEqual([]);
  });

  it("ignores unknown extra fields", () => {
    expect(() => parseObservationRun({ ...runJson(), brand_new_field: { x: 1 } })).not.toThrow();
  });

  it.each([
    ["id", (j: any) => delete j.id],
    ["identity", (j: any) => delete j.identity],
    ["derived.state", (j: any) => delete j.derived.state],
    ["derived.flags", (j: any) => (j.derived.flags = "none")],
    ["reported.destination.locator", (j: any) => (j.reported.destination.locator = { account_id: 12 })],
    ["derived.first_received_at", (j: any) => (j.derived.first_received_at = 12)],
    ["derived.stale", (j: any) => (j.derived.stale = "no")],
  ])("rejects a response missing or mistyping %s with a path-bearing ContractError", (path, mutate) => {
    const json = runJson();
    mutate(json);
    try {
      parseObservationRun(json);
      throw new Error("expected a ContractError");
    } catch (error) {
      expect(error).toBeInstanceOf(ContractError);
      expect((error as ContractError).path).toContain(path.split(".").pop()!);
    }
  });

  it("rejects non-objects", () => {
    expect(() => parseObservationRun(null)).toThrow(ContractError);
    expect(() => parseObservationRun([])).toThrow(ContractError);
    expect(() => parseObservationRun("run")).toThrow(ContractError);
  });
});

describe("parseObservationEvent", () => {
  it("reads reported, derived and identity separately", () => {
    const event = parseObservationEvent(finishEventJson(), "e");
    expect(event.kind).toBe("finished");
    expect(event.reported.data.result).toBe("succeeded");
    expect(event.derived.receivedAt).toBe("2026-12-02T10:01:01Z");
    expect(event.identity.credentialId).toBe("credential_example");
  });

  it("reads rollback and verification claims, including nulls", () => {
    const event = parseObservationEvent(
      eventJson({ kind: "finished", reported: { data: { result: "rolled_back", destination_effect: "restored", failure: { code: "health" }, rollback: { attempted: true, verified: true }, verification: { performed: false, method: "", passed: null } } } }),
      "e",
    );
    expect(event.reported.data.failureCode).toBe("health");
    expect(event.reported.data.rollback).toEqual({ attempted: true, verified: true });
    expect(event.reported.data.verification).toEqual({ performed: false, method: "", passed: null });
  });
});

describe("parsePage", () => {
  it("returns items and a cursor, or null at the end", () => {
    expect(parsePage(page([runJson()], "abc"), "p", parseObservationRun).nextAfter).toBe("abc");
    expect(parsePage(page([runJson()]), "p", parseObservationRun).nextAfter).toBeNull();
    expect(parsePage({ items: [], next_after: "" }, "p", parseObservationRun).nextAfter).toBeNull();
  });
  it("rejects a page without items or with a non-string cursor", () => {
    expect(() => parsePage({ next_after: null }, "p", parseObservationRun)).toThrow(ContractError);
    expect(() => parsePage({ items: [], next_after: 7 }, "p", parseObservationRun)).toThrow(ContractError);
  });
});

describe("catalog lookups", () => {
  it("reads services and environments", () => {
    expect(parseServices(services)[0]).toEqual({ id: "svc_catalog", slug: "catalog", name: "Catalog API", owningTeamId: "team_a", environmentIds: ["env_dev", "env_prod"] });
    // Display metadata only: the approval policy in an administrator listing is deliberately not carried over.
    expect(parseEnvironmentMetadata(environments)[1]).toEqual({ id: "env_prod", slug: "prod", name: "Production" });
  });
  it("accepts an organization with no services", () => {
    expect(parseServices([])).toEqual([]);
  });
  it("rejects a non-array", () => {
    expect(() => parseServices({})).toThrow(ContractError);
  });
});

describe("release registry contract", () => {
  it("reads a typed release exactly as the API documents it", () => {
    const [release] = parseRegisteredReleases([releaseJson({ image_digest: "", artifacts: [ociArtifactJson(), staticArtifactJson()], created_by: "", created_by_machine_id: "machine_ci", created_by_credential_id: "mcred_1" })]);
    expect(release!.id).toBe("rel_example");
    expect(release!.artifacts.map((a) => [a.name, a.type])).toEqual([["app", "oci-image"], ["site", "static-bundle"]]);
    expect(release!.artifacts[1]!.locator).toEqual({ bucket: "acme-artifacts", key: "site/1.2.3/site.zip", version_id: "3sL4kqtJlcpXroDTDmJ" });
    expect(release!.createdBy).toBe("");
    expect(release!.createdByMachineId).toBe("machine_ci");
    expect(release!.createdByCredentialId).toBe("mcred_1");
    expect(release!.imageDigest).toBe("");
  });

  it("treats omitted optional fields as absent, as Go's omitempty produces", () => {
    const [release] = parseRegisteredReleases([{ id: "rel_1", service_id: "svc_1", sources: null, artifacts: [{ id: "a", name: "image", type: "oci-image", digest: "sha256:x", media_type: "", locator: {} }], image_digest: "sha256:x", created_by: "usr_1", created_at: "2026-01-01T00:00:00Z" }]);
    expect(release!.sourceCommit).toBeUndefined();
    expect(release!.sources).toEqual([]);
    expect(release!.createdByMachineId).toBeUndefined();
    expect(release!.artifacts[0]!.mediaType).toBe("");
  });

  it("rejects a release or artifact that is missing identity, naming the field", () => {
    const noId = releaseJson();
    delete noId.id;
    expect(() => parseRegisteredReleases([noId])).toThrow(ContractError);
    expect(() => parseRegisteredReleases([releaseJson({ artifacts: [{ name: "x", type: "oci-image" }] })])).toThrow(/artifacts\[0\]\.id/);
    expect(() => parseRegisteredReleases({})).toThrow(ContractError);
    expect(() => parseRegisteredReleases([releaseJson({ artifacts: [{ id: "a", name: "n", type: "oci-image", digest: "d", media_type: "", locator: { registry: 5 } }] })])).toThrow(/locator\.registry/);
  });

  it("reads teams, projects and a service's optional project", () => {
    expect(parseTeams([{ id: "team_1", slug: "p", name: "Platform" }])).toEqual([{ id: "team_1", slug: "p", name: "Platform" }]);
    expect(parseProjects([])).toEqual([]);
    expect(() => parseTeams([{ id: "team_1" }])).toThrow(ContractError);
    expect(parseServices([{ ...services[0], project_id: "proj_1" }])[0]!.projectId).toBe("proj_1");
    expect(parseServices([services[0]])[0]!.projectId).toBeUndefined();
  });
});

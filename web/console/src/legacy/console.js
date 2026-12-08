const byId = (id) => document.getElementById(id);

const views = ["login-view", "access-view", "member-view", "problem-view", "admin-view"];
const notice = byId("notice");
let organizationUsers = [];
let organizationTeams = [];
let organizationEnvironments = [];
let catalogServices = [];
let catalogTeams = [];
let catalogProjects = [];
let catalogEnvironments = [];
let catalogSort = { key: "name", direction: "asc" };
let selectedTeam = null;
let selectedEnvironment = null;
let selectedService = null;
let experimentalService = null;
let selectedRepositoryService = null;
let deploymentIdempotencyKey = newDeploymentIdempotencyKey();
let activeConsolePage = "overview";

// [title, subtitle, navigation group]. Pages without a navigation entry of their own are not listed.
// "catalog" and "delivery" were pages of the v0.1 console; src/app.ts redirects them (see pageAliases).
const consolePages = {
  overview: ["Overview", "What your pipelines have reported for the services you can view, and what needs attention. Counts are reports, not uptime.", "Workspace"],
  services: ["Services", "The services registered in Launchpad, who owns them, and the releases registered for them. Registering a release records what was built; it does not deploy it.", "Workspace"],
  deployments: ["Deployments", "What your CI/CD systems have reported deploying. Launchpad records and correlates these reports; it did not run the deployments.", "Workspace"],
  onboarding: ["Onboarding", "Bring an existing service into observed mode: Launchpad records what your pipeline reports. It never runs, approves or verifies a deployment.", "Workspace"],
  destinations: ["Destinations", "Registered deployment destinations and how services and environments are associated with them. This is configuration Launchpad holds, not an inspection of the infrastructure.", "Platform"],
  providers: ["Providers", "External providers registered with Launchpad and whether their configuration is complete. Registration is not a connection test.", "Platform"],
  machines: ["Machine identities", "Automation identities that report deployments to Launchpad, and when they last reported.", "Platform"],
  projects: ["Projects", "Group related services for discovery.", "Administration"],
  environments: ["Environments", "Named targets such as development, staging and production that services are associated with.", "Administration"],
  organization: ["Organization and access", "Manage teams, people, roles, and invitations.", "Administration"],
  experimental: ["Experimental delivery configuration", "An experimental, validation-only request flow. It is not part of observed mode and it does not deploy.", "Administration"],
};

function showConsolePage(page) {
  if (!Object.hasOwn(consolePages, page)) return;
  activeConsolePage = page;
  for (const element of document.querySelectorAll("[data-console-page]")) {
    element.classList.toggle("page-inactive", element.dataset.consolePage !== page);
  }
  for (const link of document.querySelectorAll("#console-navigation [data-page]")) {
    const selected = link.dataset.page === page;
    link.classList.toggle("is-active", selected);
    if (selected) link.setAttribute("aria-current", "page");
    else link.removeAttribute("aria-current");
  }
  byId("workspace-title").textContent = consolePages[page][0];
  byId("workspace-subtitle").textContent = consolePages[page][1];
  byId("workspace-eyebrow").textContent = consolePages[page][2];
  if (page === "experimental") void refreshExperimentalPickers();
  // Lets the router keep the address bar in step with the visible page.
  document.dispatchEvent(new CustomEvent("launchpad:page", { detail: page }));
}

function showView(id) {
  for (const viewId of views) byId(viewId).hidden = viewId !== id;
}

function showNotice(message, kind = "") {
  notice.textContent = message;
  notice.className = `notice${kind ? ` notice-${kind}` : ""}`;
  notice.hidden = !message;
}

function csrfToken() {
  const item = document.cookie.split(";").map((part) => part.trim()).find((part) => part.startsWith("launchpad_csrf="));
  return item ? decodeURIComponent(item.slice("launchpad_csrf=".length)) : "";
}

async function api(path, options = {}) {
  const headers = new Headers(options.headers || {});
  headers.set("Accept", "application/json");
  if (options.body !== undefined) {
    headers.set("Content-Type", "application/json");
    headers.set("X-CSRF-Token", csrfToken());
  }
  const response = await fetch(path, { ...options, headers, credentials: "same-origin", cache: "no-store" });
  const data = response.status === 204 ? null : await response.json().catch(() => null);
  if (!response.ok) {
    const error = new Error((data && data.error) || `Request failed (${response.status})`);
    error.status = response.status;
    throw error;
  }
  return data;
}

function formatDate(value) {
  if (!value) return "—";
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? "—" : new Intl.DateTimeFormat(undefined, { dateStyle: "medium" }).format(date);
}

function formatTimestamp(value) {
  if (!value) return "—";
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? "—" : new Intl.DateTimeFormat(undefined, { dateStyle: "medium", timeStyle: "short" }).format(date);
}

function newDeploymentIdempotencyKey() {
  const bytes = new Uint8Array(16);
  crypto.getRandomValues(bytes);
  return Array.from(bytes, (value) => value.toString(16).padStart(2, "0")).join("");
}

function createCell(text) {
  const cell = document.createElement("td");
  cell.textContent = text || "—";
  return cell;
}

function createPill(value) {
  const cell = document.createElement("td");
  const pill = document.createElement("span");
  const state = String(value || "unknown").toLowerCase();
  pill.className = `pill pill-${state}`;
  pill.textContent = state;
  cell.append(pill);
  return cell;
}

function renderPeople(users) {
  const body = byId("people-rows");
  body.replaceChildren();
  byId("people-empty").hidden = users.length !== 0;
  for (const user of users) {
    const row = document.createElement("tr");
    row.append(createCell(user.email));
    row.append(createCell(user.organization_role));
    row.append(createPill(user.status));
    body.append(row);
  }
  byId("people-count").textContent = String(users.length);
}

function renderInvitations(invitations) {
  const body = byId("invitation-rows");
  body.replaceChildren();
  byId("invitations-empty").hidden = invitations.length !== 0;
  const pending = invitations.filter((item) => item.status === "pending");
  byId("invitation-count").textContent = String(pending.length);

  for (const invitation of invitations) {
    const row = document.createElement("tr");
    row.append(createCell(invitation.email));
    row.append(createCell(invitation.organization_role));
    row.append(createPill(invitation.status));
    row.append(createCell(formatDate(invitation.expires_at)));
    const actions = document.createElement("td");
    if (invitation.status === "pending") {
      const revoke = document.createElement("button");
      revoke.className = "button button-small";
      revoke.type = "button";
      revoke.textContent = "Revoke";
      revoke.addEventListener("click", () => revokeInvitation(invitation.id, invitation.email));
      actions.append(revoke);
    }
    row.append(actions);
    body.append(row);
  }
}

function renderTeams(teams) {
  const body = byId("team-rows");
  body.replaceChildren();
  byId("teams-empty").hidden = teams.length !== 0;
  byId("team-count").textContent = String(teams.length);
  for (const team of teams) {
    const row = document.createElement("tr");
    row.append(createCell(team.name));
    row.append(createCell(team.slug));
    const actions = document.createElement("td");
    const manage = document.createElement("button");
    manage.className = "button button-small button-manage";
    manage.type = "button";
    manage.textContent = "Manage members";
    manage.addEventListener("click", () => openTeam(team));
    actions.append(manage);
    row.append(actions);
    body.append(row);
  }
}

function renderProjects(projects) {
  const body = byId("project-rows");
  body.replaceChildren();
  byId("projects-empty").hidden = projects.length !== 0;
  byId("project-count").textContent = String(projects.length);
  for (const project of projects) {
    const row = document.createElement("tr");
    row.append(createCell(project.name));
    row.append(createCell(project.slug));
    body.append(row);
  }
}

function renderServiceFormOptions(teams, projects, environments) {
  const teamSelect = byId("service-team");
  teamSelect.replaceChildren();
  const submit = byId("service-form").querySelector("button[type=submit]");
  byId("service-team-hint").hidden = teams.length !== 0;
  if (teams.length === 0) {
    const option = document.createElement("option");
    option.value = "";
    option.textContent = "Create a team first";
    teamSelect.append(option);
    teamSelect.disabled = true;
    submit.disabled = true;
  } else {
    teamSelect.disabled = false;
    submit.disabled = false;
    for (const team of teams) {
      const option = document.createElement("option");
      option.value = team.id;
      option.textContent = `${team.name} (${team.slug})`;
      teamSelect.append(option);
    }
  }

  const projectSelect = byId("service-project");
  projectSelect.replaceChildren();
  const noProject = document.createElement("option");
  noProject.value = "";
  noProject.textContent = "No project";
  projectSelect.append(noProject);
  for (const project of projects) {
    const option = document.createElement("option");
    option.value = project.id;
    option.textContent = `${project.name} (${project.slug})`;
    projectSelect.append(option);
  }

  const environmentSelect = byId("service-environments");
  environmentSelect.replaceChildren();
  for (const environment of environments) {
    const label = document.createElement("label");
    label.className = "environment-option";
    const checkbox = document.createElement("input");
    checkbox.type = "checkbox";
    checkbox.name = "environment_ids";
    checkbox.value = environment.id;
    checkbox.setAttribute("aria-label", `${environment.name} (${environment.slug})`);
    const text = document.createElement("span");
    text.textContent = `${environment.name} (${environment.slug})`;
    label.append(checkbox, text);
    environmentSelect.append(label);
  }
}

function renderServices(services, teams, projects, environments) {
  const body = byId("service-rows");
  body.replaceChildren();
  const teamNames = new Map(teams.map((team) => [team.id, team.name]));
  const projectNames = new Map(projects.map((project) => [project.id, project.name]));
  const environmentNames = new Map(environments.map((environment) => [environment.id, environment.name]));
  const query = byId("service-search").value.trim().toLocaleLowerCase();
  const teamFilter = byId("service-team-filter").value;
  const projectFilter = byId("service-project-filter").value;
  const environmentFilter = byId("service-environment-filter").value;
  const filteredServices = services.filter((service) => {
    if (teamFilter && service.owning_team_id !== teamFilter) return false;
    if (projectFilter && service.project_id !== projectFilter) return false;
    if (environmentFilter && !(service.environment_ids || []).includes(environmentFilter)) return false;
    const searchableValues = [
      service.name,
      service.slug,
      teamNames.get(service.owning_team_id),
      projectNames.get(service.project_id),
      ...(service.environment_ids || []).map((id) => environmentNames.get(id)),
    ];
    return searchableValues.some((value) => value?.toLocaleLowerCase().includes(query));
  });
  const sortValue = (service) => {
    switch (catalogSort.key) {
      case "slug": return service.slug;
      case "team": return teamNames.get(service.owning_team_id) || service.owning_team_id;
      case "project": return projectNames.get(service.project_id) || "";
      case "environment": return (service.environment_ids || []).map((id) => environmentNames.get(id) || id).join(", ");
      default: return service.name;
    }
  };
  filteredServices.sort((left, right) => {
    const result = sortValue(left).localeCompare(sortValue(right), undefined, { sensitivity: "base", numeric: true });
    return catalogSort.direction === "asc" ? result : -result;
  });
  updateCatalogSortHeaders();
  byId("services-empty").hidden = filteredServices.length !== 0;
  const hasFilters = Boolean(query || teamFilter || projectFilter || environmentFilter);
  byId("clear-service-filters").hidden = !hasFilters;
  byId("catalog-result-count").textContent = hasFilters
    ? `${filteredServices.length} of ${services.length} services`
    : `${services.length} ${services.length === 1 ? "service" : "services"}`;
  for (const service of filteredServices) {
    const row = document.createElement("tr");
    row.append(createCell(service.name));
    row.append(createCell(service.slug));
    row.append(createCell(teamNames.get(service.owning_team_id) || service.owning_team_id));
    row.append(createCell(service.project_id ? projectNames.get(service.project_id) || service.project_id : "—"));
    row.append(createCell((service.environment_ids || []).map((id) => environmentNames.get(id) || id).join(", ") || "—"));
    const actions = document.createElement("td");
    const releases = document.createElement("button");
    releases.className = "button button-small button-manage";
    releases.type = "button";
    releases.textContent = "Releases";
    releases.addEventListener("click", () => openServiceReleases(service));
    actions.append(releases);
    const repositories = document.createElement("button");
    repositories.className = "button button-small button-manage";
    repositories.type = "button";
    repositories.textContent = "Repositories";
    repositories.addEventListener("click", () => openServiceRepositories(service));
    actions.append(repositories);
    row.append(actions);
    body.append(row);
  }
}

function updateCatalogSortHeaders() {
  for (const button of document.querySelectorAll(".catalog-sort")) {
    const active = button.dataset.sortKey === catalogSort.key;
    const direction = active ? catalogSort.direction : "none";
    button.closest("th").setAttribute("aria-sort", direction === "asc" ? "ascending" : direction === "desc" ? "descending" : "none");
    button.querySelector("span").textContent = active ? (catalogSort.direction === "asc" ? "↑" : "↓") : "";
  }
}

function renderCatalogFilters(teams, projects, environments) {
  const definitions = [
    ["service-team-filter", teams, "All teams"],
    ["service-project-filter", projects, "All projects"],
    ["service-environment-filter", environments, "All environments"],
  ];
  for (const [id, items, allLabel] of definitions) {
    const select = byId(id);
    const currentValue = select.value;
    select.replaceChildren(new Option(allLabel, ""));
    for (const item of items) select.add(new Option(item.name, item.id));
    if (items.some((item) => item.id === currentValue)) select.value = currentValue;
  }
}

function renderReleases(releases) {
  const body = byId("release-rows");
  body.replaceChildren();
  byId("releases-empty").hidden = releases.length !== 0;
  const usersByID = new Map(organizationUsers.map((user) => [user.id, user]));
  for (const release of releases) {
    const row = document.createElement("tr");
    const sourcesCell = document.createElement("td");
    if (Array.isArray(release.sources) && release.sources.length > 0) {
      const list = document.createElement("ul");
      list.className = "release-source-list";
      for (const source of release.sources) {
        const item = document.createElement("li");
        const repository = document.createElement("span");
        repository.textContent = `${source.repository_url} · ${source.source_path}`;
        const commit = document.createElement("code");
        commit.textContent = source.commit;
        item.append(repository, commit);
        list.append(item);
      }
      sourcesCell.append(list);
    } else {
      sourcesCell.textContent = `Unattributed · ${release.source_commit || "commit unavailable"}`;
    }
    row.append(sourcesCell);
    row.append(createCell(releaseArtifactSummary(release)));
    row.append(createCell(usersByID.get(release.created_by)?.email || release.created_by));
    row.append(createCell(formatDate(release.created_at)));
    body.append(row);
  }
}

function renderReleaseSourceFields(repositories) {
  const fields = byId("release-source-fields");
  const legacy = byId("release-legacy-source-field");
  const help = byId("release-source-help");
  fields.replaceChildren();
  legacy.hidden = repositories.length !== 0;
  byId("release-source-commit").required = repositories.length === 0;
  help.hidden = repositories.length === 0;
  help.textContent = repositories.length === 0
    ? ""
    : "Enter one full commit hash for each linked repository and source directory.";
  for (const repository of repositories) {
    const field = document.createElement("div");
    field.className = "field";
    const label = document.createElement("label");
    const input = document.createElement("input");
    input.type = "text";
    input.minLength = 40;
    input.maxLength = 64;
    input.pattern = "([a-fA-F0-9]{40}|[a-fA-F0-9]{64})";
    input.autocomplete = "off";
    input.required = true;
    input.placeholder = "40 or 64 character commit hash";
    input.dataset.serviceRepositoryId = repository.id;
    const inputID = `release-source-${repository.id}`;
    input.id = inputID;
    label.htmlFor = inputID;
    label.textContent = `${repository.repository_url} · ${repository.source_path}`;
    field.append(label, input);
    fields.append(field);
  }
}

function releaseArtifactSummary(release) {
  if (release.image_digest) {
    return release.image_digest;
  }
  const artifacts = release.artifacts || [];
  return artifacts.length ? artifacts.map((artifact) => `${artifact.name} (${artifact.type})`).join(", ") : "No artifacts";
}

function renderDeploymentRequestOptions(service, releases) {
  const releaseSelect = byId("request-release");
  const environmentSelect = byId("request-environment");
  releaseSelect.replaceChildren();
  environmentSelect.replaceChildren();
  for (const release of releases) {
    // Only releases with a single OCI image can be requested; typed static or
    // multi-artifact releases are catalog records without an execution path.
    if (!release.image_digest) {
      continue;
    }
    const option = document.createElement("option");
    option.value = release.id;
    const revision = release.source_commit || release.sources?.[0]?.commit || release.id;
    option.textContent = `${revision.slice(0, 12)} · ${release.image_digest.slice(0, 24)}…`;
    releaseSelect.append(option);
  }
  const environmentsByID = new Map(organizationEnvironments.map((environment) => [environment.id, environment]));
  for (const environmentID of service.requestable_environment_ids || []) {
    const environment = environmentsByID.get(environmentID);
    const option = document.createElement("option");
    option.value = environmentID;
    option.textContent = environment ? `${environment.name} (${formatApprovalPolicy(environment.approval_policy)})` : environmentID;
    environmentSelect.append(option);
  }
  const enabled = releases.length > 0 && environmentSelect.options.length > 0;
  releaseSelect.disabled = releases.length === 0;
  environmentSelect.disabled = environmentSelect.options.length === 0;
  byId("deployment-request-form").querySelector("button[type=submit]").disabled = !enabled;
  byId("deployment-request-hint").hidden = enabled;
}

function renderDeploymentRequests(requests) {
  const body = byId("deployment-request-rows");
  body.replaceChildren();
  byId("deployment-requests-empty").hidden = requests.length !== 0;
  const environmentsByID = new Map(organizationEnvironments.map((environment) => [environment.id, environment]));
  const releasesByID = new Map((selectedService?.releases || []).map((release) => [release.id, release]));
  const usersByID = new Map(organizationUsers.map((user) => [user.id, user]));
  for (const request of requests) {
    const row = document.createElement("tr");
    row.append(createCell(environmentsByID.get(request.environment_id)?.name || request.environment_id));
    const release = releasesByID.get(request.release_id);
    row.append(createCell(release ? release.source_commit.slice(0, 12) : request.release_id));
    row.append(createCell(usersByID.get(request.requested_by)?.email || request.requested_by));
    row.append(createCell(request.approval_decision ? `${request.approval_decision} · ${usersByID.get(request.decided_by)?.email || request.decided_by}` : formatApprovalPolicy(request.approval_policy)));
    row.append(createCell(request.job_id ? request.job_id.slice(0, 12) : "—"));
    row.append(createPill(request.status));
    row.append(renderDeploymentAttemptHistory(request));
    const actions = document.createElement("td");
    if (request.can_approve) {
      for (const decision of ["approved", "rejected"]) {
        const button = document.createElement("button");
        button.className = decision === "approved" ? "button button-small button-save" : "button button-small";
        button.type = "button";
        button.textContent = decision === "approved" ? "Approve" : "Reject";
        button.addEventListener("click", () => recordApproval(request, decision, button));
        actions.append(button);
      }
    }
    row.append(actions);
    body.append(row);
  }
}

function renderDeploymentAttemptHistory(request) {
  const cell = document.createElement("td");
  const attempts = Array.isArray(request.attempts) ? request.attempts : [];
  if (!attempts.length) {
    cell.textContent = request.job_id ? "No attempts yet" : "No job queued";
    return cell;
  }
  const details = document.createElement("details");
  details.className = "job-history";
  const summary = document.createElement("summary");
  summary.textContent = `${attempts.length} ${attempts.length === 1 ? "attempt" : "attempts"}`;
  details.append(summary);
  const list = document.createElement("ol");
  list.className = "job-history-list";
  for (const attempt of attempts) {
    const item = document.createElement("li");
    item.className = "job-history-entry";
    const heading = document.createElement("strong");
    heading.textContent = `Attempt ${attempt.attempt}: ${attempt.status}`;
    item.append(heading);
    const timestamp = document.createElement("span");
    timestamp.textContent = `Started ${formatTimestamp(attempt.started_at)}`;
    item.append(timestamp);
    if (attempt.finished_at) {
      const finished = document.createElement("span");
      finished.textContent = ` · finished ${formatTimestamp(attempt.finished_at)}`;
      item.append(finished);
    }
    if (attempt.outcome_code) {
      const reason = document.createElement("span");
      reason.className = "job-history-reason";
      reason.textContent = formatOutcomeCode(attempt.outcome_code);
      item.append(reason);
    }
    list.append(item);
  }
  details.append(list);
  cell.append(details);
  return cell;
}

function formatOutcomeCode(code) {
  const labels = {
    cloud_execution_disabled: "Cloud execution is disabled",
    invalid_release_metadata: "Release metadata failed validation",
    invalid_job_lease: "The worker lease was invalid",
    worker_lease_expired: "The worker lease expired",
    attempt_limit_exceeded: "The attempt limit was reached",
    retryable_failure: "The worker reported a retryable failure",
    worker_failure: "The worker reported a failure",
  };
  return Object.prototype.hasOwnProperty.call(labels, code) ? labels[code] : String(code).replaceAll("_", " ");
}

// The release panel on the Services page: record a release and see the releases registered for a service.
async function openServiceReleases(service, preserveNotice = false) {
  selectedService = service;
  selectedService.releases = [];
  byId("service-repository-detail").hidden = true;
  byId("selected-service-name").textContent = `${service.name} releases`;
  byId("service-release-detail").hidden = false;
  if (!preserveNotice) showNotice("");
  try {
    const [releasesResult, repositoriesResult] = await Promise.all([
      api(`/v1/services/${encodeURIComponent(service.id)}/releases`),
      api(`/v1/services/${encodeURIComponent(service.id)}/repositories`),
    ]);
    const releases = Array.isArray(releasesResult) ? releasesResult : [];
    const repositories = Array.isArray(repositoriesResult) ? repositoriesResult : [];
    selectedService.repositories = repositories;
    selectedService.releases = releases;
    renderReleaseSourceFields(repositories);
    renderReleases(releases);
    byId("service-release-detail").scrollIntoView({ behavior: "smooth", block: "start" });
    return true;
  } catch (error) {
    showNotice(`Could not load ${service.name} releases: ${error.message}`, "error");
    return false;
  }
}

// The experimental, validation-only request panel. Separate from the release panel on purpose: it is not part of observed mode.
async function openExperimentalRequests(service, preserveNotice = false) {
  if (experimentalService?.id !== service.id) deploymentIdempotencyKey = newDeploymentIdempotencyKey();
  experimentalService = service;
  if (!preserveNotice) showNotice("");
  try {
    const [releasesResult, requestsResult] = await Promise.all([
      api(`/v1/services/${encodeURIComponent(service.id)}/releases`),
      api(`/v1/services/${encodeURIComponent(service.id)}/deployment-requests`),
    ]);
    const releases = Array.isArray(releasesResult) ? releasesResult : [];
    renderDeploymentRequestOptions(service, releases);
    renderDeploymentRequests(Array.isArray(requestsResult) ? requestsResult : []);
    return true;
  } catch (error) {
    showNotice(`Could not load ${service.name} requests: ${error.message}`, "error");
    return false;
  }
}

// The two pickers on the experimental page, filled from the server each time the page opens.
async function refreshExperimentalPickers() {
  try {
    const [services, environments] = await Promise.all([api("/v1/services"), api("/v1/environments")]);
    catalogServices = Array.isArray(services) ? services : catalogServices;
    if (Array.isArray(environments)) organizationEnvironments = environments;
  } catch {
    return; // keep the lists from sign-in; a failure here must not break the page
  }
  fillPicker(byId("experimental-service"), "Choose a service", catalogServices.map((x) => [x.id, x.name]), experimentalService?.id);
  fillPicker(byId("experimental-environment"), "Choose an environment", organizationEnvironments.map((x) => [x.id, x.name]), selectedEnvironment?.id);
}

function fillPicker(select, placeholder, entries, selectedId) {
  select.replaceChildren(new Option(placeholder, ""));
  for (const [id, name] of entries) select.append(new Option(name, id));
  select.value = selectedId && entries.some(([id]) => id === selectedId) ? selectedId : "";
}

// Hides the panels that belong to one service, so they do not follow the person to another page or service.
function closeServicePanels() {
  byId("service-release-detail").hidden = true;
  byId("service-repository-detail").hidden = true;
}

// Called by the Services page for administrators: opens one of the legacy administrative panels below it.
function openServiceAdminPanel(panel, service) {
  const target = { id: service.id, name: service.name };
  if (panel === "releases") return openServiceReleases(target);
  if (panel === "repositories") return openServiceRepositories(target);
  return Promise.resolve(false);
}

function renderServiceRepositories(links) {
  const body = byId("service-repository-rows");
  body.replaceChildren();
  byId("service-repositories-empty").hidden = links.length !== 0;
  for (const link of links) {
    const row = document.createElement("tr");
    const urlCell = document.createElement("td");
    const anchor = document.createElement("a");
    anchor.href = link.repository_url;
    anchor.textContent = link.repository_url;
    anchor.target = "_blank";
    anchor.rel = "noopener noreferrer";
    urlCell.append(anchor);
    row.append(urlCell, createCell(link.source_path));
    const verificationCell = document.createElement("td");
    if (link.verified_at) {
      verificationCell.textContent = `Verified ${formatDate(link.verified_at)} · ${link.provider || "provider"}${link.default_branch ? ` · ${link.default_branch}` : ""}`;
    } else {
      verificationCell.textContent = "Not verified";
    }
    row.append(verificationCell);
    const actionCell = document.createElement("td");
    const verify = document.createElement("button");
    verify.className = "button button-small button-manage";
    verify.type = "button";
    verify.textContent = "Verify";
    verify.addEventListener("click", () => verifyServiceRepository(link, verify));
    const unlink = document.createElement("button");
    unlink.className = "button button-small button-manage";
    unlink.type = "button";
    unlink.textContent = "Unlink";
    unlink.addEventListener("click", () => unlinkServiceRepository(link, unlink));
    actionCell.append(verify, unlink);
    row.append(actionCell);
    body.append(row);
  }
}

async function verifyServiceRepository(link, button) {
  button.disabled = true;
  try {
    await api(`/v1/services/${encodeURIComponent(selectedRepositoryService.id)}/repositories/${encodeURIComponent(link.id)}/verify`, { method: "POST" });
    if (await openServiceRepositories(selectedRepositoryService, true)) showNotice("Repository and source directory verified.", "success");
  } catch (error) {
    const messages = {
      source_control_not_configured: "GitHub verification is not configured on this server.",
      unsupported_repository_host: "Verification currently supports GitHub HTTPS repositories.",
      repository_unavailable: "GitHub could not access this repository. Check the app installation and repository selection.",
      repository_source_path_unavailable: "The source directory was not found on the repository default branch.",
      repository_commit_unavailable: "That commit could not be found in the repository.",
      source_control_provider_unavailable: "GitHub could not be reached. Try again shortly.",
    };
    showNotice(`Could not verify repository: ${messages[error.message] || error.message}`, "error");
    button.disabled = false;
  }
}

async function openServiceRepositories(service, preserveNotice = false) {
  selectedRepositoryService = service;
  byId("service-release-detail").hidden = true;
  byId("selected-repository-service-name").textContent = `${service.name} repositories`;
  byId("service-repository-detail").hidden = false;
  if (!preserveNotice) showNotice("");
  try {
    const links = await api(`/v1/services/${encodeURIComponent(service.id)}/repositories`);
    renderServiceRepositories(Array.isArray(links) ? links : []);
    byId("service-repository-detail").scrollIntoView({ behavior: "smooth", block: "start" });
    return true;
  } catch (error) {
    showNotice(`Could not load ${service.name} repositories: ${error.message}`, "error");
    return false;
  }
}

async function createServiceRepository(event) {
  event.preventDefault();
  if (!selectedRepositoryService) return;
  const form = byId("service-repository-form");
  const submit = form.querySelector("button[type=submit]");
  submit.disabled = true;
  try {
    await api(`/v1/services/${encodeURIComponent(selectedRepositoryService.id)}/repositories`, {
      method: "POST",
      body: JSON.stringify({
        repository_url: byId("repository-url").value.trim(),
        source_path: byId("repository-source-path").value.trim(),
      }),
    });
    form.reset();
    if (await openServiceRepositories(selectedRepositoryService, true)) showNotice("Repository linked to service.", "success");
  } catch (error) {
    showNotice(`Could not link repository: ${error.message}`, "error");
  } finally {
    submit.disabled = false;
  }
}

async function unlinkServiceRepository(link, button) {
  button.disabled = true;
  try {
    await api(`/v1/services/${encodeURIComponent(selectedRepositoryService.id)}/repositories/${encodeURIComponent(link.id)}`, { method: "DELETE" });
    if (await openServiceRepositories(selectedRepositoryService, true)) showNotice("Repository unlinked from service.", "success");
  } catch (error) {
    showNotice(`Could not unlink repository: ${error.message}`, "error");
    button.disabled = false;
  }
}

async function createDeploymentRequest(event) {
  event.preventDefault();
  if (!experimentalService) return;
  const form = byId("deployment-request-form");
  const submit = form.querySelector("button[type=submit]");
  submit.disabled = true;
  try {
    const request = await api(`/v1/services/${encodeURIComponent(experimentalService.id)}/deployment-requests`, {
      method: "POST",
      headers: { "Idempotency-Key": deploymentIdempotencyKey },
      body: JSON.stringify({
        release_id: byId("request-release").value,
        environment_id: byId("request-environment").value,
      }),
    });
    deploymentIdempotencyKey = newDeploymentIdempotencyKey();
    showNotice(`Deployment request recorded (${request.status}). No deployment was started.`, "success");
    await openExperimentalRequests(experimentalService, true);
  } catch (error) {
    showNotice(`Could not create deployment request: ${error.message}`, "error");
  } finally {
    submit.disabled = byId("request-release").disabled || byId("request-environment").disabled;
  }
}

async function recordApproval(request, decision, button) {
  const description = decision === "approved" ? "approve" : "reject";
  if (!window.confirm(`Are you sure you want to ${description} this deployment request? The decision will be recorded and will not start a deployment.`)) return;
  button.disabled = true;
  try {
    await api(`/v1/deployment-requests/${encodeURIComponent(request.id)}/approval`, {
      method: "POST",
      body: JSON.stringify({ decision }),
    });
    if (await openExperimentalRequests(experimentalService, true)) {
      showNotice(decision === "approved"
        ? "Request approved and queued. No worker has run it; no deployment was started."
        : "Deployment request rejected. No deployment was started.", "success");
    }
  } catch (error) {
    showNotice(`Could not ${description} deployment request: ${error.message}`, "error");
    button.disabled = false;
  }
}

async function createRelease(event) {
  event.preventDefault();
  if (!selectedService) return;
  const form = byId("release-form");
  const submit = form.querySelector("button[type=submit]");
  submit.disabled = true;
  try {
    await api(`/v1/services/${encodeURIComponent(selectedService.id)}/releases`, {
      method: "POST",
      body: JSON.stringify({
        ...(selectedService.repositories.length === 0
          ? { source_commit: byId("release-source-commit").value.trim() }
          : { sources: [...byId("release-source-fields").querySelectorAll("input")].map((input) => ({
            service_repository_id: input.dataset.serviceRepositoryId,
            commit: input.value.trim(),
          })) }),
        image_digest: byId("release-image-digest").value.trim(),
      }),
    });
    form.reset();
    if (await openServiceReleases(selectedService, true)) showNotice("Release reference recorded. No image was built or deployed.", "success");
  } catch (error) {
    const message = error.message === "invalid_release_sources"
      ? "Enter one commit for every repository linked to this service."
      : error.message;
    showNotice(`Could not record release: ${message}`, "error");
  } finally {
    submit.disabled = false;
  }
}

function formatApprovalPolicy(policy) {
  switch (policy) {
    case "required_by_different_user": return "Approval from another person";
    case "required": return "Approval required";
    case "not_required": return "No approval required";
    default: return policy || "Unknown";
  }
}

function renderEnvironments(environments) {
  const body = byId("environment-rows");
  body.replaceChildren();
  byId("environments-empty").hidden = environments.length !== 0;
  byId("environment-count").textContent = String(environments.length);
  for (const environment of environments) {
    const row = document.createElement("tr");
    row.append(createCell(environment.name));
    row.append(createCell(environment.slug));
    row.append(createCell(formatApprovalPolicy(environment.approval_policy)));
    const actions = document.createElement("td");
    const manage = document.createElement("button");
    manage.className = "button button-small button-manage";
    manage.type = "button";
    manage.textContent = "Experimental access";
    manage.addEventListener("click", () => {
      showConsolePage("experimental");
      void openEnvironmentGrants(environment);
    });
    actions.append(manage);
    row.append(actions);
    body.append(row);
  }
}

function formatCapability(capability) {
  switch (capability) {
    case "deployment.request": return "Request deployment";
    case "deployment.approve": return "Approve deployment";
    case "logs.read": return "Read logs";
    case "secrets.use": return "Use secrets";
    default: return capability || "Unknown";
  }
}

function renderGrantPrincipalOptions() {
  const kind = byId("grant-principal-kind").value;
  const principalSelect = byId("grant-principal");
  const submit = byId("environment-grant-form").querySelector("button[type=submit]");
  const principals = kind === "team"
    ? organizationTeams.map((team) => [team.id, `${team.name} (${team.slug})`])
    : organizationUsers
      .filter((user) => user.status === "active" && user.membership_status === "active")
      .map((user) => [user.id, user.email || user.id]);
  principalSelect.replaceChildren();
  if (principals.length === 0) {
    const option = document.createElement("option");
    option.value = "";
    option.textContent = kind === "team" ? "No teams available" : "No active people available";
    principalSelect.append(option);
    principalSelect.disabled = true;
    submit.disabled = true;
    return;
  }
  principalSelect.disabled = false;
  submit.disabled = false;
  for (const [id, label] of principals) {
    const option = document.createElement("option");
    option.value = id;
    option.textContent = label;
    principalSelect.append(option);
  }
}

function renderEnvironmentGrants(environment, grants) {
  const body = byId("environment-grant-rows");
  body.replaceChildren();
  byId("environment-grants-empty").hidden = grants.length !== 0;
  const usersByID = new Map(organizationUsers.map((user) => [user.id, user]));
  const teamsByID = new Map(organizationTeams.map((team) => [team.id, team]));
  for (const grant of grants) {
    const row = document.createElement("tr");
    let principalLabel = grant.principal.user_id;
    if (grant.principal.kind === "team") {
      const team = teamsByID.get(grant.principal.team_id);
      principalLabel = team ? team.name : grant.principal.team_id;
    } else {
      const user = usersByID.get(grant.principal.user_id);
      principalLabel = user?.email || grant.principal.user_id;
    }
    row.append(createCell(principalLabel));
    row.append(createCell(formatCapability(grant.capability)));
    row.append(createCell(formatDate(grant.granted_at)));
    row.append(createPill(grant.revoked_at ? "revoked" : "active"));
    const actionCell = document.createElement("td");
    if (!grant.revoked_at) {
      const revoke = document.createElement("button");
      revoke.className = "button button-small";
      revoke.type = "button";
      revoke.textContent = "Revoke";
      revoke.addEventListener("click", () => revokeEnvironmentGrant(environment, grant, principalLabel));
      actionCell.append(revoke);
    }
    row.append(actionCell);
    body.append(row);
  }
}

async function openEnvironmentGrants(environment, preserveNotice = false) {
  selectedEnvironment = environment;
  byId("selected-environment-name").textContent = environment.name;
  byId("environment-grant-detail").hidden = false;
  renderGrantPrincipalOptions();
  if (!preserveNotice) showNotice("");
  try {
    const grants = await api(`/v1/environments/${encodeURIComponent(environment.id)}/grants`);
    renderEnvironmentGrants(environment, Array.isArray(grants) ? grants : []);
    byId("environment-grant-detail").scrollIntoView({ behavior: "smooth", block: "start" });
    return true;
  } catch (error) {
    showNotice(`Could not load access for ${environment.name}: ${error.message}`, "error");
    return false;
  }
}

async function addEnvironmentGrant(event) {
  event.preventDefault();
  if (!selectedEnvironment) return;
  const submit = byId("environment-grant-form").querySelector("button[type=submit]");
  const principalKind = byId("grant-principal-kind").value;
  const principalID = byId("grant-principal").value;
  if (!principalID) return;
  submit.disabled = true;
  const principal = principalKind === "team" ? { team_id: principalID } : { user_id: principalID };
  try {
    await api(`/v1/environments/${encodeURIComponent(selectedEnvironment.id)}/grants`, {
      method: "POST",
      body: JSON.stringify({ ...principal, capability: byId("grant-capability").value }),
    });
    if (await openEnvironmentGrants(selectedEnvironment, true)) showNotice("Environment capability granted.", "success");
  } catch (error) {
    showNotice(`Could not grant environment capability: ${error.message}`, "error");
  } finally {
    submit.disabled = !byId("grant-principal").value;
  }
}

async function revokeEnvironmentGrant(environment, grant, principalLabel) {
  const capability = formatCapability(grant.capability);
  if (!window.confirm(`Revoke ${capability} for ${principalLabel} in ${environment.name}? Their access will change on their next API request.`)) return;
  try {
    await api(`/v1/environments/${encodeURIComponent(environment.id)}/grants/${encodeURIComponent(grant.id)}`, {
      method: "DELETE",
      body: "{}",
    });
    if (await openEnvironmentGrants(environment, true)) showNotice("Environment grant revoked.", "success");
  } catch (error) {
    showNotice(`Could not revoke environment grant: ${error.message}`, "error");
  }
}

function makeSelect(options, selected, label) {
  const select = document.createElement("select");
  select.setAttribute("aria-label", label);
  for (const [value, text] of options) {
    const option = document.createElement("option");
    option.value = value;
    option.textContent = text;
    option.selected = value === selected;
    select.append(option);
  }
  return select;
}

function renderTeamMembers(team, members) {
  const body = byId("team-member-rows");
  body.replaceChildren();
  byId("team-members-empty").hidden = members.length !== 0;
  const memberIDs = new Set(members.map((member) => member.user_id));
  const available = organizationUsers.filter((user) => user.status === "active" && user.membership_status === "active" && !memberIDs.has(user.id));
  const userSelect = byId("team-member-user");
  userSelect.replaceChildren();
  if (available.length === 0) {
    const option = document.createElement("option");
    option.value = "";
    option.textContent = "No eligible organization members";
    userSelect.append(option);
    userSelect.disabled = true;
    byId("team-member-form").querySelector("button[type=submit]").disabled = true;
  } else {
    userSelect.disabled = false;
    byId("team-member-form").querySelector("button[type=submit]").disabled = false;
    for (const user of available) {
      const option = document.createElement("option");
      option.value = user.id;
      option.textContent = user.email || user.id;
      userSelect.append(option);
    }
  }

  for (const member of members) {
    const row = document.createElement("tr");
    row.append(createCell(member.email || member.user_id));
    row.append(createPill(member.user_status));
    const roleCell = document.createElement("td");
    const role = makeSelect([["owner", "Owner"], ["developer", "Developer"], ["viewer", "Viewer"]], member.role, `Team role for ${member.email || member.user_id}`);
    roleCell.append(role);
    row.append(roleCell);
    const statusCell = document.createElement("td");
    const status = makeSelect([["active", "Active"], ["suspended", "Suspended"]], member.membership_status, `Membership state for ${member.email || member.user_id}`);
    statusCell.append(status);
    row.append(statusCell);
    const actionCell = document.createElement("td");
    const save = document.createElement("button");
    save.className = "button button-small button-save";
    save.type = "button";
    save.textContent = "Save";
    save.addEventListener("click", () => updateTeamMember(team, member, role.value, status.value, save));
    actionCell.append(save);
    row.append(actionCell);
    body.append(row);
  }
}

async function openTeam(team, preserveNotice = false) {
  selectedTeam = team;
  byId("selected-team-name").textContent = team.name;
  byId("team-detail").hidden = false;
  if (!preserveNotice) showNotice("");
  try {
    const members = await api(`/v1/teams/${encodeURIComponent(team.id)}/members`);
    renderTeamMembers(team, Array.isArray(members) ? members : []);
    byId("team-detail").scrollIntoView({ behavior: "smooth", block: "start" });
    return true;
  } catch (error) {
    showNotice(`Could not load ${team.name} members: ${error.message}`, "error");
    return false;
  }
}

async function updateTeamMember(team, member, role, status, button) {
  button.disabled = true;
  try {
    await api(`/v1/teams/${encodeURIComponent(team.id)}/members/${encodeURIComponent(member.user_id)}`, {
      method: "PUT",
      body: JSON.stringify({ role, status }),
    });
    if (await openTeam(team, true)) showNotice("Team membership updated.", "success");
  } catch (error) {
    showNotice(`Could not update team membership: ${error.message}`, "error");
    button.disabled = false;
  }
}

async function loadAdminView() {
  try {
    const [usersResult, invitationsResult, teamsResult, projectsResult, servicesResult, environmentsResult] = await Promise.all([
      api("/v1/users"), api("/v1/invitations"), api("/v1/teams"), api("/v1/projects"), api("/v1/services"), api("/v1/environments"),
    ]);
    organizationUsers = Array.isArray(usersResult) ? usersResult : [];
    const teams = Array.isArray(teamsResult) ? teamsResult : [];
    organizationTeams = teams;
    const projects = Array.isArray(projectsResult) ? projectsResult : [];
    const environments = Array.isArray(environmentsResult) ? environmentsResult : [];
    organizationEnvironments = environments;
    renderPeople(Array.isArray(usersResult) ? usersResult : []);
    renderInvitations(Array.isArray(invitationsResult) ? invitationsResult : []);
    renderTeams(teams);
    renderProjects(projects);
    renderServiceFormOptions(teams, projects, environments);
    renderCatalogFilters(teams, projects, environments);
    catalogServices = Array.isArray(servicesResult) ? servicesResult : [];
    catalogTeams = teams;
    catalogProjects = projects;
    catalogEnvironments = environments;
    renderServices(catalogServices, catalogTeams, catalogProjects, catalogEnvironments);
    renderEnvironments(environments);
    showView("admin-view");
    byId("console-navigation").hidden = false;
    showConsolePage(activeConsolePage);
    byId("account-actions").hidden = false;
  } catch (error) {
    if (error.status === 401) {
      byId("console-navigation").hidden = true;
      showView("access-view");
      byId("account-actions").hidden = false;
      return;
    }
    if (error.status === 403) {
      byId("console-navigation").hidden = true;
      showView("member-view");
      byId("account-actions").hidden = false;
      return;
    }
    showNotice(`Could not load organization access: ${error.message}`, "error");
  }
}

async function createInvitation(event) {
  event.preventDefault();
  const submit = byId("invite-form").querySelector("button[type=submit]");
  submit.disabled = true;
  showNotice("");
  byId("token-result").hidden = true;
  try {
    const invitation = await api("/v1/invitations", {
      method: "POST",
      body: JSON.stringify({ email: byId("invite-email").value.trim(), organization_role: byId("invite-role").value }),
    });
    byId("invite-form").reset();
    byId("created-token").value = invitation.acceptance_token;
    byId("copy-status").textContent = "";
    byId("token-result").hidden = false;
    showNotice("Invitation created. Copy the token now; it will not be shown again.", "success");
    await loadAdminView();
    byId("token-result").hidden = false;
  } catch (error) {
    showNotice(`Could not create invitation: ${error.message}`, "error");
  } finally {
    submit.disabled = false;
  }
}

async function revokeInvitation(id, email) {
  if (!window.confirm(`Revoke the invitation for ${email}? The invitation token will stop working.`)) return;
  try {
    await api(`/v1/invitations/${encodeURIComponent(id)}`, { method: "DELETE", body: "{}" });
    showNotice("Invitation revoked.", "success");
    await loadAdminView();
  } catch (error) {
    showNotice(`Could not revoke invitation: ${error.message}`, "error");
  }
}

async function acceptInvitation(event) {
  event.preventDefault();
  const submit = byId("accept-form").querySelector("button[type=submit]");
  submit.disabled = true;
  showNotice("");
  try {
    await api("/v1/invitations/accept", {
      method: "POST",
      body: JSON.stringify({ token: byId("acceptance-token").value.trim() }),
    });
    byId("accept-form").reset();
    // The shell (src/app.ts) re-detects the account's role and shows the right
    // experience, including for members, who cannot use the administrator loader.
    document.dispatchEvent(new CustomEvent("launchpad:session-changed", { detail: { notice: "Invitation accepted. Your Launchpad account is ready." } }));
  } catch (error) {
    showNotice(`Could not accept invitation: ${error.message}`, "error");
  } finally {
    submit.disabled = false;
  }
}

async function createTeam(event) {
  event.preventDefault();
  const form = byId("team-form");
  const submit = form.querySelector("button[type=submit]");
  submit.disabled = true;
  try {
    const team = await api("/v1/teams", {
      method: "POST",
      body: JSON.stringify({ name: byId("team-name").value.trim(), slug: byId("team-slug").value.trim() }),
    });
    form.reset();
    showNotice(`Team ${team.name} created. Assign at least one active owner.`, "success");
    await loadAdminView();
    await openTeam(team, true);
  } catch (error) {
    showNotice(`Could not create team: ${error.message}`, "error");
  } finally {
    submit.disabled = false;
  }
}

async function createProject(event) {
  event.preventDefault();
  const form = byId("project-form");
  const submit = form.querySelector("button[type=submit]");
  submit.disabled = true;
  try {
    const project = await api("/v1/projects", {
      method: "POST",
      body: JSON.stringify({ name: byId("project-name").value.trim(), slug: byId("project-slug").value.trim() }),
    });
    form.reset();
    showNotice(`Project ${project.name} created.`, "success");
    await loadAdminView();
  } catch (error) {
    showNotice(`Could not create project: ${error.message}`, "error");
  } finally {
    submit.disabled = false;
  }
}

async function createService(event) {
  event.preventDefault();
  const form = byId("service-form");
  const submit = form.querySelector("button[type=submit]");
  submit.disabled = true;
  try {
    const service = await api("/v1/services", {
      method: "POST",
      body: JSON.stringify({
        name: byId("service-name").value.trim(),
        slug: byId("service-slug").value.trim(),
        owning_team_id: byId("service-team").value,
        project_id: byId("service-project").value,
        environment_ids: Array.from(byId("service-environments").querySelectorAll("input:checked"), (checkbox) => checkbox.value),
      }),
    });
    form.reset();
    showNotice(`Service ${service.name} registered. No deployment was started.`, "success");
    await loadAdminView();
  } catch (error) {
    showNotice(`Could not register service: ${error.message}`, "error");
  } finally {
    submit.disabled = byId("service-team").disabled;
  }
}

async function createEnvironment(event) {
  event.preventDefault();
  const form = byId("environment-form");
  const submit = form.querySelector("button[type=submit]");
  submit.disabled = true;
  try {
    const environment = await api("/v1/environments", {
      method: "POST",
      body: JSON.stringify({
        name: byId("environment-name").value.trim(),
        slug: byId("environment-slug").value.trim(),
        approval_policy: byId("environment-policy").value,
      }),
    });
    form.reset();
    showNotice(`Environment ${environment.name} created. No infrastructure was provisioned.`, "success");
    await loadAdminView();
  } catch (error) {
    showNotice(`Could not create environment: ${error.message}`, "error");
  } finally {
    submit.disabled = false;
  }
}

async function addTeamMember(event) {
  event.preventDefault();
  if (!selectedTeam) return;
  const form = byId("team-member-form");
  const submit = form.querySelector("button[type=submit]");
  const userID = byId("team-member-user").value;
  if (!userID) return;
  submit.disabled = true;
  try {
    await api(`/v1/teams/${encodeURIComponent(selectedTeam.id)}/members/${encodeURIComponent(userID)}`, {
      method: "PUT",
      body: JSON.stringify({ role: byId("team-member-role").value, status: "active" }),
    });
    if (await openTeam(selectedTeam, true)) showNotice("Member added to the team.", "success");
  } catch (error) {
    showNotice(`Could not add team member: ${error.message}`, "error");
  } finally {
    submit.disabled = !byId("team-member-user").value;
  }
}

async function copyToken() {
  const token = byId("created-token").value;
  try {
    await navigator.clipboard.writeText(token);
    byId("copy-status").textContent = "Copied. Share it only with the invited person.";
  } catch {
    byId("created-token").focus();
    byId("created-token").select();
    byId("copy-status").textContent = "Select and copy the token above.";
  }
}

async function signOut() {
  const button = byId("sign-out");
  button.disabled = true;
  try {
    const data = await api("/auth/logout", { method: "POST", headers: { Accept: "application/json" }, body: "{}" });
    window.location.assign(data.redirect_url || "/console/");
  } catch (error) {
    showNotice(`Could not sign out: ${error.message}`, "error");
    button.disabled = false;
  }
}

byId("invite-form").addEventListener("submit", createInvitation);
byId("team-form").addEventListener("submit", createTeam);
byId("project-form").addEventListener("submit", createProject);
byId("service-form").addEventListener("submit", createService);
for (const id of ["service-search", "service-team-filter", "service-project-filter", "service-environment-filter"]) {
  byId(id).addEventListener(id === "service-search" ? "input" : "change", () => {
    renderServices(catalogServices, catalogTeams, catalogProjects, catalogEnvironments);
  });
}
byId("clear-service-filters").addEventListener("click", () => {
  byId("service-search").value = "";
  byId("service-team-filter").value = "";
  byId("service-project-filter").value = "";
  byId("service-environment-filter").value = "";
  renderServices(catalogServices, catalogTeams, catalogProjects, catalogEnvironments);
});
byId("service-rows").closest("table").querySelector("thead").addEventListener("click", (event) => {
  const button = event.target.closest(".catalog-sort");
  if (!button) return;
  const key = button.dataset.sortKey;
  catalogSort = {
    key,
    direction: catalogSort.key === key && catalogSort.direction === "asc" ? "desc" : "asc",
  };
  renderServices(catalogServices, catalogTeams, catalogProjects, catalogEnvironments);
});
byId("environment-form").addEventListener("submit", createEnvironment);
byId("environment-grant-form").addEventListener("submit", addEnvironmentGrant);
byId("release-form").addEventListener("submit", createRelease);
byId("service-repository-form").addEventListener("submit", createServiceRepository);
byId("deployment-request-form").addEventListener("submit", createDeploymentRequest);
byId("grant-principal-kind").addEventListener("change", renderGrantPrincipalOptions);
byId("team-member-form").addEventListener("submit", addTeamMember);
byId("close-team-detail").addEventListener("click", () => { byId("team-detail").hidden = true; });
byId("close-environment-grants").addEventListener("click", () => { byId("environment-grant-detail").hidden = true; });
byId("close-service-releases").addEventListener("click", () => { byId("service-release-detail").hidden = true; });
byId("experimental-service").addEventListener("change", (event) => {
  const service = catalogServices.find((x) => x.id === event.target.value);
  if (service) void openExperimentalRequests(service);
  else experimentalService = null;
});
byId("experimental-environment").addEventListener("change", (event) => {
  const environment = organizationEnvironments.find((x) => x.id === event.target.value);
  if (environment) void openEnvironmentGrants(environment);
  else byId("environment-grant-detail").hidden = true;
});
byId("close-service-repositories").addEventListener("click", () => { byId("service-repository-detail").hidden = true; });
byId("accept-form").addEventListener("submit", acceptInvitation);
byId("copy-token").addEventListener("click", copyToken);
byId("sign-out").addEventListener("click", signOut);
byId("refresh").addEventListener("click", loadAdminView);
byId("console-navigation").addEventListener("click", (event) => {
  const link = event.target.closest("[data-page]");
  if (!link) return;
  // The link's address is the router's; a plain click is handled here, a modified click opens it normally.
  if (event.ctrlKey || event.metaKey || event.shiftKey || event.altKey || event.button !== 0) return;
  event.preventDefault();
  showConsolePage(link.dataset.page);
});
document.querySelectorAll("[data-open-page]").forEach((button) => {
  button.addEventListener("click", () => showConsolePage(button.dataset.openPage));
});

// The console shell (src/main.ts) decides what to show after sign-in and calls
// loadAdminView only for organization administrators.
export { closeServicePanels, loadAdminView, openServiceAdminPanel, showConsolePage, showNotice, showView };

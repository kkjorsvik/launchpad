const byId = (id) => document.getElementById(id);

const views = ["login-view", "access-view", "member-view", "admin-view"];
const notice = byId("notice");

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

async function loadAdminView() {
  try {
    const [usersResult, invitationsResult] = await Promise.all([api("/v1/users"), api("/v1/invitations")]);
    renderPeople(Array.isArray(usersResult) ? usersResult : []);
    renderInvitations(Array.isArray(invitationsResult) ? invitationsResult : []);
    showView("admin-view");
    byId("account-actions").hidden = false;
  } catch (error) {
    if (error.status === 401) {
      showView("access-view");
      byId("account-actions").hidden = false;
      return;
    }
    if (error.status === 403) {
      showView("member-view");
      byId("account-actions").hidden = false;
      return;
    }
    showNotice(`Could not load organization access: ${error.message}`, "error");
  }
}

async function initialize() {
  showView(null);
  byId("account-actions").hidden = true;
  showNotice("Checking your sign-in…");
  try {
    await api("/auth/session");
    showNotice("");
    byId("account-actions").hidden = false;
    await loadAdminView();
  } catch (error) {
    if (error.status === 401) {
      byId("account-actions").hidden = true;
      showNotice("");
      showView("login-view");
      return;
    }
    showNotice(`Could not verify your sign-in: ${error.message}`, "error");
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
    showNotice("Invitation accepted. Your Launchpad account is ready.", "success");
    await loadAdminView();
  } catch (error) {
    showNotice(`Could not accept invitation: ${error.message}`, "error");
  } finally {
    submit.disabled = false;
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
byId("accept-form").addEventListener("submit", acceptInvitation);
byId("copy-token").addEventListener("click", copyToken);
byId("sign-out").addEventListener("click", signOut);
byId("refresh").addEventListener("click", loadAdminView);
void initialize();

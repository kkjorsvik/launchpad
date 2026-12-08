// A small HTTP client for the demonstration tooling: browser-style sign-in through the throwaway Keycloak, and calls to
// Launchpad's public API as a signed-in administrator or as a machine identity. Node 22+, no dependencies.
// Only ever point it at the disposable stack that demo.sh starts on loopback.
import fs from "node:fs";
import path from "node:path";

/** Parse `Set-Cookie` header values into a name -> value map (attributes are ignored). */
export function parseSetCookies(values) {
  const jar = {};
  for (const line of values) {
    const pair = line.split(";", 1)[0] ?? "";
    const at = pair.indexOf("=");
    if (at > 0) jar[pair.slice(0, at).trim()] = pair.slice(at + 1).trim();
  }
  return jar;
}

export function cookieHeader(jar) {
  return Object.entries(jar).map(([k, v]) => `${k}=${v}`).join("; ");
}

/** The first form action on a Keycloak login page (HTML-escaped ampersands decoded). */
export function formAction(html) {
  const match = /<form[^>]*\saction="([^"]*)"/.exec(html);
  if (!match) throw new Error("no login form found on the identity provider page");
  return match[1].replaceAll("&amp;", "&");
}

/** Read KEY=VALUE lines (as written for docker compose --env-file). Ignores blanks and comments. */
export function readEnvFile(file) {
  const out = {};
  for (const line of fs.readFileSync(file, "utf8").split("\n")) {
    const m = /^([A-Za-z_][A-Za-z0-9_]*)=(.*)$/.exec(line.trim());
    if (m) out[m[1]] = m[2];
  }
  return out;
}

/** Everything a tool needs to find a running demonstration stack: read from the state directory demo.sh keeps. */
export function loadState(stateDir) {
  const env = readEnvFile(path.join(stateDir, "demo.env"));
  const read = (name, fallback) => {
    const file = path.join(stateDir, name);
    return fs.existsSync(file) ? JSON.parse(fs.readFileSync(file, "utf8")) : fallback;
  };
  return {
    dir: stateDir,
    env,
    base: `http://127.0.0.1:${env.LAUNCHPAD_PUBLISH_PORT}`,
    keycloak: `http://127.0.0.1:${env.KC_INTEROP_PORT}`,
    passwords: read("passwords.json", {}),
    read,
    write(name, value) {
      const file = path.join(stateDir, name);
      fs.writeFileSync(file, JSON.stringify(value, null, 2) + "\n", { mode: 0o600 });
    },
  };
}

async function send(method, url, { headers = {}, body } = {}) {
  const res = await fetch(url, { method, headers, body, redirect: "manual" });
  return res;
}

/** Sign in as a Keycloak user the way a browser does and return the Launchpad session cookies. */
export async function signIn(state, username) {
  const password = state.passwords[username];
  if (!password) throw new Error(`no generated password for ${username}`);
  const start = await send("GET", `${state.base}/auth/login?return_to=%2Fauth%2Fsession`);
  const authUrl = start.headers.get("location");
  if (!authUrl) throw new Error(`login did not redirect (${start.status})`);
  const lp = parseSetCookies(start.headers.getSetCookie());
  const page = await send("GET", authUrl);
  const kc = parseSetCookies(page.headers.getSetCookie());
  const action = formAction(await page.text());
  const posted = await send("POST", action, {
    headers: { "content-type": "application/x-www-form-urlencoded", cookie: cookieHeader(kc) },
    body: new URLSearchParams({ username, password }),
  });
  const callback = posted.headers.get("location");
  if (!callback) throw new Error(`the identity provider refused ${username}'s sign-in (${posted.status})`);
  const done = await send("GET", callback, { headers: { cookie: cookieHeader(lp) } });
  const session = { ...parseSetCookies(done.headers.getSetCookie()) };
  if (!session.launchpad_session || !session.launchpad_csrf) throw new Error(`sign-in did not create a session (${done.status})`);
  return session;
}

/** An API client bound to a base URL and either a browser session or a machine credential. */
export function client(base, { session, bearer } = {}) {
  async function call(method, route, json, ok = [200, 201]) {
    const headers = { accept: "application/json" };
    if (json !== undefined) headers["content-type"] = "application/json";
    if (session) {
      headers.cookie = cookieHeader(session);
      headers.origin = base;
      if (method !== "GET") headers["x-csrf-token"] = session.launchpad_csrf;
    }
    if (bearer) headers.authorization = `Bearer ${bearer}`;
    const res = await send(method, base + route, { headers, body: json === undefined ? undefined : JSON.stringify(json) });
    const text = await res.text();
    if (!ok.includes(res.status)) throw new Error(`${method} ${route} -> ${res.status} ${text.slice(0, 160)}`);
    return text ? JSON.parse(text) : {};
  }
  return {
    get: (route) => call("GET", route),
    post: (route, json, ok) => call("POST", route, json, ok),
    put: (route, json, ok) => call("PUT", route, json, ok),
    items: async (route) => {
      const body = await call("GET", route);
      return Array.isArray(body) ? body : body.items ?? [];
    },
  };
}

/** Create a Keycloak user through its admin API (throwaway realm only) and return the user's subject. */
export async function ensureKeycloakUser(state, user, password) {
  const tokenRes = await fetch(`${state.keycloak}/realms/master/protocol/openid-connect/token`, {
    method: "POST",
    headers: { "content-type": "application/x-www-form-urlencoded" },
    body: new URLSearchParams({ grant_type: "password", client_id: "admin-cli", username: "kc-admin", password: state.env.KC_INTEROP_ADMIN_PASSWORD }),
  });
  if (!tokenRes.ok) throw new Error(`could not authenticate to the identity provider's admin API (${tokenRes.status})`);
  const auth = { authorization: `Bearer ${(await tokenRes.json()).access_token}` };
  const realm = `${state.keycloak}/admin/realms/launchpad`;
  const created = await fetch(`${realm}/users`, {
    method: "POST",
    headers: { ...auth, "content-type": "application/json" },
    body: JSON.stringify({ username: user.username, enabled: true, email: user.email, emailVerified: true, firstName: user.name.split(" ")[0], lastName: user.name.split(" ")[1] ?? "", credentials: [{ type: "password", value: password, temporary: false }] }),
  });
  if (![201, 409].includes(created.status)) throw new Error(`could not create ${user.username} (${created.status})`);
  const found = await (await fetch(`${realm}/users?username=${encodeURIComponent(user.username)}&exact=true`, { headers: auth })).json();
  const id = found[0]?.id;
  if (!id) throw new Error(`${user.username} not found after creation`);
  if (created.status === 409) {
    await fetch(`${realm}/users/${id}/reset-password`, { method: "PUT", headers: { ...auth, "content-type": "application/json" }, body: JSON.stringify({ type: "password", value: password, temporary: false }) });
  }
  return id;
}

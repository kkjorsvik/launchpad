# Launchpad web console

Source for the console the Go control plane embeds at `/console/`. See
[docs/web-console.md](../../docs/web-console.md) for the assessment, route
inventory and plan.

## Layout

- `src/` TypeScript source: `api/` (client, validators), `lib/`, `ui/`,
  `pages/`, `styles/`, and `legacy/` (the previous administrator console).
- `index.html` the page markup.
- `test/` Vitest tests (jsdom, stubbed `fetch`).
- `build.mjs` emits `index.html`, `app.js`, `styles.css` into
  `../../platform/api/console/`, the three files the Go binary embeds.

## Commands

```
npm ci            # lifecycle scripts are disabled by .npmrc
npm run check     # type-check, tests, and verify the committed bundle
npm run build     # regenerate platform/api/console/*
```

**Never edit `platform/api/console/` by hand.** Change the source, run
`npm run build`, and commit both. CI runs `build:check` and fails on drift.

## Live contract test

`scripts/live-contract.sh` starts the real control plane and PostgreSQL in
containers (requires docker or podman), seeds data through the public API,
runs `test/live-contract.test.ts` against it, and cleans up.

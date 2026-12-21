# Local development loop (k3d/kind)

`devlab.sh` is the inner loop for testing a change on a **local** k3d or kind cluster before it goes to main: it builds the
checkout you are standing in, loads the image into the cluster's nodes, rolls the existing Launchpad Deployment and runs
read-only checks. It is not an installer and not for production or shared clusters.

```sh
cd <launchpad checkout or worktree>
packaging/kubernetes/devlab/devlab.sh deploy            # build, load, roll out, verify
packaging/kubernetes/devlab/devlab.sh deploy --restart  # force a new Pod even if the tag is unchanged
packaging/kubernetes/devlab/devlab.sh verify            # read-only checks through the cluster's ingress
packaging/kubernetes/devlab/devlab.sh status            # pods, image in use, recent platform log
```

## Prerequisites

Launchpad must already be installed on that cluster by following the
[operator guide](../../../docs/operator-k3s-installation.md) (namespace, PostgreSQL 17, an OIDC identity provider, Secrets,
the one-time bootstrap and an Ingress). `devlab.sh` only replaces the image; it never creates or reads Secrets, never runs
bootstrap and never pushes an image. Tools: `git`, `kubectl`, `k3d`, `curl`, `sha256sum` and `podman` or `docker`.

## What it does

1. Builds `packaging/platform/Dockerfile` (target `platform`) from the working tree. The image tag is the 12-character HEAD
   hash, plus `-dirty-<hash>` when tracked files have uncommitted changes. The build version is `dev`; the embedded
   revision is the commit for a clean tree and `unknown` for a dirty one, because the Dockerfile accepts nothing else.
2. Loads the image into every node with `k3d image import` (the manifests use `imagePullPolicy: Never`).
3. Renders `overlay/kustomization.yaml` with the new tag over the repository's `packaging/kubernetes/base`, runs a server
   dry-run, applies it, waits for the rollout and runs `verify`.
4. `verify` checks that `/health`, `/ready` and `/console/` return 200, `/metrics` returns 404 (the metrics listener is not
   routed) and `/auth/login` redirects to the issuer's host with PKCE `S256`. It verifies the certificate; there is no `-k`.

## Settings (environment variables)

| Variable | Default | Meaning |
| --- | --- | --- |
| `DEVLAB_CONTEXT` | `k3d-devlab` | The only kube context it will use. Anything that does not start with `k3d-` or `kind-` is refused. |
| `DEVLAB_NAMESPACE` | `launchpad` | Namespace of the existing Deployment. |
| `DEVLAB_HOST` | the Ingress host | Host to check in `verify`. |
| `DEVLAB_CA` | system trust | PEM file with the CA that signed your devlab ingress certificate, if it is private. |
| `DEVLAB_ENGINE_SOCKET` | `$DOCKER_HOST` | Socket of the engine that **runs the cluster nodes**, when it differs from the one that builds (for example rootless podman builds while rootful podman runs k3d: `unix:///run/podman/podman.sock`). |
| `DEVLAB_OVERLAY` | `./overlay` | Directory holding the `kustomization.yaml` template. |
| `LAUNCHPAD_REPO` | current directory | Checkout to build. |

`overlay/kustomization.yaml` must produce the same Deployment you installed with. The shipped one is the operator guide's
base overlay plus a private CA (`launchpad-db-ca` mounted at `/db-ca`, also used as `SSL_CERT_FILE` for the identity
provider). Copy and edit it to match your installation, or point `DEVLAB_OVERLAY` at your own.

## Things to know

- The platform applies migrations on start and there is no downgrade. A branch that changes the schema can leave the
  development database unusable for older images; recreate the namespace and database instead of editing the migration ledger.
- The platform deliberately hides error text at startup. A Pod that crash-loops with `oidc_jwks_refresh_error` followed by
  `platform_command_failed` and `stage=identity_provider` points at the identity provider or at egress, not at the build.
- A tag that does not change (a clean tree at the same commit) needs `--restart` to pick up a rebuilt image.
- Local test clusters are not evidence for your production network: for example K3s's bundled network-policy controller
  behaves differently from Cilium. Treat the NetworkPolicy results here as indicative only.

The [suspended sleeper CronJob](schedule/README.md) is a separate opt-in experiment. Neither the overlay nor the deploy script installs it.

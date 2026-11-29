# Status API — second build example

A deliberately small Python standard-library HTTP service demonstrating that the
same Launchpad build/smoke action can handle a second service configuration.
It uses `Containerfile`, port 9000, and `/live`, `/readyz`, `/release` instead of
the original API's defaults. `/` returns a small service identity message.

Run locally from this directory:

```sh
python server.py
python -m unittest -v
```

The two commands are alternatives: the unit tests start their own temporary local
server. This is a demonstration server, not a production HTTP-server recommendation.
Its readiness response checks no external dependencies.

The manifest declares `platform` ownership and requests `dev`; neither grants
access. CI runs the HTTP tests and the same build/smoke action as the original API.
The action builds without publishing and checks the image's embedded commit.
No ECR repository, IAM grants, runtime, or publishing route exists for this service.
Deploying it requires a separately reviewed environment binding and cloud changes.

The liveness response uses `{"status":"healthy"}`, matching Launchpad's release
verification contract. Readiness reports `{"status":"ready"}` and `/release`
reports the embedded commit. This service remains disabled in the dev binding;
local build and HTTP verification do not imply cloud deployment is available.


# Launchpad Example API

A minimal FastAPI application used to demonstrate and validate the Launchpad developer delivery platform.

## Requirements

- Python 3.13
- uv
- Docker (optional)

## Local Development

Install dependencies:

```bash
uv sync
```

Run the tests:

```bash
uv run pytest -v
```

Start the application:

```bash
uv run uvicorn main:app --reload
```

## Endpoints

| Endpoint | Purpose |
|---|---|
| `/health` | Application liveness |
| `/ready` | Application readiness |
| `/version` | Application version and deployed commit |

## Docker

Build the image:

```bash
docker buildx build --load -t launchpad-example-api:dev .
```

Run the container:

```bash
docker run --rm \
  -p 127.0.0.1:8000:8000 \
  -e APP_COMMIT_SHA=local-test \
  launchpad-example-api:dev
```

The application listens on port 8000.

## Project Status

Milestone 1: Initial example application.

Future milestones will add deployment automation, release verification, and failure simulation.

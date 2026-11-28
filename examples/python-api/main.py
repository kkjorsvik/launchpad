import os

from fastapi import FastAPI

app = FastAPI(
    title="Launchpad Example API",
    version="0.1.0",
)


@app.get("/health")
def health() -> dict[str, str]:
    """Liveness: the application process is responding."""
    return {"status": "healthy"}


@app.get("/ready")
def ready() -> dict[str, str]:
    """Readiness: the application can accept requests."""
    return {"status": "ready"}


@app.get("/version")
def version() -> dict[str, str]:
    """Identify the currently deployed application version."""
    return {
        "version": app.version,
        "commit": os.getenv("APP_COMMIT_SHA", "unknown"),
    }

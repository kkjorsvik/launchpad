
# syntax=docker/dockerfile:1

FROM python:3.13-slim AS builder

COPY --from=ghcr.io/astral-sh/uv:0.13.10 /uv /uvx /bin/

WORKDIR /app

COPY pyproject.toml uv.lock ./

RUN uv sync --frozen --no-dev --no-install-project


FROM python:3.13-slim AS runtime

# Build-time identity of the source commit, reported by the /version endpoint.
ARG APP_COMMIT_SHA=unknown

WORKDIR /app

COPY --from=builder /app/.venv /app/.venv
COPY main.py /app/main.py

ENV PATH="/app/.venv/bin:$PATH" \
    PYTHONUNBUFFERED=1 \
    APP_COMMIT_SHA=${APP_COMMIT_SHA}

RUN useradd --system --uid 10001 --no-create-home appuser

USER appuser

EXPOSE 8000

CMD ["uvicorn", "main:app", "--host", "0.0.0.0", "--port", "8000"]

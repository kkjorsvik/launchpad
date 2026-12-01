"""Command-line entry point: `launchpad-release verify|deploy`."""

import argparse
import json
import sys
from pathlib import Path

from .bindings import delivery_outputs, deployment_settings, publishing_settings
from .catalog import catalog_table, read_catalog, select_catalog
from .catalog_api import serve as serve_catalog_api
from .deploy import DeployConfig, deploy
from .ecs_deploy import EcsDeployConfig, ecs_deploy
from .manifest import build_settings, load_manifest
from .record import write_record
from .verify import HealthPaths, wait_until_verified


def _parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(prog="launchpad-release")
    commands = parser.add_subparsers(dest="command", required=True)

    catalog = commands.add_parser(
        "catalog", help="list local service ownership and environment configuration"
    )
    catalog.add_argument("--repo-root", type=Path, required=True)
    catalog.add_argument(
        "--catalog",
        default="platform/catalog.toml",
        help="index path relative to repo root",
    )
    catalog.add_argument("--service")
    catalog.add_argument("--owner")
    catalog.add_argument("--environment")
    catalog.add_argument("--format", choices=["table", "json"], default="table")

    api = commands.add_parser(
        "catalog-api", help="serve the read-only local catalog API"
    )
    api.add_argument("--repo-root", type=Path, required=True)
    api.add_argument("--catalog", default="platform/catalog.toml")
    api.add_argument("--host", default="127.0.0.1")
    api.add_argument("--port", type=int, default=8765)

    manifest = commands.add_parser(
        "validate-service", help="validate local service metadata without deploying"
    )
    manifest.add_argument("manifest", type=Path)
    manifest.add_argument("--repo-root", type=Path, required=True)

    build = commands.add_parser(
        "service-build-config", help="export validated build settings"
    )
    build.add_argument("manifest", type=Path)
    build.add_argument("--repo-root", type=Path, required=True)
    build.add_argument("--expected-service", required=True)
    build.add_argument("--environment", required=True)
    build.add_argument("--format", choices=["json", "github"], default="json")

    binding = commands.add_parser(
        "service-deployment-config",
        help="check an environment destination without contacting AWS",
    )
    binding.add_argument("manifest", type=Path)
    binding.add_argument("--bindings", type=Path, required=True)
    binding.add_argument("--repo-root", type=Path, required=True)
    binding.add_argument("--expected-service", required=True)
    binding.add_argument("--environment", required=True)
    binding.add_argument(
        "--format", choices=["json", "delivery-github"], default="json"
    )

    publishing = commands.add_parser(
        "service-publish-config",
        help="resolve image storage without enabling runtime deployment",
    )
    publishing.add_argument("manifest", type=Path)
    publishing.add_argument("--bindings", type=Path, required=True)
    publishing.add_argument("--repo-root", type=Path, required=True)
    publishing.add_argument("--expected-service", required=True)
    publishing.add_argument("--environment", required=True)
    publishing.add_argument("--format", choices=["json", "github"], default="json")

    verify = commands.add_parser("verify", help="check that a URL serves a commit")
    verify.add_argument("--url", required=True)
    verify.add_argument("--commit", required=True, help="full 40-character commit SHA")
    verify.add_argument("--timeout", type=float, default=180)
    verify.add_argument("--interval", type=float, default=2)
    verify.add_argument("--stable-rounds", type=int, default=5)

    run = commands.add_parser("deploy", help="plan, optionally apply, verify, record")
    run.add_argument("--env-dir", type=Path, required=True)
    run.add_argument("--environment", default="dev")
    run.add_argument("--digest", required=True, help="image digest, sha256:<64 hex>")
    run.add_argument("--commit", required=True, help="commit that built the image")
    run.add_argument(
        "--previous-digest", help="known-good digest to restore on failure"
    )
    run.add_argument("--previous-commit", help="commit of the known-good digest")
    run.add_argument(
        "--apply",
        action="store_true",
        help="actually change infrastructure (default: plan only)",
    )
    run.add_argument(
        "--expect-plan",
        help='refuse to continue unless the plan summary equals this, e.g. "Plan: 1 to add, 1 to change, 1 to destroy."',
    )
    run.add_argument("--plan-timeout", type=float, default=300)
    run.add_argument("--apply-timeout", type=float, default=1500)
    run.add_argument("--verify-timeout", type=float, default=180)
    run.add_argument("--stable-rounds", type=int, default=5)
    run.add_argument(
        "--plan-dir", type=Path, help="where to keep the plan (default: temp)"
    )
    run.add_argument("--record-dir", type=Path, default=Path("release-records"))

    ecs = commands.add_parser(
        "ecs-deploy",
        help="point an ECS service at a new revision, verify, roll back on failure",
    )
    ecs.add_argument(
        "--expected-image-repository",
        help="refuse a running image from a different registry/repository",
    )
    ecs.add_argument(
        "--expected-port", type=int, help="required container TCP port mapping"
    )
    ecs.add_argument("--cluster", required=True)
    ecs.add_argument("--service", required=True)
    ecs.add_argument("--environment", default="dev")
    ecs.add_argument("--region", default="us-east-1")
    ecs.add_argument("--digest", required=True, help="image digest, sha256:<64 hex>")
    ecs.add_argument("--commit", required=True, help="commit that built the image")
    ecs.add_argument(
        "--previous-commit",
        help="commit of the revision the service runs now (verified after a rollback; "
        "without it, a rollback is checked for health only)",
    )
    ecs.add_argument("--load-balancer-name", help="default: the service name")
    ecs.add_argument("--url", help="service URL; default: look up the load balancer")
    ecs.add_argument(
        "--apply",
        action="store_true",
        help="actually change the service (default: describe only)",
    )
    ecs.add_argument("--rollout-timeout", type=float, default=600)
    ecs.add_argument("--verify-timeout", type=float, default=180)
    ecs.add_argument("--stable-rounds", type=int, default=5)
    ecs.add_argument("--record-dir", type=Path, default=Path("release-records"))
    for command in (verify, run, ecs):
        command.add_argument("--liveness-path", default="/health")
        command.add_argument("--readiness-path", default="/ready")
        command.add_argument("--version-path", default="/version")
    return parser


def main(argv: list[str] | None = None) -> int:
    args = _parser().parse_args(argv)
    try:
        if args.command == "catalog":
            data = select_catalog(
                read_catalog(args.repo_root, args.catalog),
                service=args.service,
                owner=args.owner,
                environment=args.environment,
            )
            print(
                json.dumps(data, indent=2)
                if args.format == "json"
                else catalog_table(data)
            )
            return 0

        if args.command == "catalog-api":
            server = serve_catalog_api(
                args.repo_root, host=args.host, port=args.port, catalog=args.catalog
            )
            print(f"Catalog API listening on {args.host}:{args.port}", file=sys.stderr)
            try:
                server.serve_forever()
            except KeyboardInterrupt:
                pass
            finally:
                server.server_close()
            return 0

        if args.command == "validate-service":
            data = load_manifest(args.manifest, args.repo_root)
            print(f"Valid service: {data['name']} (declared owner: {data['owner']})")
            return 0

        if args.command == "service-build-config":
            settings = build_settings(
                args.manifest, args.repo_root, args.expected_service, args.environment
            )
            if args.format == "github":
                print(
                    "".join(f"{key}={value}\n" for key, value in settings.items()),
                    end="",
                )
            else:
                print(json.dumps(settings, indent=2))
            return 0

        if args.command == "service-deployment-config":
            settings = deployment_settings(
                args.manifest,
                args.bindings,
                args.repo_root,
                args.expected_service,
                args.environment,
            )
            if args.format == "delivery-github":
                outputs = delivery_outputs(settings)
                print(
                    "".join(f"{key}={value}\n" for key, value in outputs.items()),
                    end="",
                )
            else:
                print(json.dumps(settings, indent=2))
            return 0

        if args.command == "service-publish-config":
            settings = publishing_settings(
                args.manifest,
                args.bindings,
                args.repo_root,
                args.expected_service,
                args.environment,
            )
            if args.format == "github":
                print(
                    "".join(f"{key}={value}\n" for key, value in settings.items()),
                    end="",
                )
            else:
                print(json.dumps(settings, indent=2))
            return 0

        health_paths = HealthPaths(
            args.liveness_path, args.readiness_path, args.version_path
        )
        health_paths.validate()
        if args.command == "verify":
            result = wait_until_verified(
                args.url,
                args.commit,
                timeout_s=args.timeout,
                interval_s=args.interval,
                stable_rounds=args.stable_rounds,
                health_paths=health_paths,
            )
            print(json.dumps(result.to_dict(), indent=2))
            return 0 if result.ok else 1

        if args.command == "ecs-deploy":
            ecs_config = EcsDeployConfig(
                expected_image_repository=args.expected_image_repository,
                expected_port=args.expected_port,
                cluster=args.cluster,
                service=args.service,
                environment=args.environment,
                region=args.region,
                digest=args.digest,
                commit=args.commit,
                previous_commit=args.previous_commit,
                load_balancer_name=args.load_balancer_name,
                url=args.url,
                apply=args.apply,
                rollout_timeout_s=args.rollout_timeout,
                verify_timeout_s=args.verify_timeout,
                stable_rounds=args.stable_rounds,
                health_paths=health_paths,
            )
            record, code = ecs_deploy(
                ecs_config, log=lambda line: print(line, file=sys.stderr)
            )
            path = write_record(args.record_dir, record)
            print(f"{record.status}: record written to {path}", file=sys.stderr)
            return code

        config = DeployConfig(
            env_dir=args.env_dir,
            environment=args.environment,
            digest=args.digest,
            commit=args.commit,
            previous_digest=args.previous_digest,
            previous_commit=args.previous_commit,
            apply=args.apply,
            plan_timeout_s=args.plan_timeout,
            apply_timeout_s=args.apply_timeout,
            verify_timeout_s=args.verify_timeout,
            stable_rounds=args.stable_rounds,
            health_paths=health_paths,
            plan_dir=args.plan_dir,
            expect_plan=args.expect_plan,
        )
        record, code = deploy(config, log=lambda line: print(line, file=sys.stderr))
        path = write_record(args.record_dir, record)
        print(f"{record.status}: record written to {path}", file=sys.stderr)
        return code
    except ValueError as error:
        print(f"error: {error}", file=sys.stderr)
        return 64


if __name__ == "__main__":
    sys.exit(main())

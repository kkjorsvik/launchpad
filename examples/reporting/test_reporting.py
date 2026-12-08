"""Run the four template shell bodies with synthetic commands, never a real CI."""
import json
import os
from pathlib import Path
import shutil
import secrets
import subprocess
import sys
import tempfile
import textwrap
import unittest

HERE = Path(__file__).resolve().parent
DIGEST = "sha256:" + "a" * 64


class Templates(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.tools = tempfile.TemporaryDirectory()
        cls.addClassCleanup(cls.tools.cleanup)
        cls.real_reporter = str(Path(cls.tools.name) / "launchpad-report")
        subprocess.run(["go", "build", "-o", cls.real_reporter, "./cmd/launchpad-report"],
                       cwd=HERE.parent.parent / "platform", check=True)


    def test_templates(self):
        for filename, marker, target, command in [
            ("github-kubernetes.yml", "  run: |\n", "kubernetes", "deploy-kubernetes"),
            ("github-s3.yml", "  run: |\n", "s3", "deploy-s3"),
            ("woodpecker.yml", "      - |\n", "woodpecker", "deploy-kubernetes"),
            ("Jenkinsfile.example", "    sh '''\n", "kubernetes", "existing-deploy"),
        ]:
            for reporter_status, deploy_status in [(0, 0), (75, 0), (73, 19), (77, 0), (0, 19)]:
                with self.subTest(template=filename, reporting=reporter_status, deployment=deploy_status):
                    self.run_template(filename, marker, target, command, reporter_status, deploy_status)

    def test_woodpecker_invalid_metadata_does_not_gate_deployment(self):
        for status in (0, 19):
            self.run_template("woodpecker.yml", "      - |\n", "woodpecker",
                              "deploy-kubernetes", 0, status, invalid_metadata=True)

    def test_linked_repositories(self):
        for filename, marker, target, command in [
            ("woodpecker.yml", "      - |\n", "woodpecker", "deploy-kubernetes"),
            ("github-s3.yml", "  run: |\n", "s3", "deploy-s3"),
        ]:
            for reporting, deployment in [(0, 0), (77, 19), (73, 0)]:
                with self.subTest(template=filename, reporting=reporting, deployment=deployment):
                    self.run_template(filename, marker, target, command, reporting, deployment, linked=True)

    def run_template(self, filename, marker, target, command, reporter_status, deploy_status, invalid_metadata=False, linked=False):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            shutil.copytree(HERE, root / "examples/reporting")
            (root / "ci").mkdir()
            target_file = root / "ci" / f"{target}-target.json"
            shutil.copy(HERE / f"{target}-target.json", target_file)
            repo_url = "https://forge.example.test/owner/site" if target == "woodpecker" else "https://github.com/owner/site"
            if linked:
                config = json.loads(target_file.read_text())
                config.update(service_repository_id="link_example", service_repository_url=repo_url)
                target_file.write_text(json.dumps(config))
            (root / "image-digest.txt").write_text(DIGEST)
            deploy = root / "ci" / command
            deploy.write_text("#!/bin/sh\n[ -z \"$LAUNCHPAD_MACHINE_CREDENTIAL\" ] || exit 99\n"
                              "[ -z \"$LAUNCHPAD_MACHINE_CREDENTIAL_FILE\" ] || exit 99\n"
                              "printf executed > deployment-marker\nexit \"$DEPLOY_STATUS\"\n")
            deploy.chmod(0o700)
            reporter = root / "launchpad-report"
            reporter.write_text("#!" + sys.executable + "\n" + textwrap.dedent('''
                import json, os, sys
                assert os.environ["LAUNCHPAD_MACHINE_CREDENTIAL"].startswith("lpm1.")
                if len(sys.argv) > 2 and sys.argv[1] == "prepare":
                    os.execv(os.environ["REAL_REPORTER"], [os.environ["REAL_REPORTER"]] + sys.argv[1:])
                payload = json.load(sys.stdin)
                with open("requests.jsonl", "a") as out:
                    out.write(json.dumps(payload) + "\\n")
                if "release" in sys.argv:
                    sys.exit(int(os.environ["REPORT_STATUS"]))
                if os.environ["REPORT_STATUS"] == "77":
                    sys.exit(77)
                print("{}")
            '''))
            reporter.chmod(0o700)
            body = (HERE / filename).read_text().split(marker, 1)[1]
            if filename.startswith("Jenkins"):
                body = body.split("    '''", 1)[0]
            credential = "lpm1.mcred_01234567-89ab-cdef-0123-456789abcdef." + secrets.token_urlsafe(32)
            env = dict(os.environ, PATH=str(root) + os.pathsep + os.environ["PATH"],
                       LAUNCHPAD_MACHINE_CREDENTIAL=credential, REAL_REPORTER=self.real_reporter, LAUNCHPAD_API_URL="https://example.invalid",
                       REPORT_STATUS=str(reporter_status), DEPLOY_STATUS=str(deploy_status),
                       GITHUB_SHA="b" * 40, CI_COMMIT_SHA="b" * 40, GIT_COMMIT="b" * 40,
                       GITHUB_REPOSITORY_ID="123", GITHUB_RUN_ID="456", GITHUB_JOB="deploy",
                       GITHUB_RUN_ATTEMPT="1", GITHUB_RUN_NUMBER="42", GITHUB_REPOSITORY="owner/site",
                       GITHUB_WORKFLOW="release", GITHUB_SERVER_URL="https://github.com", CI_REPO="owner/site", CI_PIPELINE_NUMBER="123", CI_PIPELINE_RERUNS="2",
                       CI_WORKFLOW_NAME="deploy", CI_PIPELINE_URL="https://ci.example.test/repos/7/pipeline/123",
                       JOB_NAME="folder/site", BUILD_NUMBER="123", IMAGE_DIGEST=DIGEST,
                       BUNDLE_DIGEST=DIGEST, BUNDLE_VERSION="example-v1")
            if invalid_metadata:
                env["CI_PIPELINE_URL"] = "https://unrelated.example.test/run/123"
            child = subprocess.run(["bash", "-e", "-c", textwrap.dedent(body)], cwd=root, env=env,
                                   text=True, capture_output=True, timeout=15)
            self.assertEqual(child.returncode, deploy_status)
            self.assertNotIn(credential, child.stdout + child.stderr)
            self.assertEqual((root / "deployment-marker").read_text(), "executed")
            if invalid_metadata:
                self.assertFalse((root / "requests.jsonl").exists())
                self.assertFalse((root / "lp-report").exists())
                return
            release, started, finished = map(json.loads, (root / "requests.jsonl").read_text().splitlines())
            if linked:
                self.assertEqual(release["sources"], [{"service_repository_id": "link_example", "commit": "b" * 40}])
                self.assertNotIn("source_commit", release)
            else:
                self.assertEqual(release["source_commit"], "b" * 40)
            self.assertEqual(release["artifacts"][0]["digest"], DIGEST)
            self.assertEqual(started["release"]["artifacts"][0]["digest"], DIGEST)
            expected_source = {"commit": "b" * 40}
            if linked:
                expected_source["repository_url"] = repo_url
            self.assertEqual(started["release"]["sources"], [expected_source])
            if filename.startswith("github"):
                self.assertEqual(started["run"]["attempt"], 1)
                self.assertEqual(started["run"]["reference"]["url"], "https://github.com/owner/site/actions/runs/456")
                self.assertEqual(started["run"]["reference"]["number"], "42")
            if filename == "woodpecker.yml":
                self.assertEqual(started["run"]["attempt"], 3)
                self.assertEqual(started["run"]["reference"]["repository"], "owner/site")
                self.assertEqual(started["run"]["reference"]["url"], "https://ci.example.test/repos/7/pipeline/123")
            self.assertEqual(started, json.loads((root / "lp-report/start.json").read_text()))
            self.assertEqual(finished, json.loads((root / "lp-report/finish.json").read_text()))
            events = [started.pop("events")[0], finished.pop("events")[0]]
            self.assertEqual(started, finished)
            self.assertEqual([(e["event_id"], e["sequence"]) for e in events], [("start", 1), ("finish", 2)])
            self.assertEqual(events[1]["data"]["result"], "succeeded" if deploy_status == 0 else "failed")
            self.assertNotIn("id", started["release"])


if __name__ == "__main__":
    unittest.main()

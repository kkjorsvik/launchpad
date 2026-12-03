"""Run the four template shell bodies with synthetic commands, never a real CI."""
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import textwrap
import unittest

HERE = Path(__file__).resolve().parent
DIGEST = "sha256:" + "a" * 64


class Templates(unittest.TestCase):
    def test_templates(self):
        for filename, marker, target, command in [
            ("github-kubernetes.yml", "  run: |\n", "kubernetes", "deploy-kubernetes"),
            ("github-s3.yml", "  run: |\n", "s3", "deploy-s3"),
            ("woodpecker.yml", "      - |\n", "kubernetes", "deploy-kubernetes"),
            ("Jenkinsfile.example", "    sh '''\n", "kubernetes", "existing-deploy"),
        ]:
            for reporter_status, deploy_status in [(0, 0), (75, 0), (73, 19), (77, 0), (0, 19)]:
                with self.subTest(template=filename, reporting=reporter_status, deployment=deploy_status):
                    self.run_template(filename, marker, target, command, reporter_status, deploy_status)

    def run_template(self, filename, marker, target, command, reporter_status, deploy_status):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            shutil.copytree(HERE, root / "examples/reporting")
            (root / "ci").mkdir()
            shutil.copy(HERE / f"{target}-target.json", root / "ci")
            (root / "image-digest.txt").write_text(DIGEST)
            deploy = root / "ci" / command
            deploy.write_text("#!/bin/sh\n[ -z \"$LAUNCHPAD_MACHINE_CREDENTIAL\" ] || exit 99\n"
                              "[ -z \"$LAUNCHPAD_MACHINE_CREDENTIAL_FILE\" ] || exit 99\n"
                              "printf executed > deployment-marker\nexit \"$DEPLOY_STATUS\"\n")
            deploy.chmod(0o700)
            reporter = root / "launchpad-report"
            reporter.write_text("#!" + sys.executable + "\n" + textwrap.dedent('''
                import json, os, sys
                assert os.environ["LAUNCHPAD_MACHINE_CREDENTIAL"] == "synthetic-only"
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
            env = dict(os.environ, PATH=str(root) + os.pathsep + os.environ["PATH"],
                       LAUNCHPAD_MACHINE_CREDENTIAL="synthetic-only", LAUNCHPAD_API_URL="https://example.invalid",
                       REPORT_STATUS=str(reporter_status), DEPLOY_STATUS=str(deploy_status),
                       GITHUB_SHA="b" * 40, CI_COMMIT_SHA="b" * 40, GIT_COMMIT="b" * 40,
                       GITHUB_REPOSITORY_ID="123", GITHUB_RUN_ID="456", GITHUB_JOB="deploy",
                       GITHUB_RUN_ATTEMPT="1", CI_REPO="owner/site", CI_PIPELINE_NUMBER="123",
                       JOB_NAME="folder/site", BUILD_NUMBER="123", IMAGE_DIGEST=DIGEST,
                       BUNDLE_DIGEST=DIGEST, BUNDLE_VERSION="example-v1")
            child = subprocess.run(["bash", "-e", "-c", textwrap.dedent(body)], cwd=root, env=env,
                                   text=True, capture_output=True, timeout=15)
            self.assertEqual(child.returncode, deploy_status)
            self.assertNotIn("synthetic-only", child.stdout + child.stderr)
            self.assertEqual((root / "deployment-marker").read_text(), "executed")
            release, started, finished = map(json.loads, (root / "requests.jsonl").read_text().splitlines())
            self.assertEqual(release["source_commit"], "b" * 40)
            self.assertEqual(release["artifacts"][0]["digest"], DIGEST)
            self.assertEqual(started["release"]["artifacts"][0]["digest"], DIGEST)
            self.assertEqual(started["release"]["sources"], [{"commit": "b" * 40}])
            self.assertEqual(started, json.loads((root / "lp-report/start.json").read_text()))
            self.assertEqual(finished, json.loads((root / "lp-report/finish.json").read_text()))
            events = [started.pop("events")[0], finished.pop("events")[0]]
            self.assertEqual(started, finished)
            self.assertEqual([(e["event_id"], e["sequence"]) for e in events], [("start", 1), ("finish", 2)])
            self.assertEqual(events[1]["data"]["result"], "succeeded" if deploy_status == 0 else "failed")
            self.assertNotIn("id", started["release"])


if __name__ == "__main__":
    unittest.main()

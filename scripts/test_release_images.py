"""Check container and workflow configuration invariants without Docker."""

import os
from pathlib import Path
import re
import subprocess
import tempfile
import textwrap
import unittest

ROOT = Path(__file__).resolve().parents[1]
WORKFLOWS = ROOT / ".github/workflows"


class DockerfileTests(unittest.TestCase):
    def test_ci_dockerfile_refreshes_only_the_runtime_layer(self):
        text = (ROOT / "Dockerfile.ci").read_text(encoding="utf-8")
        instructions = [
            line.strip() for line in text.replace("\\\n", " ").splitlines()
            if line.strip() and not line.lstrip().startswith("#")
        ]
        install = next(
            i for i, line in enumerate(instructions)
            if line.startswith("RUN ") and "microdnf update" in line
        )
        args = [
            line.split()[1].split("=", 1)[0] for line in instructions[:install]
            if line.startswith("ARG ")
        ]
        self.assertEqual(args, ["RUNTIME_REFRESH"])
        self.assertFalse(any(
            line.startswith(("COPY ", "LABEL ", "ENV ")) for line in instructions[:install]
        ))
        self.assertIn("microdnf install ca-certificates", instructions[install])
        self.assertIn("microdnf clean all", instructions[install])
        binary = next(
            i for i, line in enumerate(instructions)
            if line.startswith("COPY dist/migrator-linux-")
        )
        release_arg = instructions.index("ARG RELEASE")
        self.assertLess(install, release_arg)
        self.assertLess(install, binary)
        self.assertTrue(any(
            line.startswith("RUN chmod ") for line in instructions[binary + 1:]
        ))
        self.assertIn('ENTRYPOINT ["/usr/bin/migrator"]', instructions)
        self.assertIn('"AGPL-3.0-only"', text)
        self.assertIn("COPY LICENSE /licenses/LICENSE", text)
        self.assertIn("COPY NOTICE /licenses/NOTICE", text)

    def test_source_dockerfile_pins_runtime_and_license_metadata(self):
        text = (ROOT / "Dockerfile").read_text(encoding="utf-8")
        self.assertIn("golang:${GO_VERSION}", text)
        self.assertIn("registry.access.redhat.com/ubi8/ubi-minimal:8.10", text)
        self.assertIn("-X github.com/openstor/migrator/cmd.Version=", text)
        self.assertIn('ENTRYPOINT ["/usr/bin/migrator"]', text)
        self.assertIn("AGPL-3.0-only", text)
        self.assertIn("COPY LICENSE /licenses/LICENSE", text)
        self.assertIn("COPY NOTICE /licenses/NOTICE", text)


class WorkflowTests(unittest.TestCase):
    def setUp(self):
        self.edge = (WORKFLOWS / "docker.yml").read_text(encoding="utf-8")
        self.release = (WORKFLOWS / "release.yml").read_text(encoding="utf-8")
        self.publish = (WORKFLOWS / "publish-release.yml").read_text(encoding="utf-8")
        self.promote = (WORKFLOWS / "promote-release.yml").read_text(encoding="utf-8")

    def runtime_key(self, day, manual=False, attempt="1"):
        step = re.search(
            r"(?ms)^      - name: Select runtime dependency refresh\n"
            r"(.*?)(?=^      - |\Z)", self.edge
        )[1]
        script = textwrap.dedent(step.split("        run: |\n", 1)[1])
        with tempfile.TemporaryDirectory() as directory:
            directory = Path(directory)
            fake_date = directory / "date"
            fake_date.write_text(
                '#!/bin/sh\n[ "$*" = "-u +%Y-%m-%d" ] || exit 2\n'
                + f"printf '%s\\n' '{day}'\n",
                encoding="utf-8",
            )
            fake_date.chmod(0o755)
            output = directory / "output"
            env = dict(
                os.environ, PATH=str(directory) + os.pathsep + os.environ["PATH"],
                FORCE_REFRESH="true" if manual else "false", GITHUB_RUN_ID="1234",
                GITHUB_RUN_ATTEMPT=attempt, GITHUB_OUTPUT=str(output),
            )
            result = subprocess.run(
                ["bash", "-c", script], env=env, capture_output=True,
                text=True, timeout=10,
            )
            self.assertEqual(result.returncode, 0, result.stderr)
            return output.read_text(encoding="utf-8").strip().removeprefix("key=")

    def test_canary_builds_multiarch_and_pushes_tagged_images(self):
        self.assertIn("IMAGE_NAME: migrator", self.edge)
        self.assertIn("branches:", self.edge)
        self.assertIn("- main", self.edge)
        self.assertIn("file: Dockerfile.ci", self.edge)
        self.assertIn("platforms: linux/amd64,linux/arm64", self.edge)
        self.assertIn(":canary", self.edge)
        self.assertIn(":sha-${SHORT_SHA}", self.edge)
        self.assertIn("RUNTIME_REFRESH=${{ steps.runtime.outputs.key }}", self.edge)
        self.assertIn("FORCE_REFRESH: ${{ github.event_name == 'workflow_dispatch' }}", self.edge)

    def test_canary_runtime_refresh_keys(self):
        self.assertEqual(self.runtime_key("2026-12-27"), "2026-12-27")
        self.assertEqual(self.runtime_key("2026-12-27", manual=True), "2026-12-27-1234-1")
        self.assertEqual(
            self.runtime_key("2026-12-27", manual=True, attempt="2"),
            "2026-12-27-1234-2",
        )

    def test_edge_and_release_use_separate_cache_scopes(self):
        scopes = []
        for workflow in (self.edge, self.release):
            source = re.search(r"cache-from: type=gha,scope=([\w-]+)", workflow)[1]
            target = re.search(r"cache-to: type=gha,scope=([\w-]+),mode=max", workflow)[1]
            self.assertEqual(source, target)
            scopes.append(source)
        self.assertNotEqual(*scopes)

    def test_release_pushes_only_immutable_version_tags(self):
        self.assertIn("'RELEASE.*'", self.release)
        self.assertIn("bash scripts/check-new-image-tags.sh", self.release)
        self.assertIn("RUNTIME_REFRESH=release-${{ github.run_id }}-${{ github.run_attempt }}", self.release)
        self.assertNotIn(":latest", self.release)
        self.assertIn("scripts/verify-release-image.sh", self.release)
        self.assertIn("scripts/release-promotion.py", self.release)
        self.assertIn("--draft", self.release)
        self.assertNotIn("gh release edit \"$RELEASE_TAG\" --repo \"$GITHUB_REPOSITORY\" --draft=false", self.release)

    def test_release_requires_main_ci_for_all_workflows(self):
        for workflow in ("go.yml", "e2e.yml", "release-checks.yml"):
            self.assertIn(workflow, self.release)

    def test_publication_and_promotion_share_the_lock_and_never_rebuild(self):
        lock = "migrator-stable-promotion"
        self.assertIn(lock, self.release)
        self.assertIn(lock, self.publish)
        self.assertIn(lock, self.promote)
        self.assertNotIn("docker/build-push-action", self.publish)
        self.assertNotIn("docker/build-push-action", self.promote)
        self.assertIn("--draft=false", self.publish)
        self.assertIn("imagetools create --tag \"$repository:latest\"", self.promote)
        self.assertIn("release-promotion.py", self.promote)


class ShellSyntaxTests(unittest.TestCase):
    def test_release_helper_shell_syntax(self):
        for name in ("check-new-image-tags.sh", "verify-release-image.sh"):
            result = subprocess.run(
                ["bash", "-n", str(ROOT / "scripts" / name)],
                capture_output=True, text=True, timeout=10,
            )
            with self.subTest(script=name):
                self.assertEqual(result.returncode, 0, result.stderr)


if __name__ == "__main__":
    unittest.main()

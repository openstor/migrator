"""Offline manifest, promotion and image-tag guard tests."""

import copy
import importlib.util
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

SPEC = importlib.util.spec_from_file_location(
    "promotion", Path(__file__).with_name("release-promotion.py")
)
promotion = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(promotion)
TAG = "RELEASE.2026-12-27T22-00-00Z"
OLDER = "RELEASE.2026-12-26T22-00-00Z"
NEWER = "RELEASE.2026-12-28T22-00-00Z"
SHA = "a" * 40
DIGEST = "sha256:" + "b" * 64
GHCR = "ghcr.io/openstor/migrator"
TESTED = {
    "sdk": {"module": "github.com/openstor/openstor-sdk/v8",
            "version": "v8.0.2-0.20261227005821-16355978ebdf",
            "commit": "16355978ebdf6dc246b4b45ba6206b07b2634b2d"},
    "kits": {"module": "github.com/openstor/openstor-kits",
             "version": "v1.0.0",
             "commit": "7ea2b7e3d320b0caaed9daa60c69ad4b38cf967f"},
}


def published(tag, **kwargs):
    return dict(tag_name=tag, draft=False, prerelease=False, **kwargs)


class PromotionTests(unittest.TestCase):
    def setUp(self):
        self.manifest = {
            "schema_version": 1,
            "tag": TAG,
            "source_sha": SHA,
            "tested_dependencies": TESTED,
            "images": [{"repository": GHCR, "digest": DIGEST}],
        }

    def plan(self, releases=None):
        return promotion.promotion_plan(
            TAG, self.manifest,
            releases if releases is not None else [[published(TAG)]],
            SHA, "openstor/migrator",
        )

    def test_newest_release_promotes(self):
        self.assertTrue(self.plan([[published(OLDER), published(TAG)]])["promote"])

    def test_older_completion_cannot_roll_back_latest(self):
        self.assertFalse(self.plan([[published(TAG)], [published(NEWER)]])["promote"])

    def test_unpublished_candidate_is_rejected(self):
        with self.assertRaisesRegex(ValueError, "not a published stable"):
            self.plan([[published(OLDER)]])

    def test_draft_or_prerelease_candidate_is_rejected(self):
        for field in ("draft", "prerelease"):
            release = published(TAG)
            release[field] = True
            with self.subTest(field=field), self.assertRaises(ValueError):
                self.plan([[release]])

    def test_tag_commit_mismatch_is_rejected(self):
        for key, value in (("tag", OLDER), ("source_sha", "c" * 40)):
            original = copy.deepcopy(self.manifest)
            self.manifest[key] = value
            with self.subTest(key=key), self.assertRaisesRegex(ValueError, "current tag commit"):
                self.plan()
            self.manifest = original

    def test_digest_validation(self):
        for value in ("latest", "sha256:abc", DIGEST + "\n", "sha256:" + "z" * 64):
            self.manifest["images"][0]["digest"] = value
            with self.subTest(value=value), self.assertRaises(ValueError):
                self.plan()

    def test_registry_allowlist_and_primary_image(self):
        self.manifest["images"][0]["repository"] = "example.invalid/other/repo"
        with self.assertRaisesRegex(ValueError, "unexpected"):
            self.plan()
        self.manifest["images"] = []
        with self.assertRaises(ValueError):
            self.plan()

    def test_multiple_or_dockerhub_images_are_rejected(self):
        self.manifest["images"].append(dict(self.manifest["images"][0]))
        with self.assertRaisesRegex(ValueError, "exactly one GHCR image"):
            self.plan()
        self.manifest["images"] = [{"repository": "openstor/migrator", "digest": DIGEST}]
        with self.assertRaisesRegex(ValueError, "unexpected"):
            self.plan()

    def test_build_manifest_records_ghcr_identity_and_tested_commits(self):
        manifest = promotion.build_manifest(TAG, SHA, "openstor/migrator", DIGEST,
                                            tested_dependencies=TESTED)
        self.assertEqual(
            [item["repository"] for item in manifest["images"]],
            [GHCR],
        )
        self.assertEqual(manifest["tested_dependencies"], TESTED)
        with self.assertRaises(ValueError):
            promotion.build_manifest(TAG, SHA, "openstor/migrator", "",
                                     tested_dependencies=TESTED)
        with self.assertRaises(ValueError):
            promotion.build_manifest(TAG, SHA, "openstor/migrator", DIGEST)

    def test_tested_library_commits_are_required(self):
        for value in (None, {}, {"sdk": TESTED["sdk"]},
                      {"sdk": dict(TESTED["sdk"], commit="short"), "kits": TESTED["kits"]}):
            with self.subTest(value=value):
                manifest = copy.deepcopy(self.manifest)
                manifest["tested_dependencies"] = value
                with self.assertRaises(ValueError):
                    promotion.validate_manifest(TAG, manifest, SHA, "openstor/migrator")

    def test_validate_manifest_accepts_recorded_identity(self):
        self.assertEqual(
            promotion.validate_manifest(TAG, self.manifest, SHA, "openstor/migrator"),
            self.manifest["images"],
        )


class ImageTagGuardTests(unittest.TestCase):
    GUARD = Path(__file__).with_name("check-new-image-tags.sh").resolve()

    def probe(self, reference, expected=None, error=None, exit_code=1):
        with tempfile.TemporaryDirectory() as directory:
            docker = Path(directory) / "docker"
            docker.write_text(
                '#!/bin/sh\n'
                '[ "$#" -eq 4 ] && [ "$1 $2 $3" = "buildx imagetools inspect" ] || exit 98\n'
                'printf "%s" "$4" > "$MOCK_CAPTURE"\n'
                'printf "%s\\n" "$MOCK_ERROR" >&2\n'
                'exit "$MOCK_EXIT"\n'
            )
            docker.chmod(0o755)
            capture = Path(directory) / "reference"
            env = dict(
                os.environ, MOCK_CAPTURE=str(capture), MOCK_EXIT=str(exit_code),
                MOCK_ERROR=error if error is not None else "ERROR: " + (expected or reference) + ": not found",
            )
            env["PATH"] = directory + os.pathsep + env.get("PATH", "")
            result = subprocess.run(
                ["bash", str(self.GUARD), reference], env=env,
                text=True, capture_output=True, timeout=10,
            )
            return result, capture.read_text() if capture.exists() else ""

    def test_new_ghcr_tag_is_allowed(self):
        reference = GHCR + ":" + TAG
        result, captured = self.probe(reference)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(captured, reference)

    def test_existing_tag_is_rejected(self):
        reference = GHCR + ":" + TAG
        result, _ = self.probe(reference, error="", exit_code=0)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Refusing to overwrite", result.stderr)

    def test_auth_and_network_failures_are_not_absence(self):
        reference = GHCR + ":" + TAG
        for error in (
            "401 Unauthorized", "429 Too Many Requests",
            "TLS handshake timeout", "proxy hostname: not found",
        ):
            with self.subTest(error=error):
                result, _ = self.probe(reference, error=error)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("Could not prove image tag is absent", result.stderr)

    def test_manifest_unknown_allows_new_tag(self):
        reference = GHCR + ":" + TAG
        for error in ("ERROR: manifest unknown", "MANIFEST_UNKNOWN"):
            with self.subTest(error=error):
                result, _ = self.probe(reference, error=error)
                self.assertEqual(result.returncode, 0, result.stderr)


if __name__ == "__main__":
    unittest.main()

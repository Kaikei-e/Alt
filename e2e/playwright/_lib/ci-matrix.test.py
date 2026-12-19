#!/usr/bin/env python3
"""Unit tests for e2e/playwright/_lib/ci-matrix.py."""

from __future__ import annotations

import contextlib
import importlib.util
import io
import json
import os
import subprocess
import tempfile
import unittest
from pathlib import Path
from unittest import mock

import yaml

SCRIPT_PATH = Path(__file__).with_name("ci-matrix.py")
spec = importlib.util.spec_from_file_location("ci_matrix", SCRIPT_PATH)
assert spec is not None and spec.loader is not None
ci_matrix = importlib.util.module_from_spec(spec)
spec.loader.exec_module(ci_matrix)

BUILD_SCRIPT_PATH = Path(__file__).with_name("build-images.py")
build_spec = importlib.util.spec_from_file_location("build_images", BUILD_SCRIPT_PATH)
assert build_spec is not None and build_spec.loader is not None
build_images = importlib.util.module_from_spec(build_spec)
build_spec.loader.exec_module(build_images)


def parse_kv_lines(text: str) -> dict[str, object]:
    result: dict[str, object] = {}
    for line in text.strip().splitlines():
        key, value = line.split("=", 1)
        result[key] = json.loads(value)
    return result


class CiMatrixTests(unittest.TestCase):
    def setUp(self) -> None:
        self._tmp = tempfile.TemporaryDirectory(prefix="ci-matrix-test-")
        self.tmp_dir = Path(self._tmp.name)

    def tearDown(self) -> None:
        self._tmp.cleanup()

    def _run_with_suites(
        self,
        suites_doc: dict[str, object],
        argv: list[str] | None = None,
        env: dict[str, str] | None = None,
    ) -> tuple[int, str, str]:
        suites_file = self.tmp_dir / "suites.yaml"
        suites_file.write_text(yaml.safe_dump(suites_doc), encoding="utf-8")
        stdout = io.StringIO()
        stderr = io.StringIO()
        with (
            mock.patch.object(ci_matrix, "SUITES_YAML", suites_file),
            mock.patch("sys.argv", ["ci-matrix.py", *(argv or [])]),
            mock.patch.dict("os.environ", env or {}, clear=False),
            contextlib.redirect_stdout(stdout),
            contextlib.redirect_stderr(stderr),
        ):
            rc = ci_matrix.main()
        return rc, stdout.getvalue(), stderr.getvalue()

    def test_excludes_suites_owned_by_another_workflow(self) -> None:
        rc, out, err = self._run_with_suites(
            {
                "suites": {
                    "mq-hub": {"images": ["mq-hub"]},
                    "auth-hub": {
                        "images": ["auth-hub"],
                        "workflow": "e2e-playwright.yml",
                    },
                    "alt-backend": {"images": ["alt-backend"], "shards": 2},
                    "alt-frontend-sv": {
                        "images": ["alt-frontend-sv"],
                        "shards": 3,
                        "workflow": "alt-frontend-sv.yml",
                    },
                    "proto-suite": {
                        "images": ["proto-suite"],
                        "workflow": "proto-contract.yaml",
                    },
                }
            }
        )
        self.assertEqual(rc, 0, msg=err)
        outputs = parse_kv_lines(out)
        self.assertEqual(outputs["single"], ["auth-hub", "mq-hub"])
        self.assertEqual(outputs["shardedBuild"], ["alt-backend"])
        self.assertEqual(
            outputs["shardedRun"],
            [
                {"suite": "alt-backend", "shard": "1/2", "index": "1"},
                {"suite": "alt-backend", "shard": "2/2", "index": "2"},
            ],
        )
        self.assertIs(outputs["hasSingle"], True)
        self.assertIs(outputs["hasSharded"], True)
        self.assertIn("alt-frontend-sv", err)
        self.assertIn("alt-frontend-sv.yml", err)
        self.assertIn("proto-suite", err)
        self.assertIn("proto-contract.yaml", err)

    def test_workflow_option_emits_matrices_for_selected_workflow(self) -> None:
        rc, out, err = self._run_with_suites(
            {
                "suites": {
                    "mq-hub": {"images": ["mq-hub"]},
                    "alt-backend": {"images": ["alt-backend"], "shards": 4},
                    "alt-frontend-sv": {
                        "images": ["alt-frontend-sv"],
                        "shards": 3,
                        "workflow": "alt-frontend-sv.yml",
                    },
                }
            },
            argv=["--workflow", "alt-frontend-sv.yml"],
        )
        self.assertEqual(rc, 0, msg=err)
        outputs = parse_kv_lines(out)
        self.assertEqual(outputs["single"], [])
        self.assertEqual(outputs["shardedBuild"], ["alt-frontend-sv"])
        self.assertEqual(
            outputs["shardedRun"],
            [
                {"suite": "alt-frontend-sv", "shard": "1/3", "index": "1"},
                {"suite": "alt-frontend-sv", "shard": "2/3", "index": "2"},
                {"suite": "alt-frontend-sv", "shard": "3/3", "index": "3"},
            ],
        )
        self.assertIs(outputs["hasSingle"], False)
        self.assertIs(outputs["hasSharded"], True)
        self.assertIn("mq-hub", err)
        self.assertIn("e2e-playwright.yml", err)

    def test_fails_when_suite_workflow_does_not_exist(self) -> None:
        rc, _out, err = self._run_with_suites(
            {
                "suites": {
                    "mq-hub": {"images": ["mq-hub"]},
                    "typo-suite": {
                        "images": ["typo-suite"],
                        "workflow": "nonexistent-workflow.yml",
                    },
                }
            }
        )
        self.assertEqual(rc, 1)
        self.assertIn("typo-suite", err)
        self.assertIn("nonexistent-workflow.yml", err)

    def test_fails_when_suite_workflow_is_not_bare_filename(self) -> None:
        rc, _out, err = self._run_with_suites(
            {
                "suites": {
                    "alt-frontend-sv": {
                        "images": ["alt-frontend-sv"],
                        "workflow": ".github/workflows/alt-frontend-sv.yml",
                    },
                }
            }
        )
        self.assertEqual(rc, 1)
        self.assertIn("alt-frontend-sv", err)
        self.assertIn(".github/workflows/alt-frontend-sv.yml", err)

    def test_has_sharded_false_when_only_sharded_suite_has_external_workflow(self) -> None:
        rc, out, err = self._run_with_suites(
            {
                "suites": {
                    "mq-hub": {"images": ["mq-hub"]},
                    "alt-frontend-sv": {
                        "images": ["alt-frontend-sv"],
                        "shards": 3,
                        "workflow": "alt-frontend-sv.yml",
                    },
                }
            }
        )
        self.assertEqual(rc, 0, msg=err)
        outputs = parse_kv_lines(out)
        self.assertEqual(outputs["single"], ["mq-hub"])
        self.assertEqual(outputs["shardedBuild"], [])
        self.assertEqual(outputs["shardedRun"], [])
        self.assertIs(outputs["hasSingle"], True)
        self.assertIs(outputs["hasSharded"], False)

    def test_github_flag_writes_filtered_matrices_to_github_output(self) -> None:
        gh_out = self.tmp_dir / "github_output.txt"
        rc, _, err = self._run_with_suites(
            {
                "suites": {
                    "mq-hub": {"images": ["mq-hub"]},
                    "alt-frontend-sv": {
                        "images": ["alt-frontend-sv"],
                        "shards": 3,
                        "workflow": "alt-frontend-sv.yml",
                    },
                }
            },
            argv=["--github"],
            env={"GITHUB_OUTPUT": str(gh_out)},
        )
        self.assertEqual(rc, 0, msg=err)
        outputs = parse_kv_lines(gh_out.read_text(encoding="utf-8"))
        self.assertEqual(outputs["single"], ["mq-hub"])
        self.assertNotIn("alt-frontend-sv", outputs["shardedBuild"])


class SelectiveBuildPlanTests(unittest.TestCase):
    SAMPLE_SUITES = {
        "suites": {
            "alt-backend": {
                "images": ["alt-backend", "alt-data-hub", "alt-backend-deps-stub"],
                "shards": 2,
            },
            "alt-harvester": {
                "images": ["alt-harvester", "alt-data-hub", "alt-backend-deps-stub"],
            },
            "alt-data-hub": {
                "images": ["alt-data-hub", "alt-backend-deps-stub"],
            },
            "mq-hub": {"images": ["mq-hub"]},
            "tag-generator": {"images": ["tag-generator", "mq-hub"]},
            "auth-hub": {"images": ["auth-hub"]},
            "recap-worker": {"images": ["recap-worker", "recap-pipeline-stub"]},
            "tts-speaker": {"images": []},
            "alt-frontend-sv": {
                "images": ["alt-frontend-sv"],
                "shards": 3,
                "workflow": "alt-frontend-sv.yml",
            },
        },
        "stubs": {
            "alt-backend-deps-stub": {"context": "e2e/stubs/alt-backend-deps-stub"},
            "recap-pipeline-stub": {"context": "e2e/stubs/recap-pipeline-stub"},
        },
    }

    SAMPLE_SERVICES = {
        "services": [
            {
                "name": "alt-backend",
                "build": {
                    "dir": "alt-backend",
                    "dockerfile": "alt-backend/Dockerfile.backend",
                    "args": {"BINARY": "backend"},
                },
            },
            {
                "name": "alt-harvester",
                "build": {
                    "dir": "alt-backend",
                    "dockerfile": "alt-backend/Dockerfile.backend",
                    "args": {"BINARY": "harvester"},
                },
            },
            {
                "name": "alt-data-hub",
                "build": {
                    "dir": "alt-backend",
                    "dockerfile": "alt-backend/Dockerfile.backend",
                    "args": {"BINARY": "datahub"},
                },
            },
            {"name": "mq-hub"},
            {"name": "tag-generator"},
            {"name": "auth-hub"},
            {"name": "recap-worker"},
            {"name": "alt-frontend-sv"},
        ]
    }

    def setUp(self) -> None:
        self._tmp = tempfile.TemporaryDirectory(prefix="ci-matrix-selective-")
        self.tmp_dir = Path(self._tmp.name)

    def tearDown(self) -> None:
        self._tmp.cleanup()

    def _run_plan(
        self,
        changed_files: list[str] | None = None,
        extra_argv: list[str] | None = None,
    ) -> tuple[int, dict[str, object], str]:
        suites_file = self.tmp_dir / "suites.yaml"
        services_file = self.tmp_dir / "services.yaml"
        suites_file.write_text(yaml.safe_dump(self.SAMPLE_SUITES), encoding="utf-8")
        services_file.write_text(yaml.safe_dump(self.SAMPLE_SERVICES), encoding="utf-8")

        argv = ["--plan-builds", *(extra_argv or [])]
        if changed_files is not None:
            cf = self.tmp_dir / "changed.txt"
            cf.write_text("\n".join(changed_files) + "\n", encoding="utf-8")
            argv.extend(["--changed-files", str(cf)])

        stdout = io.StringIO()
        stderr = io.StringIO()
        with (
            mock.patch.object(ci_matrix, "SUITES_YAML", suites_file),
            mock.patch.object(ci_matrix, "SERVICES_YAML", services_file),
            mock.patch("sys.argv", ["ci-matrix.py", *argv]),
            contextlib.redirect_stdout(stdout),
            contextlib.redirect_stderr(stderr),
        ):
            rc = ci_matrix.main()
        outputs = parse_kv_lines(stdout.getvalue()) if rc == 0 else {}
        return rc, outputs, stderr.getvalue()

    def test_single_service_change_keeps_all_suites_and_only_builds_changed_plus_stubs(self) -> None:
        rc, outputs, err = self._run_plan(["auth-hub/main.go"])
        self.assertEqual(rc, 0, msg=err)
        self.assertIs(outputs["buildAll"], False)
        self.assertEqual(
            outputs["changedImages"],
            ["alt-backend-deps-stub", "auth-hub", "recap-pipeline-stub"],
        )
        # All 7 single suites + 2 shards of alt-backend remain scheduled (ADR-000931).
        self.assertEqual(len(outputs["single"]), 7)
        self.assertEqual(len(outputs["singlePlan"]), 7)
        self.assertEqual(len(outputs["shardedRun"]), 2)
        # Shared build builds ONLY alt-backend-deps-stub once.
        self.assertIs(outputs["hasSharedBuilds"], True)
        self.assertEqual(
            outputs["sharedBuilds"],
            [{"name": "shared-images-alt-backend", "images": "alt-backend-deps-stub"}],
        )
        self.assertEqual(outputs["sharedImages"], ["alt-backend-deps-stub"])
        by_suite = {entry["suite"]: entry["sharedArtifact"] for entry in outputs["singlePlan"]}
        self.assertEqual(by_suite["alt-harvester"], "shared-images-alt-backend")
        self.assertEqual(by_suite["alt-data-hub"], "shared-images-alt-backend")
        self.assertEqual(by_suite["auth-hub"], "")
        self.assertEqual(by_suite["mq-hub"], "")
        self.assertEqual(by_suite["tag-generator"], "")
        for shard in outputs["shardedRun"]:
            self.assertEqual(shard["sharedArtifact"], "shared-images-alt-backend")

    def test_mq_hub_change_deduplicates_mq_hub_across_mq_hub_and_tag_generator(self) -> None:
        rc, outputs, err = self._run_plan(["mq-hub/app/main.go"])
        self.assertEqual(rc, 0, msg=err)
        self.assertIs(outputs["buildAll"], False)
        self.assertEqual(
            outputs["changedImages"],
            ["alt-backend-deps-stub", "mq-hub", "recap-pipeline-stub"],
        )
        shared_by_name = {entry["name"]: entry["images"] for entry in outputs["sharedBuilds"]}
        self.assertEqual(
            shared_by_name,
            {
                "shared-images-alt-backend": "alt-backend-deps-stub",
                "shared-images-mq-hub": "mq-hub",
            },
        )
        by_suite = {entry["suite"]: entry["sharedArtifact"] for entry in outputs["singlePlan"]}
        self.assertEqual(by_suite["mq-hub"], "shared-images-mq-hub")
        self.assertEqual(by_suite["tag-generator"], "shared-images-mq-hub")

    def test_alt_backend_dir_change_groups_all_three_binaries_into_one_shared_build(self) -> None:
        rc, outputs, err = self._run_plan(["alt-backend/app/handler.go"])
        self.assertEqual(rc, 0, msg=err)
        self.assertIs(outputs["buildAll"], False)
        self.assertEqual(
            outputs["sharedBuilds"],
            [
                {
                    "name": "shared-images-alt-backend",
                    "images": "alt-backend,alt-backend-deps-stub,alt-data-hub,alt-harvester",
                }
            ],
        )
        self.assertEqual(
            outputs["sharedImages"],
            ["alt-backend", "alt-backend-deps-stub", "alt-data-hub", "alt-harvester"],
        )

    def test_global_build_file_change_forces_build_all(self) -> None:
        rc, outputs, err = self._run_plan(["services.yaml"])
        self.assertEqual(rc, 0, msg=err)
        self.assertIs(outputs["buildAll"], True)
        self.assertIsInstance(outputs["changedImages"], list)
        self.assertIn("auth-hub", outputs["changedImages"])
        self.assertIn("tag-generator", outputs["changedImages"])
        self.assertIn("recap-worker", outputs["changedImages"])

    def test_build_all_flag_forces_full_rebuild_with_dedup(self) -> None:
        rc, outputs, err = self._run_plan(changed_files=None, extra_argv=["--build-all"])
        self.assertEqual(rc, 0, msg=err)
        self.assertIs(outputs["buildAll"], True)
        self.assertIsInstance(outputs["changedImages"], list)
        self.assertIn("auth-hub", outputs["changedImages"])
        self.assertIn("tag-generator", outputs["changedImages"])
        shared_by_name = {entry["name"]: entry["images"] for entry in outputs["sharedBuilds"]}
        self.assertIn("shared-images-alt-backend", shared_by_name)
        self.assertIn("shared-images-mq-hub", shared_by_name)

    def test_missing_changed_files_fails_safe_to_build_all(self) -> None:
        rc, outputs, err = self._run_plan(
            changed_files=None,
            extra_argv=["--changed-files", str(self.tmp_dir / "does-not-exist.txt")],
        )
        self.assertEqual(rc, 0, msg=err)
        self.assertIs(outputs["buildAll"], True)
        self.assertIsInstance(outputs["changedImages"], list)
        self.assertIn("auth-hub", outputs["changedImages"])


class BuildImagesSelectiveTests(unittest.TestCase):
    def setUp(self) -> None:
        self._tmp = tempfile.TemporaryDirectory(prefix="build-images-test-")
        self.tmp_dir = Path(self._tmp.name)
        # Create minimal directory layout & Dockerfiles matching SAMPLE_SUITES/SERVICES.
        for rel in (
            "alt-backend/Dockerfile.backend",
            "mq-hub/Dockerfile",
            "tag-generator/Dockerfile.tag-generator",
            "e2e/stubs/alt-backend-deps-stub/Dockerfile",
        ):
            p = self.tmp_dir / rel
            p.parent.mkdir(parents=True, exist_ok=True)
            p.write_text("FROM scratch\n", encoding="utf-8")

        self.suites_file = self.tmp_dir / "suites.yaml"
        self.services_file = self.tmp_dir / "services.yaml"
        self.suites_file.write_text(
            yaml.safe_dump(SelectiveBuildPlanTests.SAMPLE_SUITES), encoding="utf-8"
        )
        self.services_file.write_text(
            yaml.safe_dump(SelectiveBuildPlanTests.SAMPLE_SERVICES), encoding="utf-8"
        )

    def tearDown(self) -> None:
        self._tmp.cleanup()

    def _run_build(
        self, argv: list[str], subprocess_side_effect
    ) -> tuple[int, str, str, list[list[str]]]:
        recorded: list[list[str]] = []

        def fake_run(cmd, **kwargs):
            recorded.append(list(cmd))
            return subprocess_side_effect(cmd)

        stdout = io.StringIO()
        stderr = io.StringIO()
        with (
            mock.patch.object(build_images, "ROOT", self.tmp_dir),
            mock.patch.object(build_images, "SUITES_YAML", self.suites_file),
            mock.patch.object(build_images, "SERVICES_YAML", self.services_file),
            mock.patch.object(build_images.subprocess, "run", side_effect=fake_run),
            mock.patch.object(build_images.time, "sleep"),
            mock.patch("sys.argv", ["build-images.py", *argv]),
            contextlib.redirect_stdout(stdout),
            contextlib.redirect_stderr(stderr),
        ):
            rc = build_images.main()
        return rc, stdout.getvalue(), stderr.getvalue(), recorded

    def test_unchanged_service_pulls_main_and_tags_ci_while_skipping_preloaded(self) -> None:
        ok = mock.Mock(returncode=0)
        rc, _out, err, cmds = self._run_build(
            [
                "tag-generator",
                "--changed-images",
                '["mq-hub"]',
                "--skip-images",
                '["mq-hub"]',
            ],
            lambda _cmd: ok,
        )
        self.assertEqual(rc, 0, msg=err)
        self.assertEqual(
            cmds,
            [
                ["docker", "pull", "ghcr.io/kaikei-e/alt-tag-generator:main"],
                [
                    "docker",
                    "tag",
                    "ghcr.io/kaikei-e/alt-tag-generator:main",
                    "ghcr.io/kaikei-e/alt-tag-generator:ci",
                ],
            ],
        )

    def test_pull_failure_falls_back_to_docker_buildx_build(self) -> None:
        def side_effect(cmd):
            if cmd[:2] == ["docker", "pull"]:
                return mock.Mock(returncode=1)
            return mock.Mock(returncode=0)

        rc, _out, err, cmds = self._run_build(
            ["tag-generator", "--changed-images", "[]", "--skip-images", '["mq-hub"]'],
            side_effect,
        )
        self.assertEqual(rc, 0, msg=err)
        self.assertTrue(any(c[:3] == ["docker", "buildx", "build"] for c in cmds))
        self.assertIn("falling back to building", err.lower())

    def test_stub_is_never_pulled_from_ghcr_even_when_changed_images_is_empty(self) -> None:
        ok = mock.Mock(returncode=0)
        rc, _out, err, cmds = self._run_build(
            ["alt-data-hub", "--changed-images", "[]"],
            lambda _cmd: ok,
        )
        self.assertEqual(rc, 0, msg=err)
        # alt-data-hub pulls :main; alt-backend-deps-stub MUST build with buildx.
        self.assertIn(["docker", "pull", "ghcr.io/kaikei-e/alt-alt-data-hub:main"], cmds)
        build_cmds = [c for c in cmds if c[:3] == ["docker", "buildx", "build"]]
        self.assertEqual(len(build_cmds), 1)
        self.assertIn("ghcr.io/kaikei-e/alt-alt-backend-deps-stub:ci", build_cmds[0])

    def test_images_flag_builds_and_prints_explicit_image_list(self) -> None:
        ok = mock.Mock(returncode=0)
        rc, out, err, cmds = self._run_build(
            ["--images", "alt-backend,alt-backend-deps-stub", "--print-images"],
            lambda _cmd: ok,
        )
        self.assertEqual(rc, 0, msg=err)
        self.assertEqual(cmds, [])
        self.assertEqual(
            out.strip(),
            "ghcr.io/kaikei-e/alt-alt-backend:ci ghcr.io/kaikei-e/alt-alt-backend-deps-stub:ci",
        )

    def test_raw_ci_matrix_build_all_output_builds_unique_service_from_source(self) -> None:
        # Regression test: raw GITHUB_OUTPUT `changedImages=` value from
        # `ci-matrix.py --plan-builds --build-all` must cause build-images.py
        # to build non-shared unique service images from source, never pull :main.
        plan_stdout = io.StringIO()
        plan_stderr = io.StringIO()
        with (
            mock.patch.object(ci_matrix, "SUITES_YAML", self.suites_file),
            mock.patch.object(ci_matrix, "SERVICES_YAML", self.services_file),
            mock.patch("sys.argv", ["ci-matrix.py", "--plan-builds", "--build-all"]),
            contextlib.redirect_stdout(plan_stdout),
            contextlib.redirect_stderr(plan_stderr),
        ):
            plan_rc = ci_matrix.main()
        self.assertEqual(plan_rc, 0, msg=plan_stderr.getvalue())

        raw_kv = dict(
            line.split("=", 1)
            for line in plan_stdout.getvalue().splitlines()
            if "=" in line
        )
        raw_changed = raw_kv["changedImages"]
        raw_shared = raw_kv["sharedImages"]

        ok = mock.Mock(returncode=0)
        rc, _out, err, cmds = self._run_build(
            [
                "tag-generator",
                "--changed-images",
                raw_changed,
                "--skip-images",
                raw_shared,
            ],
            lambda _cmd: ok,
        )
        self.assertEqual(rc, 0, msg=err)
        self.assertFalse(any(c[:2] == ["docker", "pull"] for c in cmds), msg=f"unexpected pull: {cmds}")
        build_cmds = [c for c in cmds if c[:3] == ["docker", "buildx", "build"]]
        self.assertEqual(len(build_cmds), 1)
        self.assertIn("ghcr.io/kaikei-e/alt-tag-generator:ci", build_cmds[0])

    def test_parse_image_list_accepts_json_quoted_wildcard(self) -> None:
        self.assertEqual(build_images.parse_image_list('"*"'), (set(), True))
        self.assertEqual(build_images.parse_image_list("*"), (set(), True))


WORKFLOW_PATH = Path(__file__).resolve().parents[3] / ".github" / "workflows" / "e2e-playwright.yml"

STUB_CI_MATRIX = """\
import json, os, sys
with open(os.environ["STUB_ARGV_OUT"], "w", encoding="utf-8") as fh:
    json.dump(sys.argv[1:], fh)
"""


class PlanStepDiffBaseTests(unittest.TestCase):
    """Runs the plan job's matrix step against a local stack of branches."""

    def setUp(self) -> None:
        self._tmp = tempfile.TemporaryDirectory(prefix="e2e-plan-diff-")
        self.root = Path(self._tmp.name)
        self.git_env = {
            "PATH": os.environ["PATH"],
            "HOME": str(self.root),
            "GIT_CONFIG_GLOBAL": os.devnull,
            "GIT_CONFIG_NOSYSTEM": "1",
            "GIT_AUTHOR_NAME": "test",
            "GIT_AUTHOR_EMAIL": "test@example.com",
            "GIT_COMMITTER_NAME": "test",
            "GIT_COMMITTER_EMAIL": "test@example.com",
        }
        upstream = self.root / "upstream"
        upstream.mkdir()
        self._git(upstream, "init", "-q", "-b", "main")
        self._commit(upstream, "README.md", "base\n")
        self.work = self.root / "work"
        self._git(self.root, "clone", "-q", str(upstream), str(self.work))
        self._git(self.work, "checkout", "-q", "-b", "lower")
        self.lower_sha = self._commit(self.work, "alt-backend/app/lower.go", "package app\n")
        self._git(self.work, "checkout", "-q", "-b", "upper")
        self.upper_sha = self._commit(self.work, "knowledge-sovereign/app/upper.go", "package app\n")
        self.main_sha = self._git(self.work, "rev-parse", "origin/main").strip()
        stub = self.work / "e2e" / "playwright" / "_lib" / "ci-matrix.py"
        stub.parent.mkdir(parents=True)
        stub.write_text(STUB_CI_MATRIX, encoding="utf-8")

    def tearDown(self) -> None:
        self._tmp.cleanup()

    def _git(self, cwd: Path, *args: str) -> str:
        return subprocess.run(
            ["git", *args], cwd=cwd, env=self.git_env, check=True, capture_output=True, text=True
        ).stdout

    def _commit(self, repo: Path, rel: str, content: str) -> str:
        path = repo / rel
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(content, encoding="utf-8")
        self._git(repo, "add", rel)
        self._git(repo, "commit", "-q", "-m", f"add {rel}")
        return self._git(repo, "rev-parse", "HEAD").strip()

    def _matrix_step_script(self) -> str:
        workflow = yaml.safe_load(WORKFLOW_PATH.read_text(encoding="utf-8"))
        steps = workflow["jobs"]["plan"]["steps"]
        return next(step["run"] for step in steps if step.get("id") == "matrix")

    def _run_plan(self, base_sha: str) -> tuple[list[str], list[str]]:
        changed_file = self.root / "changed.txt"
        argv_out = self.root / "argv.json"
        env = {
            **self.git_env,
            "EVENT_NAME": "pull_request",
            "PR_BASE_SHA": base_sha,
            "PR_HEAD_SHA": self.upper_sha,
            "PUSH_BEFORE": "",
            "GITHUB_SHA": self.upper_sha,
            "CHANGED_FILE": str(changed_file),
            "STUB_ARGV_OUT": str(argv_out),
        }
        subprocess.run(
            ["bash", "--noprofile", "--norc", "-eo", "pipefail", "-c", self._matrix_step_script()],
            cwd=self.work,
            env=env,
            check=True,
            capture_output=True,
            text=True,
        )
        argv = json.loads(argv_out.read_text(encoding="utf-8"))
        changed = changed_file.read_text(encoding="utf-8").splitlines() if changed_file.exists() else []
        return argv, changed

    def test_stacked_pr_counts_lower_branch_changes(self) -> None:
        argv, changed = self._run_plan(self.lower_sha)
        self.assertIn("--changed-files", argv)
        self.assertNotIn("--build-all", argv)
        self.assertEqual(
            sorted(changed), ["alt-backend/app/lower.go", "knowledge-sovereign/app/upper.go"]
        )

    def test_main_based_pr_keeps_its_own_changes(self) -> None:
        argv, changed = self._run_plan(self.main_sha)
        self.assertIn("--changed-files", argv)
        self.assertEqual(
            sorted(changed), ["alt-backend/app/lower.go", "knowledge-sovereign/app/upper.go"]
        )

    def test_pr_behind_main_counts_main_side_changes(self) -> None:
        self._commit(self.root / "upstream", "tag-generator/app/main.py", "print()\n")
        argv, changed = self._run_plan(self.lower_sha)
        self.assertIn("--changed-files", argv)
        self.assertIn("tag-generator/app/main.py", changed)

    def test_unreachable_main_builds_everything(self) -> None:
        self._git(self.work, "remote", "set-url", "origin", str(self.root / "missing"))
        self._git(self.work, "update-ref", "-d", "refs/remotes/origin/main")
        argv, _ = self._run_plan(self.lower_sha)
        self.assertIn("--build-all", argv)
        self.assertNotIn("--changed-files", argv)


if __name__ == "__main__":
    unittest.main()

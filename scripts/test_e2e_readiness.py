"""Verify run-e2e.sh node readiness fails fast on dead server processes."""

import os
from pathlib import Path
import re
import signal
import subprocess
import tempfile
import time
import unittest

ROOT = Path(__file__).resolve().parents[1]
SCRIPT = ROOT / "test/e2e/run-e2e.sh"


def extract_functions() -> str:
    text = SCRIPT.read_text(encoding="utf-8")
    blocks = []
    for name in ("fail", "wait_http", "wait_node_ready"):
        m = re.search(rf"^{name}\(\) \{{[^\n]*\}}\n|^{name}\(\) \{{\n.*?^\}}\n", text, flags=re.M | re.S)
        if not m:
            raise AssertionError(f"function {name}() not found in {SCRIPT}")
        blocks.append(m.group(0))
    return "\n".join(blocks)


class ReadinessLivenessTest(unittest.TestCase):
    def run_bash(self, body: str, cwd: str, timeout_s: float = 15.0):
        script = f"set -euo pipefail\n{extract_functions()}\n{body}\n"
        p = subprocess.Popen(
            ["bash", "-c", script],
            cwd=cwd,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            text=True,
            start_new_session=True,
        )
        try:
            out, err = p.communicate(timeout=timeout_s)
            return p.returncode, out, err
        except subprocess.TimeoutExpired:
            os.killpg(p.pid, signal.SIGKILL)
            out, err = p.communicate()
            raise AssertionError(
                f"bash command timed out after {timeout_s}s (did not fail fast on dead PID): {err[-400:]}"
            )

    def test_wait_node_ready_fails_fast_when_node_process_died(self):
        with tempfile.TemporaryDirectory() as tmp:
            pid_dir = Path(tmp) / "pids"
            log_dir = Path(tmp) / "logs"
            cert_dir = Path(tmp) / "certs"
            for d in (pid_dir, log_dir, cert_dir):
                d.mkdir()
            # Spawn a child that exits immediately and reap it so kill -0 fails.
            dead = subprocess.Popen(["bash", "-c", "exit 1"])
            dead.wait(timeout=5)
            (pid_dir / "openstor-1.pid").write_text(f"{dead.pid}\n", encoding="utf-8")
            env_exports = (
                f'PID_DIR="{pid_dir}"; LOG_DIR="{log_dir}"; CERT_DIR="{cert_dir}"; '
                'CERT_HOST="127.0.0.1"; '
            )
            start = time.monotonic()
            rc, _, err = self.run_bash(env_exports + "wait_node_ready openstor 1", tmp, timeout_s=15.0)
            elapsed = time.monotonic() - start
            self.assertEqual(rc, 1, f"expected fail exit 1, got {rc}, stderr={err}")
            self.assertLess(elapsed, 10.0, f"dead node check took {elapsed:.1f}s, expected immediate failure")
            self.assertIn("process exited before becoming ready", err)

    def test_wait_http_distinguishes_dead_pid_from_timeout(self):
        with tempfile.TemporaryDirectory() as tmp:
            cert_dir = Path(tmp) / "certs"
            cert_dir.mkdir()
            dead = subprocess.Popen(["bash", "-c", "exit 1"])
            dead.wait(timeout=5)
            dead_pid_file = Path(tmp) / "dead.pid"
            dead_pid_file.write_text(f"{dead.pid}\n", encoding="utf-8")

            sleeper = subprocess.Popen(["sleep", "30"])
            try:
                live_pid_file = Path(tmp) / "live.pid"
                live_pid_file.write_text(f"{sleeper.pid}\n", encoding="utf-8")
                snippet = (
                    f'CERT_DIR="{cert_dir}"; '
                    'rc_live=0; rc_dead=0; '
                    f'wait_http "https://127.0.0.1:1/unready" 2 "{live_pid_file}" || rc_live=$?; '
                    f'wait_http "https://127.0.0.1:1/unready" 90 "{dead_pid_file}" || rc_dead=$?; '
                    'echo "live=$rc_live dead=$rc_dead"'
                )
                rc, out, err = self.run_bash(snippet, tmp, timeout_s=15.0)
                self.assertEqual(rc, 0, err)
                self.assertIn("live=1 dead=2", out, f"unexpected exit codes: {out.strip()}")
            finally:
                sleeper.terminate()
                sleeper.wait(timeout=5)

    def test_wait_node_ready_accepts_ready_node_with_live_pid(self):
        with tempfile.TemporaryDirectory() as tmp:
            pid_dir = Path(tmp) / "pids"
            log_dir = Path(tmp) / "logs"
            cert_dir = Path(tmp) / "certs"
            for d in (pid_dir, log_dir, cert_dir):
                d.mkdir()
            sleeper = subprocess.Popen(["sleep", "30"])
            try:
                (pid_dir / "openstor-1.pid").write_text(f"{sleeper.pid}\n", encoding="utf-8")
                body = (
                    f'PID_DIR="{pid_dir}"; LOG_DIR="{log_dir}"; CERT_DIR="{cert_dir}"; CERT_HOST="127.0.0.1"\n'
                    'curl() { return 0; }\n'
                    'wait_node_ready openstor 1\n'
                    'echo "READY_OK"\n'
                )
                rc, out, err = self.run_bash(body, tmp, timeout_s=10.0)
                self.assertEqual(rc, 0, err)
                self.assertIn("READY_OK", out)
            finally:
                sleeper.terminate()
                sleeper.wait(timeout=5)


if __name__ == "__main__":
    unittest.main()

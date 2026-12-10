import json
import shutil
import subprocess
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))

from router_matrix_eval import (
    ARMS,
    METRIC_NOTES,
    REQUIRED_METRICS,
    compute_arm_metrics,
    estimate_cost_usd,
    require_paid_authorization,
)


def _find_go():
    go_bin = shutil.which("go")
    if go_bin:
        return go_bin
    candidate = Path("/tmp/hc-router-baseline/golang.org/toolchain@v0.0.1-go1.24.12.linux-amd64/bin/go")
    return str(candidate) if candidate.is_file() else None


class RouterMatrixEvalTest(unittest.TestCase):
    def test_seven_arms_and_required_metrics_defined(self):
        self.assertEqual(
            ARMS,
            (
                "native",
                "hc-current",
                "caveman",
                "index",
                "progressive",
                "token-router",
                "full-router",
            ),
        )
        self.assertEqual(len(REQUIRED_METRICS), 21)

    def test_recall_accepts_parts_for_reencoded_entities(self):
        from router_matrix_eval import _recall
        view = "# root: src/gen/\n## a.rs\nnumber\ttitle"
        self.assertEqual(_recall(view, ["src/gen/a.rs", '"number":']), 0.0)
        self.assertEqual(_recall(view, [("src/gen/", "a.rs"), "number"]), 1.0)

    def test_compute_arm_metrics_schema_and_values(self):
        records = [
            {
                "scenario": "s1",
                "success": True,
                "input_tokens": 1000,
                "output_tokens": 20,
                "cached_input_tokens": 200,
                "cache_write_tokens": 0,
                "bytes_before": 4000,
                "bytes_after": 500,
                "latency_ms": 10.0,
                "recoveries": 1,
                "recovered_tokens": 50,
                "reruns": 0,
                "calls": 2,
                "retries": 0,
                "fact_recall": 1.0,
                "entity_recall": 1.0,
                "exact_match": True,
                "cache_invalidations": 0,
                "storage_overhead_bytes": 4200,
            },
            {
                "scenario": "s2",
                "success": False,
                "input_tokens": 500,
                "output_tokens": 10,
                "cached_input_tokens": 100,
                "cache_write_tokens": 0,
                "bytes_before": 2000,
                "bytes_after": 2000,
                "latency_ms": 30.0,
                "recoveries": 0,
                "recovered_tokens": 0,
                "reruns": 1,
                "calls": 1,
                "retries": 1,
                "fact_recall": 0.5,
                "entity_recall": 0.5,
                "exact_match": False,
                "cache_invalidations": 1,
                "storage_overhead_bytes": 0,
            },
        ]
        metrics = compute_arm_metrics(records, model="gpt-5.4")
        self.assertEqual(set(metrics.keys()), set(REQUIRED_METRICS))
        self.assertEqual(metrics["success_rate"], 0.5)
        self.assertIn("proxy", METRIC_NOTES["success_rate"])
        self.assertEqual(metrics["input_tokens"], 1500)
        self.assertEqual(metrics["output_tokens"], 30)
        self.assertEqual(metrics["cached_input_tokens"], 300)
        self.assertEqual(metrics["bytes_before"], 6000)
        self.assertEqual(metrics["bytes_after"], 2500)
        self.assertEqual(metrics["recoveries"], 1)
        self.assertEqual(metrics["recovered_tokens"], 50)
        self.assertEqual(metrics["reruns"], 1)
        self.assertEqual(metrics["calls"], 3)
        self.assertEqual(metrics["retries"], 1)
        self.assertEqual(metrics["fact_recall"], 0.75)
        self.assertEqual(metrics["entity_recall"], 0.75)
        self.assertEqual(metrics["exact_match"], 0.5)
        self.assertEqual(metrics["cache_invalidations"], 1)
        self.assertEqual(metrics["storage_overhead_bytes"], 4200)
        self.assertEqual(
            metrics["estimated_cost_usd"],
            estimate_cost_usd(1500, 30, cached_input_tokens=300, model="gpt-5.4"),
        )

    def test_allow_paid_guard(self):
        with self.assertRaises(RuntimeError):
            require_paid_authorization(False)
        require_paid_authorization(True)

        script = Path(__file__).resolve().parent / "router_matrix_eval.py"
        proc = subprocess.run(
            [sys.executable, str(script), "/nonexistent/hypercomp", "--live"],
            text=True,
            capture_output=True,
        )
        self.assertNotEqual(proc.returncode, 0)
        self.assertIn("--allow-paid", proc.stderr)

    def test_fallback_calibration_and_invariants(self):
        go_bin = _find_go()
        if not go_bin:
            self.skipTest("go binary not available")
        repo_root = Path(__file__).resolve().parents[1]
        est = subprocess.run(
            [go_bin, "run", "./tests/routerprobe", "estimate"],
            cwd=repo_root,
            input=json.dumps([
                "The test suite ran 248 tests successfully and 2 tests failed.",
                '{"suite":"auth","passed":248,"failed":2,"lease_limit_ms":17}',
            ]),
            text=True,
            capture_output=True,
            check=True,
        )
        counts = json.loads(est.stdout)
        self.assertEqual(len(counts), 2)
        self.assertTrue(all(c["Estimated"] is True and c["Tokens"] > 0 for c in counts))
        # Fallback estimator includes conservative safety margin (>=10 tokens for 248-test prose).
        self.assertGreaterEqual(counts[0]["Tokens"], 10)
        self.assertGreaterEqual(counts[1]["Tokens"], 15)

        inv = subprocess.run(
            [go_bin, "run", "./tests/routerprobe", "invariants"],
            cwd=repo_root,
            input=json.dumps([
                {"Original": "exit code 2\nwarning: must not exceed 17 ms\n", "View": "ok\n"},
                {"Original": "exit code 2\nwarning: must not exceed 17 ms\n", "View": "exit code 2\nwarning: must not exceed 17 ms\n"},
            ]),
            text=True,
            capture_output=True,
            check=True,
        )
        reports = json.loads(inv.stdout)
        self.assertFalse(reports[0]["passed"])
        self.assertTrue(reports[1]["passed"])


if __name__ == "__main__":
    unittest.main()

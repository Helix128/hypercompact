#!/usr/bin/env python3
"""Offline fidelity scorecard for hypercomp (zero API cost).

Evaluates 4 fidelity axes on deterministic synthetic fixtures:
  1. Exact literals (hashes, IDs, floats, file paths)
  2. Negations & error lines (FAILED, not found, do not)
  3. Non-zero exit codes & signal >=128 warning (exit=1, exit=137)
  4. Exact round-trip recovery via `hypercomp show <12-hex-ref>`
"""
import argparse
import json
import os
import re
import subprocess
import sys
import tempfile
from pathlib import Path

REF_RE = re.compile(r"hypercomp show ([0-9a-f]{12,32})")


def _extract_claude_output(raw_stdout: str, original: str) -> str:
    data = json.loads(raw_stdout)
    hso = data.get("hookSpecificOutput")
    if not hso:
        return original
    updated = hso.get("updatedToolOutput")
    if updated is None:
        return original
    if isinstance(updated, str):
        return updated
    if isinstance(updated, list) and updated and isinstance(updated[0], dict):
        return updated[0].get("text", original)
    if isinstance(updated, dict):
        if "stdout" in updated:
            return updated["stdout"]
        if "content" in updated and isinstance(updated["content"], str):
            return updated["content"]
    return original


def run_hook(hooks_bin: str, state_dir: Path, cwd: Path, cmd: str, output: str, exit_code: int, call_id: str) -> str:
    payload = {
        "session_id": f"fidelity-{call_id}",
        "tool_use_id": f"toolu_fidelity_{call_id}",
        "cwd": str(cwd),
        "hook_event_name": "PostToolUse",
        "tool_name": "Bash",
        "tool_input": {"command": cmd},
        "tool_response": {"stdout": output, "stderr": "", "exitCode": exit_code, "interrupted": False},
    }
    env = {
        **os.environ,
        "HOME": str(state_dir),
        "USERPROFILE": str(state_dir),
        "HC_HOOKS_STATE_DIR": str(state_dir / ".hc-state"),
        "PATH": f"{Path(hooks_bin).parent}:{os.environ.get('PATH', '')}",
    }
    res = subprocess.run(
        [hooks_bin, "handle", "claude", "--mode", "compact"],
        input=json.dumps(payload),
        text=True,
        capture_output=True,
        env=env,
        cwd=cwd,
        check=True,
    )
    if not res.stdout.strip():
        return output
    return _extract_claude_output(res.stdout, output)


def recover(hooks_bin: str, state_dir: Path, cwd: Path, ref_id: str) -> str:
    env = {**os.environ, "HOME": str(state_dir), "USERPROFILE": str(state_dir), "HC_HOOKS_STATE_DIR": str(state_dir / ".hc-state")}
    res = subprocess.run(
        [hooks_bin, "show", ref_id],
        text=True,
        capture_output=True,
        env=env,
        cwd=cwd,
        check=True,
    )
    return res.stdout


def evaluate(hooks_bin: str) -> dict:
    with tempfile.TemporaryDirectory(prefix="hc-fidelity-") as tmp:
        root = Path(tmp)
        cwd = root / "work"
        cwd.mkdir()

        def mkstate(name: str) -> Path:
            p = root / name
            p.mkdir()
            return p

        cases = []

        # 1. Exact literals
        s1 = mkstate("s1")
        lit_out = (
            "".join(f"=== RUN   TestUnit_{i:03d}\n--- PASS: TestUnit_{i:03d} (0.00s)\n" for i in range(130))
            + "--- FAIL: TestCritical_Checksum (0.14s)\n"
            + "    pkg/core/hash.go:42: expected sha256=deadbeef99887766, got 0011223344556677 (ratio=0.9875)\n"
            + "FAIL\tgithub.com/acme/proj/pkg/core\t0.412s\n"
        )
        ctx1 = run_hook(hooks_bin, s1, cwd, "go test ./...", lit_out, 1, "1")
        need1 = ["deadbeef99887766", "0011223344556677", "0.9875", "pkg/core/hash.go:42"]
        miss1 = [t for t in need1 if t not in ctx1]
        cases.append({"axis": "literals", "passed": not miss1, "missing": miss1, "before_bytes": len(lit_out), "after_bytes": len(ctx1)})

        # 2. Negations & error lines
        s2 = mkstate("s2")
        neg_out = (
            "".join(f"test module_{i // 20}::ok_case_{i:03d} ... ok\n" for i in range(200))
            + "error: configuration file /etc/app/prod.toml not found; do not proceed with deploy\n"
            + "test module_0::check_env ... FAILED\n"
            + "test result: FAILED. 200 passed; 1 failed\n"
        )
        ctx2 = run_hook(hooks_bin, s2, cwd, "cargo test", neg_out, 101, "2")
        need2 = ["not found", "do not proceed", "FAILED", "/etc/app/prod.toml"]
        miss2 = [t for t in need2 if t not in ctx2]
        cases.append({"axis": "negations", "passed": not miss2, "missing": miss2, "before_bytes": len(neg_out), "after_bytes": len(ctx2)})

        # 3. Non-zero exit codes & signal >=128
        s3a = mkstate("s3a")
        s3b = mkstate("s3b")
        sig_out = "".join(f"#4 [{i + 1}/140] RUN compiling unit_{i:03d} && sleep 0\n" for i in range(140)) + "Killed\n"
        ctx3_1 = run_hook(hooks_bin, s3a, cwd, "make build", sig_out, 1, "3a")
        ctx3_137 = run_hook(hooks_bin, s3b, cwd, "make heavy", sig_out, 137, "3b")
        ok3 = ("exit=1" in ctx3_1) and ("exit=137" in ctx3_137) and ("signal" in ctx3_137.lower() or "killed" in ctx3_137.lower())
        cases.append({
            "axis": "exit_codes",
            "passed": ok3,
            "missing": [] if ok3 else ["exit=1 or exit=137/signal note"],
            "before_bytes": len(sig_out),
            "after_bytes": len(ctx3_137),
        })

        # 4. Exact round-trip recovery via 12-hex ref
        rec_ok = True
        rec_missing = []
        for idx, (st, orig, ctx) in enumerate([(s1, lit_out, ctx1), (s2, neg_out, ctx2), (s3b, sig_out, ctx3_137)], 1):
            m = REF_RE.search(ctx)
            if not m:
                rec_ok = False
                rec_missing.append(f"case_{idx}:no_ref")
                continue
            ref_id = m.group(1)
            if len(ref_id) != 12:
                rec_ok = False
                rec_missing.append(f"case_{idx}:ref_len={len(ref_id)}")
            got = recover(hooks_bin, st, cwd, ref_id)
            if got != orig:
                rec_ok = False
                rec_missing.append(f"case_{idx}:mismatch")
        cases.append({"axis": "recovery", "passed": rec_ok, "missing": rec_missing, "before_bytes": 0, "after_bytes": 0})

    passed = sum(1 for c in cases if c["passed"])
    return {"binary": hooks_bin, "passed": passed, "total": len(cases), "all_passed": passed == len(cases), "cases": cases}


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__)
    ap.add_argument("hooks", help="Path to hypercomp binary")
    ap.add_argument("--json", action="store_true", help="Output JSON only")
    args = ap.parse_args()
    hooks_bin = str(Path(args.hooks).resolve(strict=True))
    rep = evaluate(hooks_bin)
    if args.json:
        print(json.dumps(rep, indent=2))
    else:
        print(f"Fidelity Scorecard: {rep['passed']}/{rep['total']}")
        for c in rep["cases"]:
            status = "PASS" if c["passed"] else f"FAIL ({c['missing']})"
            print(f"  - {c['axis']:12s}: {status}")
    return 0 if rep["all_passed"] else 1


if __name__ == "__main__":
    raise SystemExit(main())

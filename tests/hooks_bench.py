#!/usr/bin/env python3
"""Local deterministic benchmark for hypercomp across parsers, tools, and agents."""

import json
import math
import os
import re
import statistics
import subprocess
import sys
import tempfile
import time
from pathlib import Path

REF_RE = re.compile(r"hypercomp show ([0-9a-f]{12,32})")


def percentile(values, pct):
    if not values:
        return 0.0
    ordered = sorted(values)
    idx = (len(ordered) - 1) * (pct / 100.0)
    lo = math.floor(idx)
    hi = math.ceil(idx)
    if lo == hi:
        return round(ordered[lo], 2)
    frac = idx - lo
    return round(ordered[lo] + (ordered[hi] - ordered[lo]) * frac, 2)


def make_fixtures():
    cargo_progress = (
        "    Blocking waiting for file lock on build directory\n" * 120
        + "warning: bench_progress_sentinel\n"
        + "test result: ok. 12 passed; 0 failed; 0 ignored; 0 measured; 0 filtered out\n"
    )
    cargo_tests = (
        "running 150 tests\n"
        + "".join(f"test module_{i // 10}::test_case_{i:03d} ... ok\n" for i in range(150))
        + "\ntest result: ok. 150 passed; 0 failed; 0 ignored; 0 measured; 0 filtered out; finished in 0.12s\n"
    )
    go_tests = (
        "".join(
            f"=== RUN   TestWorker_{i:03d}\n--- PASS: TestWorker_{i:03d} (0.00s)\n"
            for i in range(120)
        )
        + "PASS\nok  \tgithub.com/example/worker\t0.142s\n"
    )
    pytest_out = (
        "".join(
            f"tests/test_pipeline_{i // 20}.py::test_step_{i:03d} PASSED [{((i + 1) * 100) // 140:3d}%]\n"
            for i in range(140)
        )
        + "============================== 140 passed in 0.42s =============================\n"
    )
    vitest_out = (
        "".join(f" ✓ src/components/widget_{i:03d}.test.ts (12ms)\n" for i in range(120))
        + "\n Test Files  120 passed (120)\n      Tests  360 passed (360)\n"
    )
    build_progress = (
        "".join(f"#4 [{i + 1}/120] RUN echo compiling layer {i:03d} && sleep 0\n" for i in range(120))
        + "Successfully built deadbeef0001\n"
    )
    mcp_json = json.dumps(
        [
            {
                "id": 1000 + i,
                "state": "open",
                "title": f"Issue {i:03d}: stabilize parser",
                "user": {"login": f"dev_{i % 5}", "id": i + 10},
                "labels": [{"name": "bug"}, {"name": "hooks"}],
            }
            for i in range(60)
        ],
        indent=2,
    )
    grep_hits = "".join(
        f"internal/very/long/package/path/mod_{i // 12}.go:{i + 1}:func handleItem_{i}() error {{\n"
        for i in range(140)
    )
    nav_block = (
        "<nav><ul><li>Home</li><li>Docs</li><li>Pricing</li><li>Blog</li>"
        "<li>Login</li><li>Sign Up</li></ul></nav>\n"
    )
    web_boilerplate = (
        "<html><head><title>Reference</title></head><body>\n"
        + nav_block * 45
        + "<main><h1>API Reference</h1><p>Use hypercomp show &lt;id&gt; to recover exact bytes.</p></main>\n"
        + "<footer>Copyright 2026 Example Corp. All rights reserved. Privacy Terms.</footer>\n"
        + "</body></html>\n"
    )
    literal_control = "test result: ok. 2 passed; 0 failed\nALPHA_LITERAL_SENTINEL\n"
    git_diff = (
        "diff --git a/src/lib.rs b/src/lib.rs\nindex 1111111..2222222 100644\n--- a/src/lib.rs\n+++ b/src/lib.rs\n"
        + "".join(f"+let line_{i} = {i};\n" for i in range(300))
    )
    failing_test = (
        "".join(f"test module_{i // 10}::test_case_{i:03d} ... ok\n" for i in range(130))
        + "test module_0::test_fail ... FAILED\n"
        + "test result: FAILED. 130 passed; 1 failed\n"
    )
    rg_search = "".join(
        f"internal/very/long/package/path/mod_{i // 12}.go:{i + 1}:func handleItem_{i}() error {{\n"
        for i in range(140)
    )
    find_paths = "".join(
        f"internal/very/long/package/path/sub_{i % 6}/file_{i:03d}.go\n"
        for i in range(120)
    )
    gh_json = json.dumps(
        [
            {"number": 200 + i, "state": "OPEN", "title": f"PR {i:03d}: improve hooks"}
            for i in range(80)
        ],
        indent=2,
    )
    generic_log = (
        "".join(
            f"[2026-12-01 10:00:{i % 60:02d}] worker={i % 4} addr=0x{i * 4096:08x} processed item {i:03d} ok\n"
            for i in range(180)
        )
        + "warning: generic_log_sentinel\n"
    )
    generic_huge = "".join(
        "warning: middle_unstructured_sentinel\n"
        if i == 110
        else f"line_{i:03d} alpha_{i * 3} beta_{'x' * ((i % 13) + 5)} gamma_{i * 7} delta_{'y' * ((i % 11) + 5)} payload_data\n"
        for i in range(220)
    )
    return {
        "cargo-progress": cargo_progress,
        "cargo-tests": cargo_tests,
        "go-tests": go_tests,
        "pytest": pytest_out,
        "vitest": vitest_out,
        "build-progress": build_progress,
        "rg-search": rg_search,
        "find-paths": find_paths,
        "gh-json": gh_json,
        "generic-log": generic_log,
        "generic-huge": generic_huge,
        "mcp-json": mcp_json,
        "grep-hits": grep_hits,
        "web-boilerplate": web_boilerplate,
        "literal-control": literal_control,
        "git-diff": git_diff,
        "failing-test": failing_test,
    }


def write_fake_bins(bindir: Path, fixtures: dict):
    fixtures_dir = bindir / "_fixtures"
    fixtures_dir.mkdir(parents=True, exist_ok=True)
    for name, text in fixtures.items():
        (fixtures_dir / name).write_text(text)

    cargo_script = f"""#!/bin/sh
case "$*" in
  *cargo-progress*) cat "{fixtures_dir / 'cargo-progress'}" ;;
  *cargo-tests*) cat "{fixtures_dir / 'cargo-tests'}" ;;
  *literal-control*) cat "{fixtures_dir / 'literal-control'}" ;;
  *failing-test*) cat "{fixtures_dir / 'failing-test'}"; exit 1 ;;
  *) cat "{fixtures_dir / 'cargo-progress'}" ;;
esac
"""
    (bindir / "cargo").write_text(cargo_script)
    (bindir / "cargo").chmod(0o700)

    (bindir / "go").write_text(f'#!/bin/sh\ncat "{fixtures_dir / "go-tests"}"\n')
    (bindir / "go").chmod(0o700)

    (bindir / "pytest").write_text(f'#!/bin/sh\ncat "{fixtures_dir / "pytest"}"\n')
    (bindir / "pytest").chmod(0o700)

    (bindir / "npx").write_text(f'#!/bin/sh\ncat "{fixtures_dir / "vitest"}"\n')
    (bindir / "npx").chmod(0o700)

    (bindir / "docker").write_text(f'#!/bin/sh\ncat "{fixtures_dir / "build-progress"}"\n')
    (bindir / "docker").chmod(0o700)

    (bindir / "git").write_text(f'#!/bin/sh\ncat "{fixtures_dir / "git-diff"}"\n')
    (bindir / "git").chmod(0o700)

    (bindir / "rg").write_text(f'#!/bin/sh\ncat "{fixtures_dir / "rg-search"}"\n')
    (bindir / "rg").chmod(0o700)

    (bindir / "find").write_text(f'#!/bin/sh\ncat "{fixtures_dir / "find-paths"}"\n')
    (bindir / "find").chmod(0o700)

    (bindir / "gh").write_text(f'#!/bin/sh\ncat "{fixtures_dir / "gh-json"}"\n')
    (bindir / "gh").chmod(0o700)

    (bindir / "make").write_text(f'#!/bin/sh\ncat "{fixtures_dir / "generic-log"}"\n')
    (bindir / "make").chmod(0o700)

    (bindir / "python3").write_text(f'#!/bin/sh\ncat "{fixtures_dir / "generic-huge"}"\n')
    (bindir / "python3").chmod(0o700)


def extract_claude_output(raw_stdout: str, original: str) -> str:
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


def verify_show(exe_cmd, ref_id: str, expected: str, work: Path, env: dict) -> bool:
    res = subprocess.run(
        exe_cmd + ["show", ref_id],
        cwd=work,
        env=env,
        capture_output=True,
        check=False,
    )
    return res.returncode == 0 and res.stdout == expected.encode()


def run_shell_case(exe_cmd, agent: str, cmd: str, original: str, expected_rc: int, work: Path, env: dict, *, expect_compacted: bool):
    t0 = time.perf_counter()
    if agent == "claude":
        payload = json.dumps({
            "hook_event_name": "PostToolUse",
            "tool_name": "Bash",
            "tool_use_id": "toolu_bench_1",
            "session_id": "bench_claude_session",
            "cwd": str(work),
            "tool_input": {"command": cmd},
            "tool_response": {"stdout": original, "stderr": "", "exitCode": expected_rc, "interrupted": False},
        })
        proc = subprocess.run(
            exe_cmd + ["handle", "claude", "--mode", "compact"],
            input=payload,
            cwd=work,
            env=env,
            capture_output=True,
            text=True,
            check=True,
        )
        presented = extract_claude_output(proc.stdout, original)
        rc = expected_rc
    elif agent == "codex":
        payload = json.dumps({
            "hook_event_name": "PreToolUse",
            "session_id": "bench_codex_session",
            "cwd": str(work),
            "tool_name": "Bash",
            "tool_use_id": "call_bench_1",
            "tool_input": {"command": cmd},
        })
        hook = subprocess.run(
            exe_cmd + ["handle", "codex", "--mode", "compact"],
            input=payload,
            cwd=work,
            env=env,
            capture_output=True,
            text=True,
            check=True,
        )
        resp = json.loads(hook.stdout)
        wrapped = (
            resp.get("hookSpecificOutput", {})
            .get("updatedInput", {})
            .get("command", cmd)
        )
        exec_res = subprocess.run(
            ["/bin/sh", "-c", wrapped],
            cwd=work,
            env=env,
            capture_output=True,
            check=False,
        )
        presented = exec_res.stdout.decode()
        rc = exec_res.returncode
    elif agent == "agy":
        payload = json.dumps({
            "hookEventName": "PreToolUse",
            "conversationId": "bench_agy_session",
            "cwd": str(work),
            "toolCall": {"id": "toolu_agy_1", "name": "run_command", "args": {"CommandLine": cmd}},
        })
        hook = subprocess.run(
            exe_cmd + ["handle", "agy", "--mode", "compact"],
            input=payload,
            cwd=work,
            env=env,
            capture_output=True,
            text=True,
            check=True,
        )
        resp = json.loads(hook.stdout)
        wrapped = resp.get("overwrite", {}).get("CommandLine", cmd)
        exec_res = subprocess.run(
            ["/bin/sh", "-c", wrapped],
            cwd=work,
            env=env,
            capture_output=True,
            text=True,
            check=False,
        )
        presented = exec_res.stdout
        rc = exec_res.returncode
    else:
        raise ValueError(agent)
    elapsed_ms = (time.perf_counter() - t0) * 1000.0
    assert rc == expected_rc, f"{agent} {cmd} exit={rc} expected={expected_rc}"
    if not expect_compacted:
        assert presented == original, f"{agent} {cmd} modified literal control output"
    recovered_exact = None
    if len(presented) < len(original):
        m = REF_RE.search(presented)
        assert m, f"missing hypercomp show ref for {agent} {cmd}"
        recovered_exact = verify_show(exe_cmd, m.group(1), original, work, env)
        assert recovered_exact, f"show recovery mismatch for {agent} {cmd}"
    return len(original.encode()), len(presented.encode()), recovered_exact, elapsed_ms


def run_claude_tool_case(exe_cmd, tool_name: str, original: str, work: Path, env: dict):
    # Grep, Glob and MCP results are shortened only for an agent that has run Bash.
    subprocess.run(
        exe_cmd + ["handle", "claude", "--mode", "compact"],
        input=json.dumps({
            "hook_event_name": "PostToolUse",
            "tool_name": "Bash",
            "tool_use_id": "toolu_shell",
            "session_id": "bench_claude_session",
            "cwd": str(work),
            "tool_input": {"command": "true"},
            "tool_response": {"stdout": "", "stderr": "", "exitCode": 0, "interrupted": False},
        }),
        cwd=work,
        env=env,
        capture_output=True,
        text=True,
        check=True,
    )
    t0 = time.perf_counter()
    if tool_name.startswith("mcp__"):
        tool_resp = [{"type": "text", "text": original}]
    else:
        tool_resp = original
    payload = json.dumps({
        "hook_event_name": "PostToolUse",
        "tool_name": tool_name,
        "tool_use_id": f"toolu_{tool_name}",
        "session_id": "bench_claude_session",
        "cwd": str(work),
        "tool_response": tool_resp,
    })
    proc = subprocess.run(
        exe_cmd + ["handle", "claude", "--mode", "compact"],
        input=payload,
        cwd=work,
        env=env,
        capture_output=True,
        text=True,
        check=True,
    )
    elapsed_ms = (time.perf_counter() - t0) * 1000.0
    presented = extract_claude_output(proc.stdout, original)
    recovered_exact = None
    if len(presented) < len(original):
        m = REF_RE.search(presented)
        assert m, f"missing hypercomp show ref for claude {tool_name}"
        recovered_exact = verify_show(exe_cmd, m.group(1), original, work, env)
        assert recovered_exact, f"show recovery mismatch for claude {tool_name}"
    return len(original.encode()), len(presented.encode()), recovered_exact, elapsed_ms


def main():
    raw_exe = sys.argv[1] if len(sys.argv) > 1 else os.path.expanduser("~/.local/bin/hypercomp")
    exe = str(Path(raw_exe).resolve(strict=True))
    exe_cmd = [exe, "hooks"] if Path(exe).name == "hypercomp" else [exe]
    iterations = 5

    fixtures = make_fixtures()
    shell_cases = [
        ("cargo-progress", "cargo test cargo-progress", 0, True),
        ("cargo-tests", "cargo test cargo-tests", 0, True),
        ("go-tests", "go test ./...", 0, True),
        ("pytest", "pytest -v", 0, True),
        ("vitest", "npx vitest run", 0, True),
        ("build-progress", "docker build .", 0, True),
        ("rg-search", "rg pattern src/", 0, True),
        ("find-paths", "find src -type f", 0, True),
        ("gh-json", "gh issue list --json number,state,title", 0, True),
        ("generic-log", "make all", 0, True),
        ("generic-huge", "python3 report.py", 0, True),
        ("literal-control", "cargo test literal-control", 0, False),
        ("git-diff", "git diff", 0, False),
        ("failing-test", "cargo test failing-test", 1, True),
    ]
    claude_tool_cases = [
        ("mcp-json", "mcp__github__list_issues", True),
        ("grep-hits", "Grep", True),
        ("web-boilerplate", "WebFetch", False),
    ]

    results = []
    with tempfile.TemporaryDirectory(prefix="hypercomp-bench-") as tmp:
        root = Path(tmp)
        work = root / "work"
        bindir = root / "bin"
        work.mkdir()
        bindir.mkdir()
        write_fake_bins(bindir, fixtures)

        base_env = {k: os.environ[k] for k in ("LANG", "LC_ALL", "TERM") if k in os.environ}
        base_env["PATH"] = str(bindir) + os.pathsep + str(Path(exe).parent) + os.pathsep + os.environ.get("PATH", "")

        for case_name, cmd, expected_rc, expect_compacted in shell_cases:
            original = fixtures[case_name]
            for agent in ("claude", "codex"):
                latencies = []
                before_b = after_b = 0
                recovered = None
                for it in range(iterations):
                    env = {**base_env, "HC_HOOKS_STATE_DIR": str(root / f"state_{case_name}_{agent}_{it}")}
                    before_b, after_b, recovered, ms = run_shell_case(
                        exe_cmd, agent, cmd, original, expected_rc, work, env, expect_compacted=expect_compacted
                    )
                    latencies.append(ms)
                if expect_compacted:
                    assert after_b < before_b, f"expected compaction for {case_name}/{agent}: {before_b}->{after_b}"
                    assert recovered is True
                else:
                    assert after_b == before_b, f"control {case_name}/{agent} unexpectedly changed: {before_b}->{after_b}"
                results.append({
                    "case": case_name,
                    "kind": "shell" if expect_compacted else "control",
                    "agent": agent,
                    "before_bytes": before_b,
                    "after_bytes": after_b,
                    "reduction_pct": round((1.0 - after_b / before_b) * 100.0, 2) if before_b else 0.0,
                    "recovered_exact": recovered,
                    "p50_ms": percentile(latencies, 50),
                    "p95_ms": percentile(latencies, 95),
                })

        for case_name, tool_name, expect_compacted in claude_tool_cases:
            original = fixtures[case_name]
            latencies = []
            before_b = after_b = 0
            recovered = None
            for it in range(iterations):
                env = {**base_env, "HC_HOOKS_STATE_DIR": str(root / f"state_{case_name}_claude_{it}")}
                before_b, after_b, recovered, ms = run_claude_tool_case(
                    exe_cmd, tool_name, original, work, env
                )
                latencies.append(ms)
            if expect_compacted:
                assert after_b < before_b, f"expected compaction for {case_name}/claude: {before_b}->{after_b}"
                assert recovered is True
            else:
                assert after_b == before_b, f"{case_name}/claude unexpectedly changed: {before_b}->{after_b}"
            results.append({
                "case": case_name,
                "kind": "claude_tool" if expect_compacted else "control",
                "agent": "claude",
                "before_bytes": before_b,
                "after_bytes": after_b,
                "reduction_pct": round((1.0 - after_b / before_b) * 100.0, 2) if before_b else 0.0,
                "recovered_exact": recovered,
                "p50_ms": percentile(latencies, 50),
                "p95_ms": percentile(latencies, 95),
            })

    compacted_rows = [r for r in results if r["kind"] != "control"]
    control_rows = [r for r in results if r["kind"] == "control"]
    total_before = sum(r["before_bytes"] for r in compacted_rows)
    total_after = sum(r["after_bytes"] for r in compacted_rows)
    output = {
        "binary": Path(exe).name,
        "iterations": iterations,
        "token_cost": {"status": "no_model_calls"},
        "summary": {
            "total_rows": len(results),
            "compacted_rows": len(compacted_rows),
            "control_rows": len(control_rows),
            "all_recovered_exact": all(r["recovered_exact"] is True for r in compacted_rows),
            "all_controls_untouched": all(r["before_bytes"] == r["after_bytes"] for r in control_rows),
            "aggregate_before_bytes": total_before,
            "aggregate_after_bytes": total_after,
            "aggregate_reduction_pct": round((1.0 - total_after / total_before) * 100.0, 2),
            "median_p50_ms": round(statistics.median(r["p50_ms"] for r in results), 2),
        },
        "cases": results,
    }
    print(json.dumps(output, indent=2))


if __name__ == "__main__":
    main()

#!/usr/bin/env python3
"""Free codec and retrieval evaluation. Requires tiktoken==0.12.0 and Go."""
import argparse
import json
import os
import random
import re
from pathlib import Path
import subprocess
import tempfile
import time

import tiktoken

from hooks_bench import REF_RE, extract_claude_output, make_fixtures, percentile
from long_session_eval import build_unknown_query_recovery, count_traces, make_tokens

DIAGNOSTIC_SAMPLE = "".join(
    f"src/generated/diagnostics/compiler_fixture.rs:{10001 + n * 2}:4: error[E0308]: expected u64, found u32\n"
    for n in range(96)
)


def probe(payload, *args):
    reply = subprocess.run(
        ["go", "run", "./tests/routerprobe", *args], check=True, text=True, capture_output=True,
        cwd=Path(__file__).resolve().parents[1], input=json.dumps(payload),
    )
    return json.loads(reply.stdout)


def candidates(encode):
    existing = make_fixtures()
    shapes = {"cargo-progress": "auto", "mcp-json": "mcp", "gh-json": "structured",
              "grep-hits": "search", "rg-search": "search", "web-boilerplate": "web",
              "failing-test": "failing-test"}
    corpus = {name: (shapes.get(name, "auto"), text) for name, text in existing.items()}
    corpus.update({
        "compiler": ("auto", "src/main.rs:17:4: error[E0308]: expected u64, found u32\n"),
        "compiler-repeated-path": ("auto", DIAGNOSTIC_SAMPLE),
        "compiler-large-line-numbers": ("auto", "".join(
            f"src/generated/diagnostics/compiler_fixture.rs:{1000001 + n * 2}:4: error[E0308]: expected u64, found u32\n"
            for n in range(96)
        )),
    })
    generated = dict(zip(corpus, probe([
        {"kind": kind, "original": text} for kind, text in corpus.values()
    ]), strict=True))
    rows = {}
    for name, views in generated.items():
        rows[name] = {}
        for view in views:
            tokens = encode(view["text"])
            dictionary = encode(view.get("dictionary", ""))
            row = {
                "bytes": len(view["text"].encode()),
                "text_tokens_including_annotation": len(tokens),
                "dictionary_tokens": len(dictionary),
                "cold_tokens_before_recovery": len(tokens) + len(dictionary),
                "structural_check": view["verified"],
            }
            rows[name][view["kind"]] = row
    return rows, selection_trials(generated, rows, encode)


def selection_trials(generated, rows, encode):
    scenarios = {
        "cold_no_recovery": (0, 0, 0),
        "cold_always_recover_full": (1, 0, 0),
        "warm_dictionary_10pct_recovery": (0.1, 0.9, 0),
        "warm_literal_no_recovery": (0, 0, 0.9),
    }
    keys, trials = [], []
    for name, views in generated.items():
        measured = rows[name]
        original_tokens = measured["literal"]["text_tokens_including_annotation"]
        for scenario, (chance, dictionary_discount, literal_discount) in scenarios.items():
            costs = {}
            for view in views:
                kind = view["kind"]
                row = measured[kind]
                recovery_tokens = 0
                if kind != "literal":
                    match = REF_RE.search(view["text"])
                    if not match:
                        continue
                    recovery_tokens = original_tokens + len(encode(match.group(0)))
                costs[kind] = {
                    "Text": {"Tokens": row["text_tokens_including_annotation"]},
                    "Dictionary": {"Tokens": row["dictionary_tokens"]},
                    "ExpectedRecovery": chance * recovery_tokens,
                    "CacheReadSavings": (literal_discount * original_tokens if kind == "literal"
                                         else dictionary_discount * row["dictionary_tokens"]),
                }
            keys.append((name, scenario))
            trials.append({
                "Candidates": views, "Costs": costs, "MinimumSavings": 1,
                "Approved": {v["kind"]: True for v in views if v["verified"]},
            })
    answers = probe(trials, "select")
    report = {}
    for (name, scenario), trial, winner in zip(keys, trials, answers, strict=True):
        def total(kind):
            cost = trial["Costs"][kind]
            return round(cost["Text"]["Tokens"] + cost["Dictionary"]["Tokens"]
                         + cost["ExpectedRecovery"] - cost["CacheReadSavings"], 2)

        report.setdefault(name, {})[scenario] = {
            "selected": winner, "uncached_input_token_equivalents": total(winner),
            "literal_token_equivalents": total("literal"),
        }
    return report


def retrieval(binary, count, iterations):
    query = "refresh_limit_17ms"
    needle = f"test auth::{query} ... ok"
    lines = [f"test auth::case_{n:05d} ... ok" for n in range(10000)]
    lines[7820] = needle
    lines.extend(["test auth::reject_invalid ... FAILED",
                  "test result: FAILED. 10000 passed; 1 failed"])
    raw = "\n".join(lines) + "\n"
    with tempfile.TemporaryDirectory(prefix="hc-router-eval-") as directory:
        work = Path(directory)
        state = work / "state"
        env = {**os.environ, "HC_HOOKS_STATE_DIR": str(state)}

        def invoke(args, payload=None):
            start = time.perf_counter()
            result = subprocess.run([binary, *args], cwd=work, env=env, input=payload,
                                    check=True, text=True, capture_output=True)
            return result.stdout, (time.perf_counter() - start) * 1000

        output, _ = invoke(["handle", "claude", "--mode", "compact"], json.dumps({
            "hook_event_name": "PostToolUse", "tool_name": "Bash",
            "tool_use_id": "needle", "session_id": "fixture",
            "cwd": directory, "tool_input": {"command": "cargo test"},
            "tool_response": {"stdout": raw, "stderr": "", "exitCode": 1, "interrupted": False},
        }))
        view = extract_claude_output(output, raw)
        ref = REF_RE.search(view).group(1)
        assert needle not in view and "test auth::reject_invalid ... FAILED" in view
        assert invoke(["show", ref])[0] == raw

        rows = {"native": {"scripted_needle_and_failure": True, "initial_tokens": count(raw),
                           "recovery_tokens": 0, "recovery_calls": 0}}
        for name, command in {
            "current-hc-full-recovery": ["show", ref],
            "current-hc-range-recovery": ["show", ref, "--lines", "2:9999"],
            "hc-evidence-search": ["search", ref, query],
            "hc-progressive-around": ["around", ref, query, "--context", "1"],
        }.items():
            elapsed = []
            for _ in range(iterations):
                recovered, ms = invoke(command)
                elapsed.append(ms)
            assert needle in recovered
            if name.startswith("hc-"):
                match, = json.loads(recovered)["matches"]
                first, last = match["first"], match["last"]
                assert match["line"] == 7821 and match["text"] == "\n".join(lines[first-1:last]) + "\n"
            rows[name] = {
                "scripted_needle_and_failure": True, "initial_tokens": count(view),
                "recovery_tokens": count(recovered), "recovery_command_tokens": count(" ".join(command)),
                "recovery_bytes": len(recovered.encode()), "recovery_calls": 1, "reruns": 0,
                **{f"recovery_p{p}_ms": percentile(elapsed, p) for p in (50, 95, 99)},
            }
        annotation = f"\nSearch saved output: hypercomp search {ref} QUERY\n"
        extra = count(view + annotation) - count(view)
        full_range = rows["current-hc-range-recovery"]
        targeted = rows["hc-evidence-search"]
        saved = (full_range["recovery_tokens"] + full_range["recovery_command_tokens"]
                 - targeted["recovery_tokens"] - targeted["recovery_command_tokens"])
        return {
            "exact_recovery": True,
            "state_bytes": sum(p.stat().st_size for p in state.rglob("*") if p.is_file()),
            "recovery_iterations": iterations,
            "arms": rows,
            "search_hint_sensitivity": {
                "extra_initial_tokens": extra,
                "tokens_saved_per_range_to_search_switch": saved,
                "break_even_switch_probability_per_observation": extra / saved,
                "observed_switch_probability": None,
            },
        }



def query_discovery_fixture(binary, count):
    """Verify the long-session fixture through a real hook and a partial query."""
    with tempfile.TemporaryDirectory(prefix="hc-unknown-query-") as directory:
        root = Path(directory)
        work, bindir = root / "work", root / "bin"
        work.mkdir()
        bindir.mkdir()
        env = {**os.environ, "HC_HOOKS_STATE_DIR": str(root / "state")}
        scenario = build_unknown_query_recovery(work, bindir, make_tokens(random.Random(4)))
        cargo = subprocess.run([bindir / "cargo", "test"], text=True, capture_output=True)
        assert cargo.returncode == 1

        def invoke(*args, payload=None):
            return subprocess.run([binary, *args], cwd=work, env=env, input=payload,
                                  check=True, text=True, capture_output=True).stdout

        output = invoke("handle", "claude", "--mode", "compact", payload=json.dumps({
            "hook_event_name": "PostToolUse", "tool_name": "Bash", "tool_use_id": "suite",
            "session_id": "fixture", "cwd": str(work), "tool_input": {"command": "cargo test"},
            "tool_response": {"stdout": cargo.stdout, "stderr": "", "exitCode": 1, "interrupted": False},
        }))
        view = extract_claude_output(output, cargo.stdout)
        ref = REF_RE.search(view).group(1)
        assert "cold_cache_refresh_session" not in view and "auth::reject_expired" in view
        assert invoke("show", ref) == cargo.stdout
        command = ("search", ref, "refresh_session")
        page = invoke(*command)
        matches = json.loads(page)["matches"]
        assert len(matches) == 2
        exact, = [m for m in matches if "cold_cache" in m["text"]]
        identity = re.search(r"(auth::\w+_(\d+)ms_\w+)", exact["text"])
        answer = json.dumps({"case": identity[1], "duration_ms": int(identity[2])})
        passed, _ = scenario["final_check"](work, [
            "auth::reject_expired", "600 passed, 1 failed", "auth::reject_expired", answer,
        ], count_traces(work))
        assert passed
        request = {"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": {
            "name": "artifact_evidence", "arguments": {"ref": ref, "query": command[-1]},
        }}
        call = invoke("skills", "mcp", "--evidence-workspace", str(work),
                      payload=json.dumps(request) + "\n")
        mcp_result = json.loads(call)["result"]
        mcp_text = mcp_result["content"][0]["text"]
        assert not mcp_result.get("isError") and json.loads(mcp_text) == json.loads(page)
        assert json.loads(invoke("skills", "mcp", payload=json.dumps(request) + "\n"))["result"]["isError"]
        other = root / "other"
        other.mkdir()
        assert json.loads(invoke(
            "skills", "mcp", "--evidence-workspace", str(other), payload=json.dumps(request) + "\n"
        ))["result"]["isError"]
        request["params"]["arguments"]["workspace"] = str(work)
        assert json.loads(invoke(
            "skills", "mcp", "--evidence-workspace", str(other), payload=json.dumps(request) + "\n"
        ))["result"]["isError"]
        listing = json.dumps({"jsonrpc": "2.0", "id": 2, "method": "tools/list"}) + "\n"
        tools = json.loads(invoke("skills", "mcp", payload=listing))["result"]["tools"]
        extended = json.loads(invoke(
            "skills", "mcp", "--evidence-workspace", str(work), payload=listing
        ))["result"]["tools"]
        assert extended[:-1] == tools and extended[-1]["name"] == "artifact_evidence"
        return {
            "scripted_fixture_passed": passed,
            "original_tokens": count(cargo.stdout),
            "fold_tokens": count(view),
            "recovery_tokens": count(page),
            "recovery_command_tokens": count(" ".join(("hypercomp", *command))),
            "matches": len(matches),
            "needle_line": exact["line"],
            "mcp_text_tokens": count(mcp_text),
            "mcp_tool_definition_tokens": count(json.dumps(extended[-1], separators=(",", ":"))),
            "reruns": 0,
        }


def pressure_trials(count):
    progress = make_fixtures()["cargo-progress"].split("warning:", 1)[0]
    protected = "warning: lease v2 must not exceed 17 ms."
    turns, marker_tokens = [], {}
    def add(role, text, maskable=False):
        turn = {"Role": role, "Tokens": count(text)}
        if role == "tool":
            ref = f"{len(turns) + 1:032x}"
            turn.update(ToolOutput=text, ArtifactRef=ref)
            if maskable:
                marker = f"[hypercompact: masked observation; recover: hypercomp show {ref}]"
                marker_tokens[ref] = count(marker)
        turns.append(turn)
    add("user", "Diagnose the lease reaper before making any edits.")
    add("tool", progress, True)
    add("tool", protected)
    add("tool", progress, True)
    add("assistant", "I will verify recent build output before editing.")
    add("tool", progress + protected)
    observed = sum(t["Tokens"] for t in turns)
    limit = observed + 160
    reserves = [80, 300, 3500]
    plans = probe([
        {"Turns": turns, "Budget": {"Limit": limit, "Reserve": reserve,
                                     "KeepRecent": 2, "MarkerTokens": marker_tokens}}
        for reserve in reserves
    ], "pressure")
    report = []
    for reserve, plan in zip(reserves, plans, strict=True):
        adaptive, legacy = plan["Budget"], plan["Watermark"]
        assert protected == adaptive["Turns"][2]["ToolOutput"]
        assert adaptive["Turns"][-1]["ToolOutput"].endswith(protected)
        assert adaptive["Fits"] == (adaptive["TokensAfter"] + reserve <= limit)
        assert adaptive["MaskedCount"] in (0, 1)
        prefix = sum(t["Tokens"] for t in turns[:adaptive["PrefixTurns"]])
        report.append({
            "limit": limit, "reserve": reserve, "tokens_before": observed,
            "adaptive_tokens_after": adaptive["TokensAfter"], "adaptive_masked": adaptive["MaskedCount"],
            "adaptive_prefix_text_tokens": prefix, "adaptive_fits": adaptive["Fits"],
            "watermark_masked": legacy["MaskedCount"],
            "watermark_keeps_warning": legacy["Turns"][2]["ToolOutput"] == protected,
        })
    assert [r["adaptive_masked"] for r in report] == [0, 1, 0]
    return report


def persisted_routing(count, original, scenarios):
    literal_tokens = count(original)
    candidates_by_trial = [{} for _ in scenarios]
    with subprocess.Popen(
        ["go", "run", "./tests/routerprobe", "persist"], stdin=subprocess.PIPE,
        stdout=subprocess.PIPE, text=True, cwd=Path(__file__).resolve().parents[1],
    ) as process:
        def send(payload):
            process.stdin.write(json.dumps(payload) + "\n")
            process.stdin.flush()

        send({"Original": original, "Trials": len(scenarios)})
        for line in process.stdout:
            message = json.loads(line)
            if "Views" in message:
                break
            trial, candidate = message["Trial"], message["Candidate"]
            ref = REF_RE.search(candidate["text"])
            recovery_tokens = literal_tokens + count(ref[0]) if ref else 0
            base, _, _ = scenarios[trial]
            probability = base
            cost = {
                "Text": {"Tokens": count(candidate["text"])},
                "Dictionary": {"Tokens": count(candidate.get("dictionary", ""))},
                "ExpectedRecovery": probability * recovery_tokens,
            }
            candidates_by_trial[trial][candidate["text"]] = (candidate["kind"], cost)
            send(cost)
        else:
            raise RuntimeError("persistence probe ended without results")
        if process.wait() != 0:
            raise RuntimeError("persistence probe failed")

    rows = []
    for (base, annotated, expected), view, costs in zip(scenarios, message["Views"], candidates_by_trial, strict=True):
        ref = REF_RE.search(view)
        kind, cost = costs[view]
        assert kind == expected
        assert count(view) == cost["Text"]["Tokens"]
        if ref:
            assert message["Recovered"][ref[1]] == original
        else:
            assert view == original
        rows.append({
            "base_fold_recovery_probability": base, "annotated_fold_recovery_probability": annotated, "selected": kind,
            "literal_tokens": literal_tokens, "view_tokens": count(view),
            "expected_recovery_tokens": cost["ExpectedRecovery"],
            "scenario_total_tokens": count(view) + cost["Dictionary"]["Tokens"] + cost["ExpectedRecovery"],
        })
    return rows


def multi_encoding_es_en():
    """Compare o200k_base, cl100k_base, and p50k_base across ES/EN formats."""
    samples = {
        "prose_en": "The test suite ran 248 tests successfully and 2 tests failed. The lease reaper must not exceed 17 ms.",
        "prose_es": "La suite de pruebas ejecutó 248 pruebas correctamente y 2 pruebas fallaron. El recolector de leases no debe superar 17 ms.",
        "table_en": "| Service | Status | Latency_ms | Errors |\n|---|---|---|---|\n| auth | ok | 12 | 0 |\n| billing | warn | 17 | 1 |",
        "table_es": "| Servicio | Estado | Latencia_ms | Errores |\n|---|---|---|---|\n| auth | ok | 12 | 0 |\n| cobros | alerta | 17 | 1 |",
        "json_en": '{"suite":"auth","passed":248,"failed":2,"lease_limit_ms":17}',
        "json_es": '{"suite":"auth","aprobadas":248,"fallidas":2,"limite_lease_ms":17}',
        "compact_notation": "suite=auth ok=248 fail=2 lease_max=17ms",
    }
    results = {}
    for enc_name in ("o200k_base", "cl100k_base", "p50k_base"):
        enc = tiktoken.get_encoding(enc_name)
        enc_rows = {}
        for fmt, text in samples.items():
            toks = len(enc.encode_ordinary(text))
            b = len(text.encode())
            enc_rows[fmt] = {
                "bytes": b,
                "tokens": toks,
                "bytes_per_token": round(b / toks, 3) if toks else 0.0,
            }
        results[enc_name] = enc_rows
    return results


def marker_breakeven(count):
    """Compare enriched markers (L0+facts vs L0+search hint) across recovery probabilities."""
    ref = "beac15e73ade09bf957a012e05b5453a"
    base_l0 = f"[hypercompact: masked observation; recover: hypercomp show {ref}]"
    hint_l0 = base_l0 + f"\nSearch saved output: hypercomp search {ref} QUERY"
    facts_l0 = base_l0 + "\nFacts: 10000 passed; 1 failed (auth::reject_invalid); needle index available"

    hint_tok = count(hint_l0)
    facts_tok = count(facts_l0)
    search_recovery_tokens = 34

    probs = [0.0, 0.01, 0.05, 0.1, 0.25, 0.5, 1.0]
    curves = []
    for p in probs:
        curves.append({
            "recovery_probability": p,
            "hint_l0_expected_tokens": round(hint_tok + p * search_recovery_tokens, 2),
            "facts_l0_expected_tokens": round(facts_tok + p * 0.5 * search_recovery_tokens, 2),
        })

    return {
        "markers": {
            "hint_l0": {"tokens": hint_tok, "bytes": len(hint_l0.encode())},
            "facts_l0": {"tokens": facts_tok, "bytes": len(facts_l0.encode())},
        },
        "curves": curves,
    }


def new_codecs_and_calibration(encode):
    """Exercise new v1 codecs, VerifyProtectedInvariants, EstimateTokens calibration, and CostPolicy."""
    table_fixture = (
        "| Service | Region | Status | Latency |\n"
        "|---|---|---|---|\n"
        + "".join(f"| svc-{i} | us-east-1 | ok | 12ms |\n" for i in range(20))
    )
    mixed_tests_fixture = (
        "".join(f"test auth::case_{i:03d} ... ok\n" for i in range(40))
        + "test auth::reject_expired ... FAILED\n"
        + "test result: FAILED. 40 passed; 1 failed\n"
    )
    path_prefix_fixture = "".join(
        f"internal/domain/compact/generated/module_{i}.go:42:5: warning: unused\n"
        for i in range(25)
    )
    search_grouped_fixture = "".join(
        f"internal/domain/compact/router.go:{10 + i}: token cost\n"
        for i in range(20)
    )
    samples = {
        "table_schema": ("table", table_fixture),
        "mixed_tests": ("mixed-tests", mixed_tests_fixture),
        "path_prefix": ("auto", path_prefix_fixture),
        "search_grouped": ("search", search_grouped_fixture),
    }
    generated = dict(zip(samples, probe([
        {"kind": kind, "original": text} for kind, text in samples.values()
    ]), strict=True))

    codec_rows = {}
    est_inputs = []
    est_labels = []
    for name, cands in generated.items():
        codec_rows[name] = {}
        for c in cands:
            toks = len(encode(c["text"]))
            codec_rows[name][c["kind"]] = {
                "bytes": len(c["text"].encode()),
                "tokens": toks,
                "verified": c["verified"],
            }
            est_inputs.append(c["text"])
            est_labels.append((name, c["kind"], toks))

    estimated = probe(est_inputs, "estimate")
    calibration = []
    for (name, kind, exact_toks), est in zip(est_labels, estimated, strict=True):
        ratio = round(est["Tokens"] / exact_toks, 3) if exact_toks else 1.0
        calibration.append({
            "fixture": name,
            "kind": kind,
            "tiktoken_tokens": exact_toks,
            "estimated_tokens": est["Tokens"],
            "ratio_est_to_exact": ratio,
        })

    inv_checks = probe([
        {"Original": "exit code 2\nwarning: lease must not exceed 17 ms\n", "View": "ok\n"},
        {"Original": "exit code 2\nwarning: lease must not exceed 17 ms\n", "View": "exit code 2\nwarning: lease must not exceed 17 ms\n"},
    ], "invariants")

    policy_choices = probe([
        {"Candidates": generated["mixed_tests"], "MinimumSavings": 8},
        {"Candidates": generated["path_prefix"], "MinimumSavings": 8},
    ], "policy")

    return {
        "new_codecs": codec_rows,
        "estimate_tokens_calibration": calibration,
        "invariant_checks": inv_checks,
        "cost_policy_selection": policy_choices,
    }


def checkpoint_pressure_trials(count):
    """Exercise PlanPressureAndCheckpoint (provider prefix cache vs local store separation)."""
    progress = make_fixtures()["cargo-progress"].split("warning:", 1)[0]
    protected = "warning: lease v2 must not exceed 17 ms."
    turns, marker_tokens = [], {}
    for role, text, maskable in [
        ("user", "Diagnose the lease reaper before making any edits.", False),
        ("tool", progress, True),
        ("tool", protected, False),
        ("tool", progress, True),
        ("assistant", "I will verify recent build output before editing.", False),
        ("tool", progress + protected, False),
    ]:
        t = {"Role": role, "Tokens": count(text)}
        if role == "tool":
            ref = f"{len(turns) + 1:032x}"
            t.update(ToolOutput=text, ArtifactRef=ref)
            if maskable:
                marker_tokens[ref] = count(f"[hypercompact: masked observation; recover: hypercomp show {ref}]")
        turns.append(t)
    observed = sum(t["Tokens"] for t in turns)
    limit = observed + 160
    plans = probe([
        {
            "Turns": turns,
            "Policy": {
                "MaskBudget": {"Limit": limit, "Reserve": reserve, "KeepRecent": 2, "MarkerTokens": marker_tokens},
                "UserIntent": "Diagnose the lease reaper before making any edits.",
                "HardConstraints": [protected],
                "NextStep": "Inspect lease reaper",
                "NativeCompactionThreshold": 0.9,
            },
        }
        for reserve in (80, 300, 3500)
    ], "checkpoint")
    return [
        {
            "reserve": reserve,
            "recommended_action": plan["RecommendedAction"],
            "needs_native_compaction": plan["NeedsNativeCompaction"],
            "unchanged_prefix_tokens": plan["ProviderMetrics"]["unchanged_prefix_tokens"],
            "estimated_cache_write_tokens": plan["ProviderMetrics"]["estimated_cache_write_tokens"],
            "bust_events": plan["ProviderMetrics"]["bust_events"],
            "checkpoint_nonempty": bool(plan["RenderedCheckpoint"]),
        }
        for reserve, plan in zip((80, 300, 3500), plans, strict=True)
    ]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("hooks", type=Path)
    parser.add_argument("--model", default="gpt-5")
    parser.add_argument("--iterations", type=int, default=20)
    args = parser.parse_args()
    if args.iterations < 1:
        parser.error("--iterations must be positive")
    tokenizer = tiktoken.encoding_for_model(args.model)
    encode = tokenizer.encode_ordinary
    count = lambda s: len(encode(s))
    binary = str(args.hooks.resolve(strict=True))
    views, selection = candidates(encode)
    print(json.dumps({
        "model": args.model,
        "encoding": tokenizer.name,
        "measurement": "local text tokens, no provider usage and no model calls",
        "tokenizer_version": tiktoken.__version__,
        "codec_candidates": views,
        "router_sensitivity": selection,
        "persisted_routing": persisted_routing(count, DIAGNOSTIC_SAMPLE, [
            (0, 0, "codec/v1/diagnostics-columnar"), (0.5, 0.5, "codec/v1/diagnostics-columnar"), (1, 1, "literal"),
        ]),
        "pressure_sensitivity": pressure_trials(count),
        "retrieval": retrieval(binary, count, args.iterations),
        "unknown_query_fixture": query_discovery_fixture(binary, count),
        "multi_encoding_es_en": multi_encoding_es_en(),
        "marker_breakeven": marker_breakeven(count),
        "new_codecs_and_calibration": new_codecs_and_calibration(encode),
        "checkpoint_pressure_trials": checkpoint_pressure_trials(count),
    }, indent=2))


if __name__ == "__main__":
    main()

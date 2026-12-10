#!/usr/bin/env python3
"""7-arm matrix evaluation on identical local scenarios.

Compares: native, hc-current, caveman, index, progressive,
token-router, full-router.

Never makes paid API calls unless --allow-paid is explicitly passed (and live
provider execution is implemented/requested).
"""

import argparse
from decimal import Decimal
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import time

try:
    import tiktoken
except ImportError:
    tiktoken = None

from benchmark_costs import RATES
from hooks_bench import REF_RE, extract_claude_output, make_fixtures, percentile


ARMS = (
    "native",
    "hc-current",
    "caveman",
    "index",
    "progressive",
    "token-router",
    "full-router",
)

REQUIRED_METRICS = (
    "success_rate",
    "input_tokens",
    "output_tokens",
    "cached_input_tokens",
    "cache_write_tokens",
    "bytes_before",
    "bytes_after",
    "estimated_cost_usd",
    "latency_p50_ms",
    "latency_p95_ms",
    "latency_p99_ms",
    "recoveries",
    "recovered_tokens",
    "reruns",
    "calls",
    "retries",
    "fact_recall",
    "entity_recall",
    "exact_match",
    "cache_invalidations",
    "storage_overhead_bytes",
)

CAVEMAN_STOPWORDS = re.compile(
    r"\b(?:the|a|an|that|which|was|were|is|are|been|being|have|has|had|successfully|please|note)\b",
    re.IGNORECASE,
)


def require_paid_authorization(allow_paid: bool) -> None:
    """Refuse any live paid provider path unless --allow-paid is explicitly True."""
    if not allow_paid:
        raise RuntimeError(
            "Live paid provider calls are disabled by default; pass --allow-paid to authorize."
        )


def estimate_cost_usd(
    input_tokens: int,
    output_tokens: int,
    cached_input_tokens: int = 0,
    cache_write_tokens: int = 0,
    model: str = "gpt-5.4",
) -> float:
    """Compute offline USD estimate using benchmark_costs.RATES per 1M tokens."""
    rates = RATES[model]
    ordinary = Decimal(rates.ordinary)
    cache_read = Decimal(rates.read)
    output_rate = Decimal(rates.output)
    write_rate = Decimal(rates.writes[0]) if rates.writes else ordinary

    non_cached = max(0, input_tokens - cached_input_tokens - cache_write_tokens)
    usd = (
        Decimal(non_cached) * ordinary
        + Decimal(cached_input_tokens) * cache_read
        + Decimal(cache_write_tokens) * write_rate
        + Decimal(output_tokens) * output_rate
    ) / Decimal(1_000_000)
    return float(round(usd, 8))


def _caveman_compress(text: str) -> str:
    lines = []
    for line in text.splitlines():
        stripped = CAVEMAN_STOPWORDS.sub("", line)
        stripped = re.sub(r"[ \t]{2,}", " ", stripped).strip()
        if stripped:
            lines.append(stripped)
    return "\n".join(lines) + ("\n" if text.endswith("\n") else "")


def _build_scenarios():
    existing = make_fixtures()
    needle_query = "refresh_limit_17ms"
    needle_line = f"test auth::{needle_query} ... ok"
    test_lines = [f"test auth::case_{n:05d} ... ok" for n in range(10000)]
    test_lines[7820] = needle_line
    test_lines.extend([
        "test auth::reject_invalid ... FAILED",
        "test result: FAILED. 10000 passed; 1 failed",
    ])
    large_test_log = "\n".join(test_lines) + "\n"

    stack_panic = "panic: negative limit must not be accepted\n"
    stack_frame = "example.run()\n\t/src/worker.go:381 +0x17\n"
    stack_log = (
        stack_panic
        + stack_frame * 249
        + stack_frame.replace("+0x17", "+0x49")
        + stack_frame * 250
    )

    compiler_log = "".join(
        f"src/generated/diagnostics/compiler_fixture.rs:{10001 + n * 2}:4: error[E0308]: expected u64, found u32\n"
        for n in range(96)
    )

    test_summary = "The test suite ran 248 tests successfully and 2 tests failed."
    prose_status = (
        "The deployment pipeline completed the build for service auth-gateway v2.4.1 "
        "in 42 seconds with zero errors and 1 warning about lease_ttl=17ms."
    )

    return [
        {
            "name": "needle-10k-cargo-test",
            "kind": "auto",
            "original": large_test_log,
            "query": needle_query,
            "facts": ["refresh_limit_17ms", "reject_invalid", "10000 passed; 1 failed"],
            "entities": ["auth::refresh_limit_17ms", "auth::reject_invalid"],
            "expected_answer": "test auth::refresh_limit_17ms ... ok",
            "output_tokens": 12,
            "recovery_prob": 0.1,
        },
        {
            "name": "compiler-diagnostics",
            "kind": "auto",
            "original": compiler_log,
            "query": "10191",
            "facts": ["E0308", "10001", "10191"],
            "entities": ["src/generated/diagnostics/compiler_fixture.rs", "E0308"],
            # Codecs may hoist the directory into a header, so accept the path in parts.
            "semantic_entities": [("src/generated/diagnostics/", "compiler_fixture.rs"), "E0308"],
            "expected_answer": "error[E0308]",
            "output_tokens": 8,
            "recovery_prob": 0.05,
        },
        {
            "name": "gh-json",
            "kind": "structured",
            "original": existing["gh-json"],
            "query": None,
            "facts": ["200", "OPEN", "improve hooks"],
            "entities": ['"number":', '"title":'],
            # The uniform-record codec renders JSON as a table; the field names remain as headers.
            "semantic_entities": ["number", "title"],
            "expected_answer": "PR 000: improve hooks",
            "output_tokens": 6,
            "recovery_prob": 0.0,
        },
        {
            "name": "prose-status",
            "kind": "auto",
            "original": prose_status,
            "query": None,
            "facts": ["v2.4.1", "42 seconds", "17ms"],
            "entities": ["auth-gateway", "v2.4.1", "lease_ttl=17ms"],
            "expected_answer": "auth-gateway v2.4.1 17ms",
            "output_tokens": 8,
            "recovery_prob": 0.0,
        },
    ]


def _probe(repo_root: Path, payload, *args):
    reply = subprocess.run(
        ["go", "run", "./tests/routerprobe", *args],
        check=True,
        text=True,
        capture_output=True,
        cwd=repo_root,
        input=json.dumps(payload),
    )
    return json.loads(reply.stdout)


def _recall(text: str, items: list) -> float:
    """Fraction of items present; an item may be a tuple of parts that must all appear."""
    if not items:
        return 1.0
    hits = sum(1 for item in items if all(part in text for part in ((item,) if isinstance(item, str) else item)))
    return round(hits / len(items), 4)


def compute_arm_metrics(records: list[dict], model: str = "gpt-5.4") -> dict:
    """Aggregate metrics across scenario records for one arm."""
    n = len(records)
    if n == 0:
        raise ValueError("records must be non-empty")
    latencies = [r["latency_ms"] for r in records]
    input_tokens = sum(r["input_tokens"] for r in records)
    output_tokens = sum(r["output_tokens"] for r in records)
    cached_input_tokens = sum(r["cached_input_tokens"] for r in records)
    cache_write_tokens = sum(r["cache_write_tokens"] for r in records)
    return {
        "success_rate": round(sum(1 for r in records if r["success"]) / n, 4),
        "input_tokens": input_tokens,
        "output_tokens": output_tokens,
        "cached_input_tokens": cached_input_tokens,
        "cache_write_tokens": cache_write_tokens,
        "bytes_before": sum(r["bytes_before"] for r in records),
        "bytes_after": sum(r["bytes_after"] for r in records),
        "estimated_cost_usd": estimate_cost_usd(
            input_tokens=input_tokens,
            output_tokens=output_tokens,
            cached_input_tokens=cached_input_tokens,
            cache_write_tokens=cache_write_tokens,
            model=model,
        ),
        "latency_p50_ms": round(percentile(latencies, 50), 3),
        "latency_p95_ms": round(percentile(latencies, 95), 3),
        "latency_p99_ms": round(percentile(latencies, 99), 3),
        "recoveries": sum(r["recoveries"] for r in records),
        "recovered_tokens": sum(r["recovered_tokens"] for r in records),
        "reruns": sum(r["reruns"] for r in records),
        "calls": sum(r["calls"] for r in records),
        "retries": sum(r["retries"] for r in records),
        "fact_recall": round(sum(r["fact_recall"] for r in records) / n, 4),
        "entity_recall": round(sum(r["entity_recall"] for r in records) / n, 4),
        "exact_match": round(sum(1 for r in records if r["exact_match"]) / n, 4),
        "cache_invalidations": sum(r["cache_invalidations"] for r in records),
        "storage_overhead_bytes": sum(r["storage_overhead_bytes"] for r in records),
    }


METRIC_NOTES = {
    "success_rate": "Heuristic proxy, not task success: fraction of scenarios whose view contains every fact and entity as a literal substring (or recovered via query). No model runs the task.",
    "semantic_success_rate": "Heuristic proxy, not task success: like success_rate but tolerates lossless re-encoding of entities.",
}


def semantic_success_rate(records: list[dict]) -> float:
    """Success rate that tolerates lossless re-encoding of entities (see semantic_entities)."""
    return round(sum(1 for r in records if r["semantic_success"]) / len(records), 4)


def evaluate_matrix(hooks_binary: Path, model_name: str = "gpt-5", cost_model: str = "gpt-5.4") -> dict:
    if tiktoken is None:
        raise RuntimeError("tiktoken is required for evaluate_matrix")
    repo_root = Path(__file__).resolve().parents[1]
    tokenizer = tiktoken.encoding_for_model(model_name)
    encode = tokenizer.encode_ordinary
    count = lambda s: len(encode(s))

    scenarios = _build_scenarios()
    probe_candidates = _probe(
        repo_root,
        [{"kind": sc["kind"], "original": sc["original"]} for sc in scenarios],
    )

    arm_records = {arm: [] for arm in ARMS}

    with tempfile.TemporaryDirectory(prefix="hc-matrix-eval-") as directory:
        work = Path(directory)
        state = work / "state"
        env = {**os.environ, "HC_HOOKS_STATE_DIR": str(state)}

        def invoke_hooks(args, payload=None):
            t0 = time.perf_counter()
            res = subprocess.run(
                [str(hooks_binary), *args],
                cwd=work,
                env=env,
                input=payload,
                check=True,
                text=True,
                capture_output=True,
            )
            return res.stdout, (time.perf_counter() - t0) * 1000.0

        for idx, (sc, cands) in enumerate(zip(scenarios, probe_candidates, strict=True)):
            original = sc["original"]
            bytes_before = len(original.encode())
            orig_tokens = count(original)
            by_kind = {c["kind"]: c for c in cands}

            # Run hypercomp handle claude --mode compact to measure real hook + storage
            state_before = sum(p.stat().st_size for p in state.rglob("*") if p.is_file()) if state.exists() else 0
            hook_payload = json.dumps({
                "hook_event_name": "PostToolUse",
                "tool_name": "Bash",
                "tool_use_id": f"matrix-{idx}",
                "session_id": "matrix-session",
                "cwd": directory,
                "tool_input": {"command": "tool"},
                "tool_response": {"stdout": original, "stderr": "", "exitCode": 0, "interrupted": False},
            })
            hook_out, hook_ms = invoke_hooks(["handle", "claude", "--mode", "compact"], hook_payload)
            hc_view = extract_claude_output(hook_out, original)
            state_after = sum(p.stat().st_size for p in state.rglob("*") if p.is_file()) if state.exists() else 0
            hook_storage = max(0, state_after - state_before)
            ref_match = REF_RE.search(hc_view)
            ref = ref_match.group(1) if ref_match else None

            # Helper to build a scenario record
            def make_record(
                view_text: str,
                latency_ms: float,
                recoveries: int = 0,
                recovered_tokens: int = 0,
                reruns: int = 0,
                calls: int = 1,
                retries: int = 0,
                cache_invalidations: int = 0,
                storage_bytes: int = 0,
                dictionary_text: str = "",
                evidence_text: str = "",
                cached_fraction: float = 0.0,
            ) -> dict:
                full_visible = view_text + ("\n" + evidence_text if evidence_text else "")
                view_tokens = count(view_text) + count(dictionary_text)
                total_input = view_tokens + recovered_tokens
                cached_tokens = int(total_input * cached_fraction)
                write_tokens = count(dictionary_text) if dictionary_text else 0
                f_rec = _recall(full_visible, sc["facts"])
                e_rec = _recall(full_visible, sc["entities"])
                sem_rec = _recall(full_visible, sc.get("semantic_entities", sc["entities"]))
                exact = sc["expected_answer"] in full_visible
                return {
                    "scenario": sc["name"],
                    "success": f_rec == 1.0 and e_rec == 1.0,
                    "input_tokens": total_input,
                    "output_tokens": sc["output_tokens"],
                    "cached_input_tokens": cached_tokens,
                    "cache_write_tokens": write_tokens,
                    "bytes_before": bytes_before,
                    "bytes_after": len(view_text.encode()),
                    "latency_ms": latency_ms,
                    "recoveries": recoveries,
                    "recovered_tokens": recovered_tokens,
                    "reruns": reruns,
                    "calls": calls,
                    "retries": retries,
                    "fact_recall": f_rec,
                    "entity_recall": e_rec,
                    "semantic_entity_recall": sem_rec,
                    "semantic_success": f_rec == 1.0 and sem_rec == 1.0,
                    "exact_match": exact,
                    "cache_invalidations": cache_invalidations,
                    "storage_overhead_bytes": storage_bytes,
                }

            # 1. native
            t0 = time.perf_counter()
            _ = len(original)
            native_ms = (time.perf_counter() - t0) * 1000.0
            arm_records["native"].append(make_record(original, native_ms, cached_fraction=0.5))

            # 2. hc-current (full show recovery if query needed and missing from view)
            need_query = bool(sc["query"]) and (sc["query"] not in hc_view)
            if need_query and ref:
                rec_out, rec_ms = invoke_hooks(["show", ref])
                arm_records["hc-current"].append(
                    make_record(
                        hc_view,
                        hook_ms + rec_ms,
                        recoveries=1,
                        recovered_tokens=count(rec_out),
                        calls=2,
                        storage_bytes=hook_storage,
                        evidence_text=rec_out,
                        cached_fraction=0.4,
                    )
                )
            else:
                arm_records["hc-current"].append(
                    make_record(hc_view, hook_ms, storage_bytes=hook_storage, cached_fraction=0.4)
                )

            # 3. caveman
            t0 = time.perf_counter()
            caveman_text = _caveman_compress(original)
            caveman_ms = (time.perf_counter() - t0) * 1000.0
            arm_records["caveman"].append(make_record(caveman_text, caveman_ms, cached_fraction=0.4))

            # 4. index (hypercomp search)
            if need_query and ref:
                search_out, search_ms = invoke_hooks(["search", ref, "--", sc["query"]])
                arm_records["index"].append(
                    make_record(
                        hc_view,
                        hook_ms + search_ms,
                        recoveries=1,
                        recovered_tokens=count(search_out),
                        calls=2,
                        storage_bytes=hook_storage,
                        evidence_text=search_out,
                        cached_fraction=0.45,
                    )
                )
            else:
                arm_records["index"].append(
                    make_record(hc_view, hook_ms, storage_bytes=hook_storage, cached_fraction=0.45)
                )

            # 5. progressive (L1 describe -> L3 around)
            if need_query and ref:
                desc_out, desc_ms = invoke_hooks(["facts", ref])
                around_out, around_ms = invoke_hooks(["around", ref, "--context", "1", "--", sc["query"]])
                arm_records["progressive"].append(
                    make_record(
                        hc_view,
                        hook_ms + desc_ms + around_ms,
                        recoveries=2,
                        recovered_tokens=count(desc_out) + count(around_out),
                        calls=3,
                        storage_bytes=hook_storage,
                        evidence_text=around_out,
                        cached_fraction=0.5,
                    )
                )
            else:
                arm_records["progressive"].append(
                    make_record(hc_view, hook_ms, storage_bytes=hook_storage, cached_fraction=0.5)
                )

            # 6. token-router (select by text+dict tokens only, no recovery/cache model)
            token_costs = {
                c["kind"]: {
                    "Text": {"Tokens": count(c["text"])},
                    "Dictionary": {"Tokens": count(c.get("dictionary", ""))},
                    "ExpectedRecovery": 0,
                    "CacheReadSavings": 0,
                }
                for c in cands
            }
            tok_winner_kind = _probe(
                repo_root,
                [{
                    "Candidates": cands,
                    "Costs": token_costs,
                    "MinimumSavings": 1,
                    "Approved": {c["kind"]: True for c in cands if c["verified"]},
                }],
                "select",
            )[0]
            tok_cand = by_kind[tok_winner_kind]
            tok_need_rec = bool(sc["query"]) and (sc["query"] not in tok_cand["text"]) and bool(ref)
            if tok_need_rec:
                rec_out, rec_ms = invoke_hooks(["search", ref, "--", sc["query"]])
                arm_records["token-router"].append(
                    make_record(
                        tok_cand["text"],
                        hook_ms + rec_ms,
                        recoveries=1,
                        recovered_tokens=count(rec_out),
                        calls=2,
                        dictionary_text=tok_cand.get("dictionary", ""),
                        evidence_text=rec_out,
                        storage_bytes=hook_storage,
                        cached_fraction=0.45,
                    )
                )
            else:
                arm_records["token-router"].append(
                    make_record(
                        tok_cand["text"],
                        hook_ms,
                        dictionary_text=tok_cand.get("dictionary", ""),
                        storage_bytes=hook_storage if tok_winner_kind != "literal" else 0,
                        cached_fraction=0.45,
                    )
                )

            # 9. full-router (text + dict + expected recovery + cache savings)
            full_costs = {}
            for c in cands:
                c_ref = REF_RE.search(c["text"])
                rec_toks = (orig_tokens + count(c_ref.group(0))) if c_ref and c["kind"] != "literal" else 0
                dict_toks = count(c.get("dictionary", ""))
                full_costs[c["kind"]] = {
                    "Text": {"Tokens": count(c["text"])},
                    "Dictionary": {"Tokens": dict_toks},
                    "ExpectedRecovery": sc["recovery_prob"] * rec_toks,
                    "CacheReadSavings": 0.5 * orig_tokens if c["kind"] == "literal" else 0.0,
                }
            full_winner_kind = _probe(
                repo_root,
                [{
                    "Candidates": cands,
                    "Costs": full_costs,
                    "MinimumSavings": 1,
                    "Approved": {c["kind"]: True for c in cands if c["verified"]},
                }],
                "select",
            )[0]
            full_cand = by_kind[full_winner_kind]
            full_need_rec = bool(sc["query"]) and (sc["query"] not in full_cand["text"]) and bool(ref)
            if full_need_rec:
                rec_out, rec_ms = invoke_hooks(["around", ref, "--context", "1", "--", sc["query"]])
                arm_records["full-router"].append(
                    make_record(
                        full_cand["text"],
                        hook_ms + rec_ms,
                        recoveries=1,
                        recovered_tokens=count(rec_out),
                        calls=2,
                        dictionary_text=full_cand.get("dictionary", ""),
                        evidence_text=rec_out,
                        storage_bytes=hook_storage,
                        cached_fraction=0.5,
                    )
                )
            else:
                arm_records["full-router"].append(
                    make_record(
                        full_cand["text"],
                        hook_ms,
                        dictionary_text=full_cand.get("dictionary", ""),
                        storage_bytes=hook_storage if full_winner_kind != "literal" else 0,
                        cached_fraction=0.5,
                    )
                )

    matrix = {arm: compute_arm_metrics(arm_records[arm], model=cost_model) for arm in ARMS}
    return {
        "environment": "local-fixture-harness",
        "model": model_name,
        "encoding": tokenizer.name,
        "cost_model": cost_model,
        "paid_api_calls": False,
        "metric_notes": METRIC_NOTES,
        "scenarios": [sc["name"] for sc in scenarios],
        "arms": matrix,
        "semantic_success_rate": {arm: semantic_success_rate(arm_records[arm]) for arm in ARMS},
        "per_arm_scenarios": arm_records,
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("hooks", type=Path, help="Path to hypercomp binary")
    parser.add_argument("--model", default="gpt-5")
    parser.add_argument("--cost-model", default="gpt-5.4", choices=sorted(RATES))
    parser.add_argument(
        "--allow-paid",
        action="store_true",
        default=False,
        help="Explicitly authorize live paid API calls (disabled by default)",
    )
    parser.add_argument(
        "--live",
        action="store_true",
        default=False,
        help="Attempt live provider run (requires --allow-paid)",
    )
    args = parser.parse_args()
    if args.live:
        require_paid_authorization(args.allow_paid)
        raise RuntimeError("Live provider runner is not configured in local-only harness.")

    hooks_bin = args.hooks.resolve(strict=True)
    report = evaluate_matrix(hooks_bin, model_name=args.model, cost_model=args.cost_model)
    print(json.dumps(report, indent=2))


if __name__ == "__main__":
    main()

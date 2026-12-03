#!/usr/bin/env python3
"""Price measured benchmark tokens at a dated standard API rate, offline."""

import argparse
from collections import defaultdict
from decimal import Decimal
import json
from math import fsum
from pathlib import Path
from typing import NamedTuple, Tuple


RATE_DATE = "2026-12-02"
ARCHIVE = Path(__file__).resolve().parents[1] / "docs" / "benchmarks"
CODEX_USAGE_FIELDS = (
    "input_tokens", "cached_input_tokens", "output_tokens", "cache_write_tokens",
    "cache_write_30m_tokens", "cache_write_12h_tokens",
)


class Rates(NamedTuple):
    ordinary: str
    read: str
    output: str
    writes: Tuple[str, ...] = ()


RATES = {
    "claude-sonnet-4-6": Rates("3", "0.30", "15", ("3.75", "6")),
    "claude-sonnet-5-5": Rates("2", "0.10", "10", ("2.50", "4")),
    "claude-opus-5-5": Rates("4", "0.20", "20", ("5", "8")),
    "gpt-5.4": Rates("2.50", "0.25", "15"),
    "gpt-6.2-sol": Rates("2", "0.10", "10", ("2.50", "5")),
}


def count(value):
    return type(value) is int and value >= 0


def sum_codex_usage(turns):
    totals = {}
    for field in CODEX_USAGE_FIELDS:
        values = [turn.get(field) for turn in turns]
        totals[field] = sum(values) if values and all(count(n) for n in values) else None
    return totals


def ordinary_codex_input(row):
    input_tokens, cached = (row.get(key) for key in ("input_tokens", "cached_input_tokens"))
    writes = row.get("cache_write_tokens")
    rates = RATES.get(row.get("model"))
    if writes is None and rates and not rates.writes:
        writes = 0
    if all(count(n) for n in (input_tokens, cached, writes)) and cached + writes <= input_tokens:
        return input_tokens - cached - writes
    return None


def price_row(row, override=None, ttl=None):
    """ttl="5m" reprices every cache write at the 5-minute rate (API default); None keeps the recorded split."""
    if row.get("simulated"):
        return {"status": "simulated"}
    if row.get("usage_incomplete"):
        return {"status": "missing_usage"}
    models = row.get("models") or [row.get("model")]
    if len(models) != 1:
        return {"status": "mixed_models"}
    model = models[0]
    standard = RATES.get(model)
    if not standard and (not override or not model):
        return {"status": "unknown_model"}
    if row.get("service_tier") not in (None, "default", "standard"):
        return {"status": "unknown_service_tier"}
    rates = override or standard
    claude = model.startswith("claude-")
    input_tokens, output = row.get("input_tokens"), row.get("output_tokens")
    read = row.get("cache_read_input_tokens" if claude else "cached_input_tokens")
    if not all(count(n) for n in (input_tokens, output, read)):
        return {"status": "missing_usage"}
    # The old Codex hooks runner filled an absent completed turn with zeroes.
    if input_tokens == output == read == 0 and row.get("returncode", 0):
        return {"status": "missing_usage"}
    if not claude and input_tokens > 272_000:
        return {"status": "unknown_context_tier"}

    write = row.get("cache_creation_input_tokens" if claude else "cache_write_tokens")
    short, long = (row.get(key) for key in (
        ("ephemeral_5m_input_tokens", "ephemeral_1h_input_tokens") if claude
        else ("cache_write_30m_tokens", "cache_write_12h_tokens")
    ))
    if any(n is not None and not count(n) for n in (write, short, long)):
        return {"status": "inconsistent_usage"}
    if write is None and short is not None and long is not None:
        write = short + long
    if ttl == "5m" and write is not None:
        short, long = write, 0
    known_writes = (short or 0) + (long or 0)
    if write is not None and (known_writes > write or
                              (short is not None and long is not None and known_writes != write)):
        return {"status": "inconsistent_usage"}

    ordinary, cache, generated = (Decimal(str(rate)) for rate in rates[:3])
    if not rates.writes:
        if write or known_writes:
            return {"status": "missing_write_rates"}
        write = 0
    if claude and write is None:
        return {"status": "missing_usage"}

    nonread = input_tokens if claude else input_tokens - read
    if nonread < 0 or (not claude and max(write or 0, known_writes) > nonread):
        return {"status": "inconsistent_usage"}

    low = high = nonread * ordinary + read * cache + output * generated
    # OpenAI's inclusive input already contains writes at the ordinary rate.
    if rates.writes:
        short_rate, long_rate = map(Decimal, rates.writes)
        if not claude:
            short_rate -= ordinary
            long_rate -= ordinary
        fixed = (short or 0) * short_rate + (long or 0) * long_rate
        unknown = (write if write is not None else nonread) - known_writes
        alternatives = [rate for n, rate in ((short, short_rate), (long, long_rate)) if n is None]
        if write is None:
            alternatives.append(Decimal(0))
        low += fixed + unknown * min(alternatives, default=0)
        high += fixed + unknown * max(alternatives, default=0)
    return {
        "status": "estimated" if low == high else "range",
        "model": model,
        "rate_date": RATE_DATE if override is None else None,
        "min_usd": float(low / 1_000_000),
        "max_usd": float(high / 1_000_000),
    }


def price_group(rows, override=None, ttl=None):
    costs = [price_row(row, override, ttl) for row in rows]
    measured = [cost for cost in costs if "min_usd" in cost]
    return {
        "priced_attempts": len(measured),
        "attempts": len(rows),
        "min_usd": fsum(cost["min_usd"] for cost in measured) if measured else None,
        "max_usd": fsum(cost["max_usd"] for cost in measured) if measured else None,
    }


def usd(low, high):
    if low is None:
        return "Unavailable"
    if low == high:
        return f"${low:.6f}"
    return f"${low:.6f}–${high:.6f}"


def load_rows(path):
    text = path.read_text()
    return [json.loads(line) for line in text.splitlines() if line.strip()] if path.suffix == ".jsonl" else json.loads(text)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("paths", nargs="*", type=Path)
    parser.add_argument("--rows", action="store_true", help="Print JSONL with per-attempt cost estimates.")
    args = parser.parse_args()
    paths = args.paths or sorted(ARCHIVE.glob("*.json*"))
    if args.rows:
        for path in paths:
            if path.suffix != ".jsonl":
                parser.error("--rows requires JSONL attempt data")
            for row in load_rows(path):
                print(json.dumps({**row, "token_cost": price_row(row)}))
        return

    print(f"Standard API token rates checked {RATE_DATE}. Totals cover priced attempts only.\n")
    print("| Benchmark | Phase | Model | Arm | Priced / attempts | USD |")
    print("| --- | --- | --- | --- | ---: | ---: |")
    for path in paths:
        rows = load_rows(path)
        if path.suffix != ".jsonl":
            coverage = "No model calls" if isinstance(rows, dict) and "cases" in rows else "Audit only"
            print(f"| {path.name} | | | | {coverage} | N/A |")
            continue
        groups = defaultdict(list)
        for row in rows:
            models = row.get("models") or [row.get("model") or row.get("requested_model") or "Unknown"]
            groups[row.get("phase", "all"), ", ".join(models), row["arm"]].append(row)
        for (phase, model, arm), group in sorted(groups.items()):
            cost = price_group(group)
            ratio = f"{cost['priced_attempts']}/{cost['attempts']}"
            print(f"| {path.name} | {phase} | {model} | {arm} | {ratio} | {usd(cost['min_usd'], cost['max_usd'])} |")


if __name__ == "__main__":
    main()

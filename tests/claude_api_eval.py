#!/usr/bin/env python3
"""Opt-in first-party API canaries. Prints per-attempt measurements without prompt contents."""
import argparse
import json
import os
import secrets
import subprocess
import tempfile
import time
from pathlib import Path

MODEL = "claude-sonnet-4-6"


def cli(binpath, env, *args, payload=None):
    value = None if payload is None else json.dumps(payload)
    return subprocess.run([binpath, *args], input=value, text=True, capture_output=True,
                          env=env, check=True).stdout


def session(binary, env, mode, model):
    session_id = cli(binary, env, "init", "--model", model, "--mode", mode).strip()
    return {**env, "HC_CLAUDE_SESSION": session_id}


def request(binary, env, payload, flags=()):
    start = time.monotonic()
    reply = json.loads(cli(binary, env, "request", *flags, payload=payload))
    report = json.loads(cli(binary, env, "report", payload=reply))
    return reply, {"seconds": round(time.monotonic() - start, 3), "model": reply["model"],
                   "usage": report["usage"], "standard_token_usd": report.get("estimated_cost_usd")}


def tool_canary(binary, env, model, mode, expected):
    """Two turns per arm. Never executes model-supplied commands."""
    env = session(binary, env, mode, model)
    tool = {"name": "Bash", "description": "Read the result of the fixture's single cargo test.",
            "input_schema": {"type": "object", "properties": {"command": {"type": "string", "enum": ["cargo test"]}},
                             "required": ["command"], "additionalProperties": False}}
    prompt = "Call Bash with cargo test. Then return only the code after 'warning:'."
    payload = {"model": model, "tools": [tool], "messages": [{"role": "user", "content": prompt}], "max_tokens": 256}
    reply, first = request(binary, env, payload)
    calls = [b for b in reply["content"] if b["type"] == "tool_use"]
    stats = {"case": "tool", "arm": mode, "attempts": [first], "verified": False}
    if len(calls) != 1 or calls[0]["name"] != "Bash" or calls[0]["input"] != {"command": "cargo test"}:
        return stats
    output = "    Blocking waiting for file lock on build directory\n" * 300 + "warning: " + expected
    payload["messages"].extend([{"role": "assistant", "content": reply["content"]},
                                {"role": "user", "content": [{"type": "tool_result", "tool_use_id": calls[0]["id"], "content": output}]}])
    reply, final = request(binary, env, payload)
    stats["attempts"].append(final)
    stats["verified"] = "".join(b["text"] for b in reply["content"] if b["type"] == "text").strip() == expected
    return stats


def cache_canary(binary, env, model, added):
    """Two calls sharing one prefix per case. Actual counters determine whether writes/hits occurred."""
    env = session(binary, env, "observe", model)
    prefix = secrets.token_hex(16) + "\n" + "Fixture background for the cache measurement.\n" * 1200
    payload = {"model": model, "system": prefix, "messages": [{"role": "user", "content": [
        {"type": "text", "text": "Reply with OK", "cache_control": {"type": "ephemeral"}}]}], "max_tokens": 64}
    reply, first = request(binary, env, payload)
    # Keep the first breakpoint fixed in the first request; move it by exactly
    # the requested number of content blocks in the second. Use two independent prefixes.
    original = payload["messages"][0]["content"]
    original[0].pop("cache_control")
    suffix = [{"type": "text", "text": "Fixture note."} for _ in range(added - 1)]
    suffix.append({"type": "text", "text": "Reply with OK", "cache_control": {"type": "ephemeral"}})
    original.extend(suffix)
    reply2, final = request(binary, env, payload)
    ok = all("".join(b["text"] for b in r["content"] if b["type"] == "text").strip() == "OK" for r in (reply, reply2))
    return {"case": "lookback", "added_blocks": added, "attempts": [first, final], "verified": ok}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=lambda v: str(Path(v).resolve(strict=True)))
    parser.add_argument("--model", default=MODEL)
    parser.add_argument("--case", choices=("tool", "cache"), default="tool")
    parser.add_argument("--allow-billed", action="store_true", help="authorize up to four calls at the model's API rate")
    args = parser.parse_args()
    if not args.allow_billed or not os.environ.get("ANTHROPIC_API_KEY"):
        parser.exit(2, "Requires --allow-billed and your own ANTHROPIC_API_KEY. Zero requests sent.\n")
    with tempfile.TemporaryDirectory() as tmp:
        env = {**os.environ, "HC_CLAUDE_STATE_DIR": str(Path(tmp) / "sessions")}
        rows = []
        if args.case == "cache":
            for blocks in (19, 20):
                rows.append(cache_canary(args.binary, env, args.model, blocks))
        else:
            expected = secrets.token_hex(6)
            for mode in ("observe", "compact"):
                rows.append(tool_canary(args.binary, env, args.model, mode, expected))
        print(json.dumps(rows, indent=2))
        return 0 if all(row["verified"] for row in rows) else 1


if __name__ == "__main__":
    raise SystemExit(main())

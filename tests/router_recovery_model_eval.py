#!/usr/bin/env python3
"""Local model evaluation of query discovery against a real saved tool artifact."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import random
import re
import subprocess
import tempfile
import time

try:
    from llama_cpp import Llama, LlamaGrammar, __version__ as LLAMA_CPP_PYTHON_VERSION
except ImportError:
    Llama = None
    LlamaGrammar = None
    LLAMA_CPP_PYTHON_VERSION = None

from hooks_bench import REF_RE, extract_claude_output
from long_session_eval import _parse_strict_json, build_unknown_query_recovery, count_traces, make_tokens
from router_model_eval import DEFAULT_LLAMA_SERVER, GrammarSpec, LlamaServerClient


def trial(model, data, question, search=None, require_search=False, structured=False):
    instructions = (
        "Use only the tool output below. Answer the question with the requested JSON object."
        if search is None else
        "Use the saved tool output below. If details are omitted, request a literal substring "
        "search by answering exactly one line of the form SEARCH <substring>. "
        "Use a short substring likely to occur in a test identifier, not a whole sentence. "
        "Once you have evidence, answer the question with the requested JSON object."
    )
    if require_search:
        instructions = (
            "The saved output omits the passing tests. First write one SEARCH line with a short "
            "substring to look for in a test name. Test names use underscores between words. "
            "Do not try to answer the question before seeing the search result."
        )
    response_format = None
    if structured:
        instructions += " Copy the entire identifier, including the namespace before ::. Omit the test prefix."
        response_format = {"type": "json_object", "schema": {
            "type": "object", "required": ["case", "duration_ms"], "additionalProperties": False,
            "properties": {
                "case": {"type": "string", "pattern": "^[A-Za-z0-9_]+::[A-Za-z0-9_]+$"},
                "duration_ms": {"type": "integer"},
            },
        }}
    first_question = question.split(" Return only ", 1)[0] if require_search else question
    artifact = "" if require_search else f"{data}\n\n"
    messages = [{"role": "user", "content": f"{instructions}\n\n{artifact}{first_question}"}]
    model.reset()
    turns = []
    start = time.perf_counter()
    for step in range(3):
        grammar = None
        if require_search and step == 0:
            spec = GrammarSpec('root ::= "SEARCH " [A-Za-z0-9_.:-]{1,80}')
            grammar = spec if isinstance(model, LlamaServerClient) else spec.for_llama_cpp()
        generation = model.create_chat_completion(messages, temperature=0, max_tokens=96,
                                                  grammar=grammar, response_format=response_format)
        answer = generation["choices"][0]["message"]["content"].strip()
        row = {"answer": answer, **generation["usage"]}
        turns.append(row)
        query = re.fullmatch(r"SEARCH ([A-Za-z0-9_.:-]{1,80})", answer)
        if search is None or query is None or step == 2:
            break
        result = search(query[1])
        row["search"] = query[1]
        row["matches"] = len(json.loads(result)["matches"])
        messages.extend([
            {"role": "assistant", "content": answer},
            {"role": "user", "content": f"Search result:\n{result}\n{question}"},
        ])
    return {"turns": turns, "answer": answer, "model_calls": len(turns),
            "recovery_calls": sum("search" in t for t in turns),
            "seconds": round(time.perf_counter() - start, 3),
            **{key: sum(t[key] for t in turns) for key in (
                "prompt_tokens", "completion_tokens", "total_tokens"
            )}}


def field_checks(answer, expected):
    """Diagnose copying and extraction errors without weakening strict success."""
    try:
        obj = _parse_strict_json(answer)
    except ValueError:
        obj = None
    case = obj.get("case") if isinstance(obj, dict) else None
    duration = obj.get("duration_ms") if isinstance(obj, dict) else None
    return {
        "case_exact": case == expected["case"],
        "case_mentioned": expected["case"] in answer,
        "duration_exact": type(duration) is int and duration == expected["duration_ms"],
    }


def select_label(model, options, question, context):
    labels = dict(zip("ABC", options))
    choices = "".join(f"{label}. {row.get('text', '')}" for label, row in labels.items())
    prompt = (f"{context}\nChoose the evidence line that answers the question. "
              f"Output its letter, or NONE if no line answers.\n{question}\n{choices}")
    allowed = " | ".join(json.dumps(label) for label in [*labels, "NONE"])
    spec = GrammarSpec(f"root ::= {allowed}")
    grammar = spec if isinstance(model, LlamaServerClient) else spec.for_llama_cpp()
    model.reset()
    completion = model.create_chat_completion([{"role": "user", "content": prompt}],
                                              temperature=0, max_tokens=8, grammar=grammar)
    selected = completion["choices"][0]["message"]["content"].strip()
    return labels.get(selected), {
        "answer": selected, "display_lines": [row["line"] for row in options], **completion["usage"]
    }


def answer_from_row(row):
    record = re.fullmatch(r"test ([\w]+::[\w]+_([0-9]{1,9})ms(?:_[\w]+)?) \.\.\. ok\n?",
                          (row or {}).get("text", ""), flags=re.ASCII)
    return json.dumps({"case": record[1], "duration_ms": int(record[2])}) if record else ""

def choose_evidence(model, matches, question, rotation, context, pairwise=False):
    """Resolve a selected row mechanically; the model never writes answer fields."""
    pivot = rotation % max(1, len(matches))
    options = matches[pivot:] + matches[:pivot]
    start = time.perf_counter()
    row, turn = select_label(model, options[:2] if pairwise else options, question, context)
    turns = [turn]
    if pairwise and len(options) == 3:
        finalists = [row, options[2]] if row is not None else [options[2]]
        row, turn = select_label(model, finalists, question, context)
        turns.append(turn)
    answer = answer_from_row(row)
    return {
        "turns": turns, "answer": answer, "model_calls": len(turns),
        "selected_label": turn["answer"], "selected_line": (row or {}).get("line"),
        "display_lines": [r["line"] for r in options],
        "seconds": round(time.perf_counter() - start, 3),
        **{key: sum(t[key] for t in turns) for key in ("prompt_tokens", "completion_tokens", "total_tokens")},
    }


def exact_lines(matches):
    lines = {}
    for match in matches:
        for number, line in enumerate(match.get("text", "").splitlines(keepends=True), match["first"]):
            lines[number] = line
    return "".join(lines[number] for number in sorted(lines))


def grouped_lines(matches):
    return "".join(
        f"Hit {rank}: matched original line {match['line']}; showing {match['first']}–{match['last']}.\n"
        + match.get("text", "")
        for rank, match in enumerate(matches, 1)
    )


def run_fixture(model, hooks, seed, arms, choice_offset, adversarial, multiline):
    with tempfile.TemporaryDirectory(prefix="hc-local-model-recovery-") as directory:
        root = Path(directory)
        work, bindir = root / "work", root / "bin"
        work.mkdir()
        bindir.mkdir()
        env = {**os.environ, "HC_HOOKS_STATE_DIR": str(root / "state")}
        scenario = build_unknown_query_recovery(work, bindir, make_tokens(random.Random(seed)),
                                                adversarial=adversarial, multiline=multiline)
        cargo = subprocess.run([bindir / "cargo", "test"], text=True, capture_output=True)
        assert cargo.returncode == 1

        def invoke(*args, payload=None):
            return subprocess.run([hooks, *args], cwd=work, env=env, input=payload,
                                  check=True, text=True, capture_output=True).stdout

        response = invoke("handle", "claude", "--mode", "compact", payload=json.dumps({
            "hook_event_name": "PostToolUse", "tool_name": "Bash", "tool_use_id": "suite",
            "session_id": "fixture", "cwd": str(work), "tool_input": {"command": "cargo test"},
            "tool_response": {"stdout": cargo.stdout, "stderr": "", "exitCode": 1, "interrupted": False},
        }))
        view = extract_claude_output(response, cargo.stdout)
        ref = REF_RE.search(view).group(1)
        assert "cold_cache_refresh_session" not in view and invoke("show", ref) == cargo.stdout
        if multiline:
            assert f"timing::elapsed_{scenario['expected']['duration_ms']}ms" not in view

        question = scenario["turns"][-1]
        rows = {}
        for arm in random.Random(seed).sample(arms, k=len(arms)):
            if arm in ("native", "native-structured"):
                result = trial(model, cargo.stdout, question["prompt"], structured=arm == "native-structured")
            elif arm.startswith("hypercompact-query-"):
                query = question["prompt"].split(". ", 1)[0]
                context, limit, structured = {
                    "hypercompact-query-structured": (0, 3, True),
                    "hypercompact-query-around": (1, 3, False),
                    "hypercompact-query-around-top1": (1, 1, False),
                    "hypercompact-query-around-structured": (1, 1, True),
                    "hypercompact-query-around-wide-structured": (2, 1, True),
                    "hypercompact-query-around-three-structured": (1, 3, True),
                    "hypercompact-query-around-grouped": (1, 3, True),
                }.get(arm, (0, 3, False))
                recovery = ("around", ref, "--context", str(context)) if context else ("search", ref)
                evidence = invoke(*recovery, "--related", "--limit", str(limit), "--", query)
                matches = json.loads(evidence)["matches"]
                if arm == "hypercompact-query-view":
                    visible = evidence
                elif arm == "hypercompact-query-around-grouped":
                    visible = grouped_lines(matches)
                elif context or multiline:
                    visible = exact_lines(matches)
                else:
                    visible = "".join(row.get("text", "") for row in matches)
                if arm == "hypercompact-query-top1":
                    row = next(iter(matches), None)
                    result = {
                        "turns": [], "answer": answer_from_row(row), "model_calls": 0,
                        "selected_line": (row or {}).get("line"),
                        "prompt_tokens": 0, "completion_tokens": 0, "total_tokens": 0,
                    }
                elif arm in ("hypercompact-query-choice", "hypercompact-query-pairwise"):
                    semantic_question = "Which passing test refreshes a session when the cache is cold?"
                    result = choose_evidence(model, matches, semantic_question, seed + choice_offset, view,
                                             pairwise=arm == "hypercompact-query-pairwise")
                else:
                    result = trial(model, view + "\nRelevant exact lines:\n" + visible, question["prompt"],
                                   structured=structured)
                ranked = [row["line"] for row in matches]
                needle = scenario["needle_line"]
                result.update(recovery_calls=1, ranked_query=query, ranked_lines=ranked,
                              needle_rank=ranked.index(needle) + 1 if needle in ranked else None,
                              recovery_tokens=len(model.tokenize(visible.encode(), add_bos=False)))
                if multiline:
                    timing = f"test timing::elapsed_{scenario['expected']['duration_ms']}ms ... ok\n"
                    result["timing_record_retrieved"] = timing in visible.splitlines(keepends=True)
            else:
                result = trial(model, view, question["prompt"],
                               lambda query: invoke("search", ref, "--limit", "6", "--", query),
                               require_search=arm == "hypercompact-guided-search")
            traces = count_traces(work)
            result["passed"] = question["check"](result["answer"]) and traces == {"cargo": 1}
            result.update(field_checks(result["answer"], scenario["expected"]))
            result["reruns"] = traces.get("cargo", 0) - 1
            rows[arm] = result
        return rows


def summarize(fixtures, arms):
    summary = {}
    for arm in arms:
        results = [fixture["arms"][arm] for fixture in fixtures]
        successes = sum(row["passed"] for row in results)
        tokens = sum(row["total_tokens"] for row in results)
        summary[arm] = {
            "trials": len(results), "successes": successes, "tokens": tokens,
            "successes_per_1000_tokens": round(1000 * successes / tokens, 5) if tokens else None,
            "exact_identifiers": sum(row["case_exact"] for row in results),
            "exact_durations": sum(row["duration_exact"] for row in results),
            "recovery_calls": sum(row.get("recovery_calls", 0) for row in results),
            "reruns": sum(row["reruns"] for row in results),
        }
    return summary


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("model", type=Path, help="local GGUF file")
    parser.add_argument("hooks", type=Path, help="locally built hypercomp")
    parser.add_argument("--backend", choices=("llama-cpp-python", "llama-server"), default="llama-cpp-python")
    parser.add_argument("--server-bin", type=Path, default=DEFAULT_LLAMA_SERVER)
    parser.add_argument("--gpu-layers", type=int, default=99)
    parser.add_argument("--gguf-repo", default=None)
    parser.add_argument("--seeds", type=int, nargs="+", default=[4, 8, 12])
    parser.add_argument("--threads", type=int, default=4)
    parser.add_argument("--batch-threads", type=int, default=8)
    parser.add_argument("--chat-format", default="chatml")
    single_record_arms = ["native", "hypercompact-search", "hypercompact-guided-search",
            "hypercompact-query-view", "hypercompact-query-lines", "hypercompact-query-structured",
            "hypercompact-query-choice", "hypercompact-query-pairwise", "hypercompact-query-top1"]
    multiline_arms = ["native", "native-structured", "hypercompact-query-lines", "hypercompact-query-around",
                      "hypercompact-query-around-top1", "hypercompact-query-around-structured"]
    expanded_arms = ["hypercompact-query-around-wide-structured", "hypercompact-query-around-three-structured",
                     "hypercompact-query-around-grouped"]
    arms = list(dict.fromkeys(single_record_arms + multiline_arms + expanded_arms))
    parser.add_argument("--arms", nargs="+", choices=arms)
    parser.add_argument("--choice-offset", type=int, default=0, help="Rotate candidate rows by this extra offset")
    parser.add_argument("--adversarial", action="store_true", help="Add a high-ranking negated decoy")
    parser.add_argument("--multiline", action="store_true", help="Put the duration in a separate adjacent record")
    args = parser.parse_args()
    if args.arms is None:
        args.arms = multiline_arms if args.multiline else single_record_arms
    if args.multiline and set(args.arms) - set(multiline_arms + expanded_arms):
        parser.error("--multiline supports only " + ", ".join(multiline_arms + expanded_arms))
    model_path = args.model.resolve(strict=True)
    with model_path.open("rb") as handle:
        digest = hashlib.file_digest(handle, "sha256").hexdigest()
    if args.backend == "llama-server":
        model = LlamaServerClient(
            model_path=model_path,
            server_bin=args.server_bin,
            n_ctx=12288,
            threads=args.threads,
            batch_threads=args.batch_threads,
            seed=42,
            gpu_layers=args.gpu_layers,
            disable_thinking=True,
        )
        runtime_version = model.runtime_version
    else:
        if Llama is None:
            raise RuntimeError("llama_cpp is not installed; pass --backend llama-server")
        model = Llama(model_path=str(model_path), n_ctx=12288, n_threads=args.threads, n_threads_batch=args.batch_threads,
                      seed=42, chat_format=args.chat_format, verbose=False)
        runtime_version = LLAMA_CPP_PYTHON_VERSION
    hooks = args.hooks.resolve(strict=True)
    try:
        fixtures = [{"seed": seed, "arms": run_fixture(model, hooks, seed, args.arms, args.choice_offset,
                                                       args.adversarial, args.multiline)} for seed in args.seeds]
    finally:
        if hasattr(model, "close"):
            model.close()
    print(json.dumps({
        "model": model_path.name,
        "gguf_repo": args.gguf_repo,
        "gguf_filename": model_path.name,
        "sha256": digest,
        "backend": args.backend,
        "runtime_version": runtime_version,
        "thinking_disabled": args.backend == "llama-server",
        "threads": args.threads, "batch_threads": args.batch_threads, "chat_format": args.chat_format, "temperature": 0,
        "adversarial": args.adversarial, "multiline": args.multiline, "choice_offset": args.choice_offset,
        "fixtures": fixtures, "summary": summarize(fixtures, args.arms),
    }, indent=2))


if __name__ == "__main__":
    main()

#!/usr/bin/env python3
"""Compare response skills with native clients on matched, tool-free tasks."""
import argparse
import json
import os
from pathlib import Path
import random
import re
import shutil
import subprocess
import tempfile
import time

from benchmark_costs import price_row
from codex_hooks_eval import parse_codex_ndjson

ROOT = Path(__file__).resolve().parents[1]
CASES = {
    "handoff": ("Write an operator handoff. The deploy of build v2.7 failed in eu-west-1. "
                "Rollback succeeded. Retry only after queue depth falls below 200.",
                ("v2.7", "eu-west-1", "rollback", r"below[ *]*200|<\s*200|under[ *]*200|less than[ *]*200")),
    "diagnosis": ("Explain this failure and workaround to a developer. Read-only mode rejects "
                  "writes with EROFS. Use /tmp/results for scratch output. The input stays at /data/source.",
                  ("EROFS", "/tmp/results", "/data/source", "read-only")),
    "json": ('Return only JSON with keys passed, failed, and skipped. The counts are 42, 0, and 3.',
             ()),
    "incident": ("Write an incident update for users. Requests taking over 10 s timed out. "
                 "A restart restored service at 14:32 UTC. Root cause is still unknown.",
                 ("10", "14:32 UTC", "restart", r"unknown|under investigation|still investigating|investigation ongoing|not yet (known|confirmed|identified|determined)")),
}


def trial(client, model, prompt, skill, work, env):
    if client == "claude":
        command = ["claude", "-p", "--model", model, "--effort", "low", "--setting-sources", "",
                   "--strict-mcp-config", "--no-session-persistence", "--tools", "", "--output-format", "json"]
        if skill:
            path = work / "skill.txt"
            path.write_text(skill)
            command += ["--append-system-prompt-file", str(path)]
    else:
        command = ["codex", "exec", "--ephemeral", "--skip-git-repo-check", "--ignore-user-config",
                   "--sandbox", "read-only", "--json", "-m", model, "-c", 'model_reasoning_effort="low"']
        if skill:
            command += ["-c", "developer_instructions=" + json.dumps(skill)]
    start = time.monotonic()
    proc = subprocess.run(command + [prompt + "\nAnswer directly without tools."], cwd=work,
                          env=env, capture_output=True, text=True, timeout=90)
    row = {"exit": proc.returncode, "seconds": round(time.monotonic() - start, 3)}
    if client == "codex":
        parsed = parse_codex_ndjson(proc.stdout)
        answer = parsed.pop("final_text")
        parsed.pop("error")
        row.update(parsed, model=model)
    else:
        try:
            parsed = json.loads(proc.stdout)
        except ValueError:
            parsed = {}
        answer = parsed.get("result", "")
        usage = parsed.get("usage") or {}
        row.update(usage, models=list((parsed.get("modelUsage") or {}).keys()))
        row.update(usage.get("cache_creation") or {})
        row["requested_model"] = model
    return row, answer


def missing_requirements(case, answer):
    _, literals = CASES[case]
    exact = literals[:-1] if case in ("handoff", "incident") else literals
    missing = [literal for literal in exact if literal.lower() not in answer.lower()]
    if case in ("handoff", "incident") and not re.search(literals[-1], answer, re.IGNORECASE):
        missing.append(literals[-1])
    if case == "json":
        try:
            data = json.loads(answer)
            valid = (data == {"passed": 42, "failed": 0, "skipped": 3}
                     and all(type(value) is int for value in data.values()))
        except ValueError:
            valid = False
        if not valid:
            missing.append("exact JSON")
    return missing


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("client", choices=["claude", "codex"])
    parser.add_argument("model")
    parser.add_argument("caveman_skill", type=Path, nargs="?", default=None)
    parser.add_argument("--repetitions", type=int, default=2)
    args = parser.parse_args()
    skills = {"native": ""}
    skill_pairs = [("hypercompact-skill", ROOT / "skills/hypercompact/SKILL.md")]
    if args.caveman_skill is not None:
        skill_pairs.append(("caveman-skill", args.caveman_skill))
    for arm, file in skill_pairs:
        skills[arm] = file.read_text().split("---", 2)[2].strip()
    # Control for H-A4: same brevity goal, full grammatical sentences, no telegraphic style.
    skills["concise-prose"] = ("Answer as briefly as the task allows. Use complete, grammatical sentences. "
                               "Drop filler, pleasantries and restated questions. Keep every number, name, path "
                               "and condition from the request exactly as written.")
    rng = random.Random(8745)
    with tempfile.TemporaryDirectory(prefix="hc-skill-eval-") as tmp:
        work = Path(tmp)
        env = {k: v for k, v in os.environ.items() if not k.startswith(
            ("ANTHROPIC_", "OPENAI_", "CLAUDE_CODE_USE_", "HC_"))}
        env.pop("CLAUDECODE", None)
        if args.client == "codex":
            auth = Path(os.environ.get("CODEX_HOME", Path.home() / ".codex")) / "auth.json"
            home = work / "codex"
            home.mkdir(mode=0o700)
            shutil.copyfile(auth, home / "auth.json")
            (home / "auth.json").chmod(0o600)
            env["CODEX_HOME"] = str(home)
        for repeat in range(1, args.repetitions + 1):
            for case, (prompt, literals) in CASES.items():
                arms = list(skills)
                rng.shuffle(arms)
                for arm in arms:
                    try:
                        row, answer = trial(args.client, args.model, prompt, skills[arm], work, env)
                    except subprocess.TimeoutExpired:
                        row, answer = {"exit": 124}, ""
                    missing = missing_requirements(case, answer)
                    passed = row["exit"] == 0 and not missing and not row.get("command_calls")
                    row.update(case=case, arm=arm, repeat=repeat, answer=answer, missing=missing, passed=passed)
                    row["token_cost"] = price_row(row)
                    print(json.dumps(row), flush=True)


if __name__ == "__main__":
    main()

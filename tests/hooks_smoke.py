#!/usr/bin/env python3
"""Integration tests for hypercomp and hypercomp hooks across Claude, Codex, and AGY."""

from contextlib import contextmanager
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
from threading import Thread

from hooks_bench import extract_claude_output, make_fixtures

LINE = "    Blocking waiting for file lock on build directory\n"
ORIGINAL = LINE * 120 + "warning: hooks_smoke_sentinel\n"
MODEL = "gpt-5.4"


def sse_events(response_id, item):
    response = {
        "id": response_id,
        "object": "response",
        "model": MODEL,
        "status": "completed",
        "output": [item],
        "usage": {"input_tokens": 100, "output_tokens": 10, "total_tokens": 110},
    }
    for seq, (ev, data) in enumerate([
        ("response.created", {"response": {**response, "status": "in_progress", "output": []}}),
        ("response.output_item.added", {"output_index": 0, "item": item}),
        ("response.output_item.done", {"output_index": 0, "item": item}),
        ("response.completed", {"response": response}),
    ]):
        payload = json.dumps({"type": ev, "sequence_number": seq, **data})
        yield f"event: {ev}\ndata: {payload}\n\n".encode()


@contextmanager
def serve(handler):
    with ThreadingHTTPServer(("127.0.0.1", 0), handler) as srv:
        worker = Thread(target=srv.serve_forever, daemon=True)
        worker.start()
        try:
            yield srv.server_port
        finally:
            srv.shutdown()
            worker.join()


def unwrap_output(text):
    marker = "Output:\n"
    idx = text.find(marker)
    assert idx >= 0, f"missing Output: header in {text!r}"
    return text[idx + len(marker) :]


def main():
    if len(sys.argv) != 2:
        raise SystemExit("usage: hooks_smoke.py /path/to/hypercomp-or-hypercomp")
    exe = str(Path(sys.argv[1]).resolve(strict=True))
    is_hypercomp = Path(exe).name == "hypercomp"

    def hooks_cmd(*args):
        return ([exe, "hooks"] if is_hypercomp else [exe]) + list(args)

    with tempfile.TemporaryDirectory(prefix="hypercomp-smoke-") as tmp:
        root = Path(tmp)
        home = root / "home"
        work = root / "work"
        bindir = root / "bin"
        state = root / "state"
        for p in (home, work, bindir):
            p.mkdir()
        state.mkdir(mode=0o700)

        cargo = bindir / "cargo"
        cargo.write_text("#!/bin/sh\n[ \"$1\" = test ] || exit 1\ncat <<'HC_EOF'\n" + ORIGINAL + "HC_EOF\n")
        cargo.chmod(0o700)

        env = {k: os.environ[k] for k in ("PATH", "LANG", "LC_ALL", "TERM") if k in os.environ}
        env.update(
            HOME=str(home),
            CLAUDE_CONFIG_DIR=str(home / ".claude"),
            CODEX_HOME=str(home / ".codex"),
            HC_HOOKS_STATE_DIR=str(state),
            PATH=str(bindir) + os.pathsep + str(Path(exe).parent) + os.pathsep + env.get("PATH", ""),
        )

        # 1. Install / Status / Uninstall in isolated temp directories (preserving existing hooks).
        (home / ".claude").mkdir(mode=0o700)
        (home / ".claude" / "settings.json").write_text(json.dumps({
            "hooks": {"PostToolUse": [{"matcher": "Edit", "hooks": [{"type": "command", "command": "echo keep-claude"}]}]}
        }))
        (home / ".codex").mkdir(mode=0o700)
        (home / ".codex" / "hooks.json").write_text(json.dumps({
            "hooks": {"PreToolUse": [{"matcher": "Write", "hooks": [{"type": "command", "command": "echo keep-codex"}]}]}
        }))

        subprocess.run(hooks_cmd("install", "all", "--scope", "user", "--mode", "compact"),
                       cwd=work, env=env, check=True, capture_output=True, text=True)
        # Inspect hook configuration without launching any installed agent CLI.
        status_bin = Path(exe).with_name("hypercomp") if is_hypercomp else exe
        st = subprocess.run([status_bin, "status", "--scope", "user", "--json"],
                            cwd=work, env={**env, "PATH": str(bindir)},
                            check=True, capture_output=True, text=True)
        statuses = json.loads(st.stdout)
        assert all(item["installed"] and item["mode"] == "compact" for item in statuses), statuses

        # Validate the generated project plugin and replay its hook events locally.
        subprocess.run(hooks_cmd("install", "agy", "--scope", "project", "--dir", str(work), "--mode", "compact"),
                       cwd=work, env=env, check=True, capture_output=True, text=True)
        plugin = work / ".agents" / "plugins" / "hypercompact"
        assert json.loads((plugin / "plugin.json").read_text())["name"] == "hypercompact"
        entries = json.loads((plugin / "hooks.json").read_text())["hypercompact"]
        assert set(entries) == {"SessionStart", "PreToolUse", "PostInvocation"}
        assert entries["PreToolUse"][0]["matcher"] == "run_command"

        # 2. AGY SessionStart + PreToolUse + exec + show + PostInvocation zero-token badge.
        agy_start = json.dumps({"hookEventName": "SessionStart", "conversationId": "agy_smoke_conv", "cwd": str(work)})
        s_agy = subprocess.run(hooks_cmd("handle", "agy", "--mode", "compact"),
                               input=agy_start, cwd=work, env=env, check=True, capture_output=True, text=True)
        assert "user_markdown" in s_agy.stdout, s_agy.stdout

        agy_event = json.dumps({
            "hookEventName": "PreToolUse",
            "conversationId": "agy_smoke_conv",
            "cwd": str(work),
            "toolCall": {"id": "toolu_agy_1", "name": "run_command", "args": {"CommandLine": "cargo test"}},
        })
        h_agy = subprocess.run(hooks_cmd("handle", "agy", "--mode", "compact"),
                               input=agy_event, cwd=work, env=env, check=True, capture_output=True, text=True)
        agy_resp = json.loads(h_agy.stdout)
        assert agy_resp["decision"] == "ask", agy_resp
        wrapped_agy = agy_resp["overwrite"]["CommandLine"]
        exec_agy = subprocess.run(["/bin/sh", "-c", wrapped_agy], cwd=work, env=env, check=True, capture_output=True, text=True)
        ref_agy = re.search(r"hypercomp show ([0-9a-f]{12,32})", exec_agy.stdout).group(1)
        assert "warning: hooks_smoke_sentinel" in exec_agy.stdout
        assert len(exec_agy.stdout) < len(ORIGINAL)
        shown_agy = subprocess.run(hooks_cmd("show", ref_agy), cwd=work, env=env, check=True, capture_output=True, text=True)
        assert shown_agy.stdout == ORIGINAL
        sliced_agy = subprocess.run(hooks_cmd("show", ref_agy, "--lines", "1:3"), cwd=work, env=env, check=True, capture_output=True, text=True)
        assert sliced_agy.stdout == LINE * 3

        agy_post_inv = json.dumps({"hookEventName": "PostInvocation", "conversationId": "agy_smoke_conv", "cwd": str(work)})
        pi1 = subprocess.run(hooks_cmd("handle", "agy", "--mode", "compact"),
                             input=agy_post_inv, cwd=work, env=env, check=True, capture_output=True, text=True)
        pi1_json = json.loads(pi1.stdout)
        assert pi1_json["injectSteps"][0]["systemMessage"]["systemMessage"] == "", pi1_json
        assert "compacted 1 output" in pi1_json["injectSteps"][0]["systemMessage"]["metadata"]["user_markdown"], pi1_json
        pi2 = subprocess.run(hooks_cmd("handle", "agy", "--mode", "compact"),
                             input=agy_post_inv, cwd=work, env=env, check=True, capture_output=True, text=True)
        assert pi2.stdout.strip() == "{}", pi2.stdout

        # 3. Real Codex CLI official PreToolUse hook (workspace-write compacts & recovers; read-only fails open).
        codex_bin = shutil.which("codex", path=env["PATH"])
        if not codex_bin:
            raise SystemExit("Codex CLI is required")

        def run_codex_hook_case(sandbox_mode):
            reqs = []
            seen = {}

            class Upstream(BaseHTTPRequestHandler):
                def log_message(self, *_):
                    pass

                def do_POST(self):
                    req = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
                    reqs.append(req)
                    n = len(reqs)
                    if n == 1:
                        item = {"id": "fc_1", "type": "function_call", "status": "completed", "call_id": "call_1",
                                "name": "exec_command", "arguments": json.dumps({"cmd": "cargo test"})}
                    elif n == 2 and sandbox_mode == "workspace-write":
                        fcos = [i for i in req["input"] if i.get("type") == "function_call_output"]
                        body = unwrap_output(fcos[0]["output"])
                        seen["presented"] = body
                        m = re.search(r"hypercomp show ([0-9a-f]{12,32})", body)
                        assert m, f"expected compacted output in {body!r}"
                        item = {"id": "fc_2", "type": "function_call", "status": "completed", "call_id": "call_2",
                                "name": "exec_command", "arguments": json.dumps({"cmd": f"hypercomp show {m.group(1)}"})}
                    elif n == 2 and sandbox_mode == "read-only":
                        fcos = [i for i in req["input"] if i.get("type") == "function_call_output"]
                        seen["presented"] = unwrap_output(fcos[0]["output"])
                        item = {"id": "msg_ro", "type": "message", "role": "assistant", "status": "completed",
                                "content": [{"type": "output_text", "text": "RO_OK", "annotations": []}]}
                    else:
                        fcos = [i for i in req["input"] if i.get("type") == "function_call_output"]
                        seen["recovered"] = unwrap_output(fcos[1]["output"])
                        item = {"id": "msg_ww", "type": "message", "role": "assistant", "status": "completed",
                                "content": [{"type": "output_text", "text": "WW_OK", "annotations": []}]}
                    self.send_response(200)
                    self.send_header("Content-Type", "text/event-stream")
                    self.end_headers()
                    for ev in sse_events(f"resp_{n}", item):
                        self.wfile.write(ev)
                        self.wfile.flush()

            with serve(Upstream) as port:
                cenv = {**env, "HC_SMOKE_KEY": "tok"}
                res = subprocess.run([
                    codex_bin, "exec", "--ephemeral", "--skip-git-repo-check",
                    "--dangerously-bypass-hook-trust",
                    "--sandbox", sandbox_mode, "--json", "--color", "never", "-m", MODEL,
                    "-c", 'model_provider="hc_hooks"',
                    "-c", 'model_providers.hc_hooks.name="HC hooks smoke"',
                    "-c", f'model_providers.hc_hooks.base_url="http://127.0.0.1:{port}/v1"',
                    "-c", 'model_providers.hc_hooks.env_key="HC_SMOKE_KEY"',
                    "-c", 'model_providers.hc_hooks.wire_api="responses"',
                    "-c", "model_providers.hc_hooks.requires_openai_auth=false",
                    "-c", "model_providers.hc_hooks.supports_websockets=false",
                    "Run cargo test.",
                ], cwd=work, env=cenv, stdin=subprocess.DEVNULL, capture_output=True, text=True, timeout=30)
                assert res.returncode == 0, (sandbox_mode, res.stdout, res.stderr)
            return seen

        ww = run_codex_hook_case("workspace-write")
        assert len(ww["presented"]) < len(ORIGINAL) and "warning: hooks_smoke_sentinel" in ww["presented"]
        assert ww["recovered"] == ORIGINAL, "Codex PreToolUse hook recovery mismatch"

        ro = run_codex_hook_case("read-only")
        assert ro["presented"] == ORIGINAL, "Expected read-only sandbox to fail open to literal output"

        # 4. Claude tool recovery and the native compact lifecycle.
        claude_post = json.dumps({
            "hook_event_name": "PostToolUse",
            "tool_name": "Bash",
            "tool_use_id": "toolu_cl_1",
            "session_id": "claude_smoke_1",
            "cwd": str(work),
            "tool_input": {"command": "cargo test"},
            "tool_response": {"stdout": ORIGINAL, "stderr": "", "exitCode": 0, "interrupted": False},
        })
        cl = subprocess.run(hooks_cmd("handle", "claude", "--mode", "compact"),
                            input=claude_post, cwd=work, env=env, check=True, capture_output=True, text=True)
        cl_ref = re.search(r"hypercomp show ([0-9a-f]{12,32})", cl.stdout).group(1)
        cl_shown = subprocess.run(hooks_cmd("show", cl_ref), cwd=work, env=env, check=True, capture_output=True, text=True)
        assert cl_shown.stdout == ORIGINAL

        grep_text = "".join(f"internal/very/long/path/mod_{i//10}.go:{i+1}:func item_{i}() {{}}\n" for i in range(150))
        cl_grep = subprocess.run(hooks_cmd("handle", "claude", "--mode", "compact"),
                                 input=json.dumps({
                                     "hook_event_name": "PostToolUse",
                                     "tool_name": "Grep",
                                     "tool_use_id": "toolu_cl_grep",
                                     "session_id": "claude_smoke_1",
                                     "cwd": str(work),
                                     "tool_response": grep_text,
                                 }),
                                 cwd=work, env=env, check=True, capture_output=True, text=True)
        assert "grouped 150 grep hits" in cl_grep.stdout, cl_grep.stdout

        def claude_event(event, session_id="claude_smoke_1", **fields):
            payload = {"hook_event_name": event, "session_id": session_id, "cwd": str(work), **fields}
            return subprocess.run(hooks_cmd("handle", "claude", "--mode", "compact"),
                                  input=json.dumps(payload), cwd=work, env=env, check=True,
                                  capture_output=True, text=True).stdout

        claude_event("PostToolUseFailure", tool_name="Bash", error="Exit code 7\nprivate failure output")
        for trigger in ("manual", "auto"):
            guidance = claude_event("PreCompact", trigger=trigger)
            assert "the user's instructions" in guidance and cl_ref not in guidance
            assert json.loads(claude_event("PostCompact", trigger=trigger)) == {}
            resume = json.loads(claude_event("SessionStart", source="compact"))["hookSpecificOutput"]["additionalContext"]
            assert cl_ref in resume and "exit=7" in resume and "private failure output" not in resume
        assert cl_ref not in claude_event("SessionStart", source="resume")
        assert json.loads(claude_event("SessionStart", "other-claude-session", source="compact")) == {}

        cl_stats = subprocess.run(hooks_cmd("stats", "--agent", "claude"),
                                  cwd=work, env=env, check=True, capture_output=True, text=True)
        counts = json.loads(cl_stats.stdout)
        assert counts["sessions"] == 1 and counts["stats"]["changed_bash_events"] == 2, counts

        fixtures = make_fixtures()
        suite = fixtures["pytest"]
        tool_input = {"command": "pytest -v"}
        tool_response = {"stdout": suite, "stderr": "", "exitCode": 0, "interrupted": False}
        first, duplicate, replay = [
            extract_claude_output(claude_event("PostToolUse", tool_name="Bash", tool_use_id=call,
                                              tool_input=tool_input, tool_response=tool_response), suite)
            for call in ("suite-first", "suite-repeat", "suite-repeat")
        ]
        assert "passing identifiers" in first
        assert "identical to an earlier passing test result" in duplicate and len(duplicate) < len(first)
        assert replay == duplicate
        original_json = fixtures["mcp-json"]
        columns = extract_claude_output(claude_event("PostToolUse", tool_name="mcp__fixture__list",
                                                    tool_use_id="mcp-records",
                                                    tool_response=[{"type": "text", "text": original_json}]), original_json)
        assert "JSON records" in columns
        for view, original in ((first, suite), (duplicate, suite), (columns, original_json)):
            ref = re.search(r"hypercomp show ([0-9a-f]{12,32})", view).group(1)
            recovered = subprocess.run(hooks_cmd("show", ref), cwd=work, env=env, check=True, capture_output=True)
            assert recovered.stdout == original.encode()

        # 5. Uninstall preserves existing user hooks.
        subprocess.run(hooks_cmd("uninstall", "all", "--scope", "user"),
                       cwd=work, env=env, check=True, capture_output=True, text=True)
        assert "echo keep-claude" in (home / ".claude" / "settings.json").read_text()
        assert "hypercomp" not in (home / ".claude" / "settings.json").read_text()
        assert "echo keep-codex" in (home / ".codex" / "hooks.json").read_text()
        assert "hypercomp" not in (home / ".codex" / "hooks.json").read_text()

    print("PASS: installation, AGY fixture events, Codex wrapper, Claude compact lifecycle, and exact recovery")


if __name__ == "__main__":
    main()

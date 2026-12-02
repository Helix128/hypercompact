#!/usr/bin/env python3
"""Run Claude Code against a local fake Messages API; no provider calls or credentials."""
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from threading import Thread

MODEL = "claude-sonnet-4-6"
LINE = "    Blocking waiting for file lock on build directory\n"
ORIGINAL = LINE * 100 + "warning: fixture diagnostic\n"


def stream(item, stop):
    message = {"id": "msg_fixture", "type": "message", "role": "assistant", "content": [],
               "model": MODEL, "stop_reason": None, "stop_sequence": None,
               "usage": {"input_tokens": 100, "output_tokens": 1}}
    events = [("message_start", {"message": message}),
              ("content_block_start", {"index": 0, "content_block": item})]
    if item["type"] == "tool_use":
        events.append(("content_block_delta", {"index": 0, "delta": {"type": "input_json_delta", "partial_json": json.dumps(item.pop("_input"))}}))
    else:
        events.append(("content_block_delta", {"index": 0, "delta": {"type": "text_delta", "text": "HC_CLAUDE_OK"}}))
    events.extend([("content_block_stop", {"index": 0}),
                   ("message_delta", {"delta": {"stop_reason": stop, "stop_sequence": None}, "usage": {"output_tokens": 10}}),
                   ("message_stop", {})])
    for name, data in events:
        yield f"event: {name}\ndata: {json.dumps({'type': name, **data})}\n\n".encode()


def main():
    if len(sys.argv) != 2:
        raise SystemExit("usage: claude_code_smoke.py /path/to/hypercomp-or-hc-claude")
    executable = str(Path(sys.argv[1]).resolve(strict=True))
    launch = "claude" if Path(executable).name == "hypercomp" else "run"
    if not shutil.which("claude"):
        raise SystemExit("Claude Code is required")
    requests, errors, outputs = [], [], {}
    mode = "native"

    def result(request, tool_id):
        blocks = [b for m in request.get("messages", []) for b in (m.get("content") if isinstance(m.get("content"), list) else []) if isinstance(b, dict) and b.get("tool_use_id") == tool_id]
        if len(blocks) != 1 or blocks[0].get("is_error"):
            raise AssertionError("missing or failed tool result")
        return blocks[0]["content"].split("\n\n<system-reminder>", 1)[0]
    with tempfile.TemporaryDirectory(prefix="hc-claude-smoke-") as temp:
        root = Path(temp)
        for part in ("home", "config", "work", "bin"):
            (root / part).mkdir()
        cargo = root / "bin" / "cargo"
        # A heredoc avoids shell-dependent interpretation of the fixture text.
        cargo.write_text("#!/bin/sh\n[ \"$1\" = test ] || exit 1\ncat <<'HC_FIXTURE'\n" + ORIGINAL + "HC_FIXTURE\n")
        cargo.chmod(0o700)
        class Fixture(BaseHTTPRequestHandler):
            def log_message(self, *_):
                pass
            def do_POST(self):
                try:
                    if not self.path.startswith("/v1/messages"):
                        raise AssertionError("unexpected path " + self.path)
                    size = int(self.headers.get("Content-Length", "0"))
                    if not 0 < size <= 4 * 1024 * 1024:
                        raise AssertionError("invalid body size")
                    request = json.loads(self.rfile.read(size))
                    if request.get("model") != MODEL or not request.get("stream"):
                        raise AssertionError("unexpected model or non-stream request")
                    requests.append(request)
                    n = len(requests)
                    if n == 1:
                        command = str(cargo) + " test"
                    elif n == 2:
                        outputs[mode] = result(request, "toolu_fixture_1")
                        if mode == "compact":
                            match = re.search(r"hc-claude show ([0-9a-f]{32})", outputs[mode])
                            if not match or "warning: fixture diagnostic" not in outputs[mode]:
                                raise AssertionError("folded tool result or diagnostic missing")
                            command = "hc-claude show " + match.group(1)
                        else:
                            command = None
                    elif n == 3 and mode == "compact":
                        outputs["recovered"] = result(request, "toolu_fixture_2")
                        command = None
                    else:
                        raise AssertionError("unexpected extra request")
                    item = ({"type": "tool_use", "id": f"toolu_fixture_{n}", "name": "Bash", "input": {}, "_input": {"command": command}}
                            if command else {"type": "text", "text": ""})
                    self.send_response(200)
                    self.send_header("Content-Type", "text/event-stream")
                    self.end_headers()
                    for event in stream(item, "tool_use" if command else "end_turn"):
                        self.wfile.write(event)
                        self.wfile.flush()
                except Exception as exc:
                    errors.append(repr(exc))
                    self.send_error(500)
        with ThreadingHTTPServer(("127.0.0.1", 0), Fixture) as server:
            worker = Thread(target=server.serve_forever, daemon=True)
            worker.start()
            env = {k: os.environ[k] for k in ("PATH", "LANG", "LC_ALL", "TERM") if k in os.environ}
            env.update(HOME=str(root / "home"), CLAUDE_CONFIG_DIR=str(root / "config"),
                       ANTHROPIC_BASE_URL=f"http://127.0.0.1:{server.server_port}",
                       ANTHROPIC_API_KEY="fixture-only", ANTHROPIC_AUTH_TOKEN="fixture-only",
                       DISABLE_TELEMETRY="1", DISABLE_ERROR_REPORTING="1", DISABLE_NON_ESSENTIAL_MODEL_CALLS="1",
                       CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC="1",
                       PATH=str(Path(executable).parent) + os.pathsep + env.get("PATH", ""))
            # Apply proxy settings to every child; only the fixture is exempt.
            env.update(HTTP_PROXY="http://127.0.0.1:1", HTTPS_PROXY="http://127.0.0.1:1",
                       ALL_PROXY="http://127.0.0.1:1", NO_PROXY="127.0.0.1,localhost",
                       http_proxy="http://127.0.0.1:1", https_proxy="http://127.0.0.1:1",
                       all_proxy="http://127.0.0.1:1", no_proxy="127.0.0.1,localhost")
            try:
                for mode in ("native", "observe", "compact"):
                    requests.clear()
                    args = ["--print", "Execute fixture commands.", "--allowedTools", "Bash", "--strict-mcp-config"]
                    command = ([shutil.which("claude"), "--model", MODEL] if mode == "native" else
                               [executable, launch, "--mode", mode, "--model", MODEL, "--"]) + args
                    try:
                        run = subprocess.run(command, cwd=root / "work", env=env, stdin=subprocess.DEVNULL,
                                             capture_output=True, text=True, timeout=30, check=False)
                    except subprocess.TimeoutExpired as exc:
                        raise RuntimeError(f"{mode} timed out; requests={len(requests)}, fixture_errors={errors}") from exc
                    assert not errors, errors
                    assert run.returncode == 0, (mode, run.stdout, run.stderr)
                    assert len(requests) == (3 if mode == "compact" else 2), (mode, len(requests), run.stdout, run.stderr)
                    assert "HC_CLAUDE_OK" in run.stdout, run.stdout
            finally:
                server.shutdown()
                worker.join()
        assert outputs["native"] == outputs["observe"], "observation changed the native tool output"
        assert outputs["native"] == outputs["recovered"], "recovery differs from native tool output"
        assert "hc-claude show " in outputs["compact"] and len(outputs["compact"]) < len(outputs["native"])
        print(f"PASS: seven loopback calls. Bash result bytes seen by Claude Code: "
              f"native={len(outputs['native'].encode())}, observe={len(outputs['observe'].encode())}, "
              f"compact={len(outputs['compact'].encode())}, recovered={len(outputs['recovered'].encode())}.")

if __name__ == "__main__":
    main()

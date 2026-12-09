#!/usr/bin/env python3
"""Integration tests for hypercomp and hypercomp codex against real Codex CLI and a loopback Responses API."""

from contextlib import contextmanager
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import re
import shutil
import signal
import subprocess
import sys
import tempfile
from threading import Event, Thread

LINE = "    Blocking waiting for file lock on build directory\n"
ORIGINAL = LINE * 150 + "warning: codex_sentinel_1\n"
MODEL = "gpt-5.4"
UPSTREAM_KEY = "fixture-upstream-key"


def sse_events(response_id, item):
    response = {
        "id": response_id,
        "object": "response",
        "model": MODEL,
        "status": "completed",
        "output": [item],
        "usage": {
            "input_tokens": 200,
            "input_tokens_details": {"cached_tokens": 50},
            "output_tokens": 20,
            "output_tokens_details": {"reasoning_tokens": 4},
            "total_tokens": 220,
        },
    }
    events = [
        ("response.created", {"response": {**response, "status": "in_progress", "output": []}}),
        ("response.output_item.added", {"output_index": 0, "item": item}),
        ("response.output_item.done", {"output_index": 0, "item": item}),
        ("response.completed", {"response": response}),
    ]
    for seq, (ev, data) in enumerate(events):
        payload = json.dumps({"type": ev, "sequence_number": seq, **data})
        yield f"event: {ev}\ndata: {payload}\n\n".encode()


@contextmanager
def serve(handler):
    with ThreadingHTTPServer(("127.0.0.1", 0), handler) as server:
        worker = Thread(target=server.serve_forever, daemon=True)
        worker.start()
        try:
            yield server.server_port
        finally:
            server.shutdown()
            worker.join()


def extract_session_id(stderr):
    m = re.search(r"^HC_CODEX_SESSION=([0-9a-f]{32})$", stderr, re.MULTILINE)
    assert m, f"missing HC_CODEX_SESSION in stderr:\n{stderr}"
    return m.group(1)


def unwrap_output(text):
    marker = "Output:\n"
    idx = text.find(marker)
    assert idx >= 0, f"missing Output: header in {text!r}"
    return text[: idx + len(marker)], text[idx + len(marker) :]


def main():
    if len(sys.argv) != 2:
        raise SystemExit("usage: codex_proxy_smoke.py /path/to/hypercomp-or-hypercomp")
    exe = str(Path(sys.argv[1]).resolve(strict=True))
    is_hypercomp = Path(exe).name == "hypercomp"
    if not shutil.which("codex"):
        raise SystemExit("Codex CLI is required")

    def base_cmd(profile=None, mode=None, session=None, upstream=None, extra_codex=()):
        cmd = [exe, "codex"] if is_hypercomp else [exe, "run", "codex"]
        if profile:
            cmd += ["--profile", profile]
        if mode:
            cmd += ["--mode", mode]
        if session:
            cmd += ["--session", session]
        if upstream:
            cmd += ["--upstream", upstream]
        cmd += ["--", *extra_codex]
        return cmd

    def util_cmd(subcmd, *args):
        return ([exe, "codex", subcmd] if is_hypercomp else [exe, subcmd]) + list(args)

    with tempfile.TemporaryDirectory(prefix="hc-codex-proxy-smoke-") as tmp:
        root = Path(tmp)
        for part in ("home", "work", "bin"):
            (root / part).mkdir()
        (root / "state").mkdir(mode=0o700)
        cargo = root / "bin" / "cargo"
        cargo.write_text("#!/bin/sh\n[ \"$1\" = test ] || exit 1\ncat <<'HC_EOF'\n" + ORIGINAL + "HC_EOF\n")
        cargo.chmod(0o700)

        base_env = {k: os.environ[k] for k in ("PATH", "LANG", "LC_ALL", "TERM") if k in os.environ}
        base_env.update(
            HOME=str(root / "home"),
            CODEX_HOME=str(root / "home"),
            HC_CODEX_STATE_DIR=str(root / "state"),
            PATH=str(root / "bin") + os.pathsep + str(Path(exe).parent) + os.pathsep + base_env.get("PATH", ""),
        )
        base_env.pop("OPENAI_API_KEY", None)

        # 1. Native profile passthrough (no API key required) + reject --mode without --profile api.
        nat = subprocess.run(base_cmd(extra_codex=("--version",)), cwd=root / "work", env=base_env,
                             capture_output=True, text=True, timeout=15, check=False)
        assert nat.returncode == 0 and "codex-cli" in nat.stdout, (nat.returncode, nat.stdout, nat.stderr)
        bad_mode = subprocess.run(base_cmd(mode="compact", extra_codex=("--version",)), cwd=root / "work", env=base_env,
                                  capture_output=True, text=True, timeout=15, check=False)
        assert bad_mode.returncode != 0, "expected native + --mode compact to fail"

        api_env = {**base_env, "OPENAI_API_KEY": UPSTREAM_KEY}
        codex_exec = (
            "exec", "--ephemeral", "--skip-git-repo-check", "--ignore-user-config",
            "--sandbox", "read-only", "--json", "--color", "never", "-m", MODEL,
            "-c", "model_providers.hc_proxy.request_max_retries=0",
            "-c", "model_providers.hc_proxy.stream_max_retries=0",
            "Run the fixture tool.",
        )

        # 2. Observe mode: 2 tool round-trips, zero modifications, secret not leaked to child.
        obs_reqs = []

        class ObserveUpstream(BaseHTTPRequestHandler):
            def log_message(self, *_):
                pass

            def do_POST(self):
                assert self.path == "/v1/responses", self.path
                assert self.headers.get("Authorization") == f"Bearer {UPSTREAM_KEY}"
                body = self.rfile.read(int(self.headers["Content-Length"]))
                req = json.loads(body)
                obs_reqs.append(req)
                n = len(obs_reqs)
                if n == 1:
                    item = {"id": "fc_obs_1", "type": "function_call", "status": "completed", "call_id": "call_obs_1",
                            "name": "exec_command", "arguments": json.dumps({"cmd": f"{cargo} test"})}
                elif n == 2:
                    item = {"id": "fc_obs_2", "type": "function_call", "status": "completed", "call_id": "call_obs_2",
                            "name": "exec_command", "arguments": json.dumps({"cmd": "env"})}
                else:
                    item = {"id": "msg_obs", "type": "message", "role": "assistant", "status": "completed",
                            "content": [{"type": "output_text", "text": "OBS_OK", "annotations": []}]}
                self.send_response(200)
                self.send_header("Content-Type", "text/event-stream")
                self.end_headers()
                for ev in sse_events(f"resp_obs_{n}", item):
                    self.wfile.write(ev)
                    self.wfile.flush()

        with serve(ObserveUpstream) as port:
            run = subprocess.run(base_cmd(profile="api", mode="observe", upstream=f"http://127.0.0.1:{port}/v1", extra_codex=codex_exec),
                                 cwd=root / "work", env=api_env, stdin=subprocess.DEVNULL, capture_output=True, text=True, timeout=30)
            assert run.returncode == 0, (run.stdout, run.stderr)
            assert len(obs_reqs) == 3, len(obs_reqs)
            fcos = [i for i in obs_reqs[2]["input"] if i.get("type") == "function_call_output"]
            assert len(fcos) == 2
            _, raw_body = unwrap_output(fcos[0]["output"])
            assert raw_body == ORIGINAL
            assert UPSTREAM_KEY not in fcos[1]["output"], "upstream API key leaked into exec_command env"
            obs_sid = extract_session_id(run.stderr)
            st = subprocess.run(util_cmd("stats", "--session", obs_sid), cwd=root / "work", env=base_env,
                                capture_output=True, text=True, check=True)
            obs_stats = json.loads(st.stdout)
            assert obs_stats["api_attempts"] == 3 and obs_stats.get("projected_tool_outputs", 0) == 0, obs_stats

        # 3. Compact mode: 2 tool round-trips, recovery byte-for-byte, replay stability.
        cmp_reqs = []
        seen_views = {}

        class CompactUpstream(BaseHTTPRequestHandler):
            def log_message(self, *_):
                pass

            def do_POST(self):
                body = self.rfile.read(int(self.headers["Content-Length"]))
                req = json.loads(body)
                cmp_reqs.append(req)
                n = len(cmp_reqs)
                if n == 1:
                    item = {"id": "fc_cmp_1", "type": "function_call", "status": "completed", "call_id": "call_cmp_1",
                            "name": "exec_command", "arguments": json.dumps({"cmd": f"{cargo} test"})}
                elif n == 2:
                    fcos = [i for i in req["input"] if i.get("type") == "function_call_output"]
                    assert len(fcos) == 1
                    seen_views[1] = fcos[0]["output"]
                    m = re.search(r"hypercomp codex show ([0-9a-f]{12,32})", seen_views[1])
                    assert m, f"expected recovery marker in {seen_views[1]!r}"
                    assert "warning: codex_sentinel_1" in seen_views[1]
                    assert "Process exited with code 0" in seen_views[1]
                    assert len(seen_views[1]) < len(ORIGINAL)
                    item = {"id": "fc_cmp_2", "type": "function_call", "status": "completed", "call_id": "call_cmp_2",
                            "name": "exec_command", "arguments": json.dumps({"cmd": f"hypercomp codex show {m.group(1)}"})}
                else:
                    fcos = [i for i in req["input"] if i.get("type") == "function_call_output"]
                    assert len(fcos) == 2
                    assert fcos[0]["output"] == seen_views[1], "replay of call_cmp_1 changed!"
                    _, recovered_body = unwrap_output(fcos[1]["output"])
                    assert recovered_body == ORIGINAL, "byte-for-byte recovery mismatch"
                    item = {"id": "msg_cmp", "type": "message", "role": "assistant", "status": "completed",
                            "content": [{"type": "output_text", "text": "CMP_OK", "annotations": []}]}
                self.send_response(200)
                self.send_header("Content-Type", "text/event-stream")
                self.end_headers()
                for ev in sse_events(f"resp_cmp_{n}", item):
                    self.wfile.write(ev)
                    self.wfile.flush()

        with serve(CompactUpstream) as port:
            run = subprocess.run(base_cmd(profile="api", mode="compact", upstream=f"http://127.0.0.1:{port}/v1", extra_codex=codex_exec),
                                 cwd=root / "work", env=api_env, stdin=subprocess.DEVNULL, capture_output=True, text=True, timeout=30)
            assert run.returncode == 0, (run.stdout, run.stderr)
            assert len(cmp_reqs) == 3, len(cmp_reqs)
            cmp_sid = extract_session_id(run.stderr)
            ref_id = re.search(r"hypercomp codex show ([0-9a-f]{12,32})", seen_views[1]).group(1)

            # Verify --lines range recovery.
            lines_res = subprocess.run(util_cmd("show", ref_id, "--lines", "1:3", "--session", cmp_sid),
                                       cwd=root / "work", env=base_env, capture_output=True, text=True, check=True)
            assert lines_res.stdout == LINE * 3, repr(lines_res.stdout)

            evidence = subprocess.run(util_cmd("around", ref_id, "codex_sentinel_1",
                                               "--context", "1", "--session", cmp_sid),
                                      cwd=root / "work", env=base_env, capture_output=True, text=True, check=True)
            assert json.loads(evidence.stdout) == {"matches": [{
                "line": 151, "first": 150, "last": 151, "text": LINE + "warning: codex_sentinel_1\n",
            }]}

            st = subprocess.run(util_cmd("stats", "--session", cmp_sid), cwd=root / "work", env=base_env,
                                capture_output=True, text=True, check=True)
            cmp_stats = json.loads(st.stdout)
            assert cmp_stats["projected_tool_outputs"] == 1
            assert cmp_stats["eligible_stdout_bytes"] == len(ORIGINAL)
            assert cmp_stats["presented_stdout_bytes"] < cmp_stats["eligible_stdout_bytes"]

        # 4. Upstream HTTP 429 error propagation.
        err_attempts = 0

        class ErrorUpstream(BaseHTTPRequestHandler):
            def log_message(self, *_):
                pass

            def do_POST(self):
                nonlocal err_attempts
                err_attempts += 1
                self.send_response(429)
                self.send_header("Content-Type", "application/json")
                self.end_headers()
                self.wfile.write(b'{"error":{"message":"rate limit","type":"rate_limit_error"}}')

        with serve(ErrorUpstream) as port:
            run = subprocess.run(base_cmd(profile="api", mode="compact", upstream=f"http://127.0.0.1:{port}/v1", extra_codex=codex_exec),
                                 cwd=root / "work", env=api_env, stdin=subprocess.DEVNULL, capture_output=True, text=True, timeout=30)
            assert run.returncode != 0, "expected non-zero exit on upstream 429"
            assert err_attempts == 1, f"expected 1 upstream attempt, got {err_attempts}"

        # 5. Cancellation (SIGINT) during streaming SSE.
        started = Event()
        disconnected = Event()

        class SlowUpstream(BaseHTTPRequestHandler):
            def log_message(self, *_):
                pass

            def do_POST(self):
                self.send_response(200)
                self.send_header("Content-Type", "text/event-stream")
                self.end_headers()
                ev = json.dumps({"type": "response.created", "sequence_number": 0,
                                 "response": {"id": "resp_slow", "status": "in_progress", "output": []}})
                self.wfile.write(f"event: response.created\ndata: {ev}\n\n".encode())
                self.wfile.flush()
                started.set()
                try:
                    for _ in range(50):
                        if disconnected.wait(0.1):
                            break
                        self.wfile.write(b": keepalive\n\n")
                        self.wfile.flush()
                except OSError:
                    disconnected.set()

        with serve(SlowUpstream) as port:
            proc = subprocess.Popen(
                base_cmd(profile="api", mode="observe", upstream=f"http://127.0.0.1:{port}/v1", extra_codex=codex_exec),
                cwd=root / "work", env=api_env, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True,
            )
            assert started.wait(10), "slow upstream never received request"
            proc.send_signal(signal.SIGINT)
            try:
                rc = proc.wait(timeout=10)
            finally:
                disconnected.set()
            assert rc != 0, f"expected non-zero exit after SIGINT, got {rc}"

        # 6. State loss on saved session fails locally with 0 upstream calls.
        (root / "state" / cmp_sid / "state.json").unlink()
        sl_calls = 0

        class FailIfCalled(BaseHTTPRequestHandler):
            def log_message(self, *_):
                pass

            def do_POST(self):
                nonlocal sl_calls
                sl_calls += 1
                self.send_error(500)

        with serve(FailIfCalled) as port:
            run = subprocess.run(base_cmd(profile="api", mode="compact", session=cmp_sid,
                                          upstream=f"http://127.0.0.1:{port}/v1", extra_codex=codex_exec),
                                 cwd=root / "work", env=api_env, stdin=subprocess.DEVNULL, capture_output=True, text=True, timeout=15)
            assert run.returncode != 0 and sl_calls == 0, (run.returncode, sl_calls)

    print("PASS: native passthrough, observe, compact, recovery (--lines & full), replay stability, HTTP 429, SIGINT cancellation, and state-loss guard")


if __name__ == "__main__":
    main()

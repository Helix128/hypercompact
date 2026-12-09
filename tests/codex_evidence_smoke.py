#!/usr/bin/env python3
"""Run the evidence MCP benchmark configuration through Codex and loopback Responses."""

import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

from codex_transport_smoke import LocalHandler, responses_events, serve
from hooks_bench import REF_RE, extract_claude_output
from long_session_eval import _parse_codex_turn, evidence_codex_options, evidence_server


def main():
    codex = shutil.which("codex")
    if not codex or len(sys.argv) != 2:
        raise SystemExit("usage: codex_evidence_smoke.py /path/to/hypercomp (Codex CLI required)")
    hooks = Path(sys.argv[1]).resolve(strict=True)
    original = ("    Blocking waiting for file lock on build directory\n" * 120
                + "warning: lease v2 must not exceed 17 ms\n")
    requests = []
    with tempfile.TemporaryDirectory(prefix="hc-evidence-smoke-") as directory:
        root = Path(directory)
        work, home = root / "work", root / "home"
        work.mkdir()
        home.mkdir()
        env = {key: os.environ[key] for key in ("PATH", "LANG", "LC_ALL", "TERM") if key in os.environ}
        env.update(HOME=str(home), CODEX_HOME=str(home), HC_SMOKE_KEY="fixture-only",
                   HC_HOOKS_STATE_DIR=str(root / "state"), PATH=str(hooks.parent) + os.pathsep + env["PATH"])
        payload = {
            "hook_event_name": "PostToolUse", "tool_name": "Bash", "tool_use_id": "fixture",
            "session_id": "evidence", "cwd": str(work), "tool_input": {"command": "cargo test"},
            "tool_response": {"stdout": original, "stderr": "", "exitCode": 0, "interrupted": False},
        }
        handled = subprocess.run([hooks, "handle", "claude", "--mode", "compact"], cwd=work, env=env,
                                 input=json.dumps(payload), text=True, capture_output=True, check=True)
        ref = REF_RE.search(extract_claude_output(handled.stdout, original)).group(1)
        server = evidence_server(work, env)

        class Fixture(LocalHandler):
            def do_POST(self):
                if self.path != "/v1/responses" or self.headers.get("Authorization") != "Bearer fixture-only":
                    self.send_error(400)
                    return
                body = self.read_body()
                if body is None:
                    return
                request = json.loads(body)
                requests.append(request)
                if len(requests) == 1:
                    item = {
                        "id": "fc_evidence", "type": "function_call", "status": "completed", "call_id": "evidence",
                        "arguments": json.dumps({"ref": ref, "query": "How long may the v2 lease run?", "related": True, "limit": 1, "context": 1}),
                    }
                    for tool in request["tools"]:
                        if tool.get("name", "").endswith("__artifact_evidence"):
                            item["name"] = tool["name"]
                            break
                        if tool.get("type") == "namespace" and any(
                            t.get("name") == "artifact_evidence" for t in tool.get("tools", [])
                        ):
                            item.update(name="artifact_evidence", namespace=tool["name"])
                            break
                    if "name" not in item:
                        self.send_error(422, "artifact_evidence was not advertised")
                        return
                else:
                    item = {
                        "id": "msg_evidence", "type": "message", "role": "assistant", "status": "completed",
                        "content": [{"type": "output_text", "text": "HC_EVIDENCE_OK", "annotations": []}],
                    }
                self.send_response(200)
                self.send_header("Content-Type", "text/event-stream")
                self.end_headers()
                for event in responses_events(f"resp_evidence_{len(requests)}", item):
                    self.wfile.write(event)
                    self.wfile.flush()

        with serve(Fixture) as port:
            cmd = [
                codex, "exec", "--ephemeral", "--skip-git-repo-check", "--ignore-user-config",
                "--sandbox", "read-only", "--json", "--color", "never", "-m", "gpt-5.4",
                "-c", 'model_provider="hc_smoke"', "-c", 'model_providers.hc_smoke.name="HC evidence smoke"',
                "-c", f'model_providers.hc_smoke.base_url="http://127.0.0.1:{port}/v1"',
                "-c", 'model_providers.hc_smoke.env_key="HC_SMOKE_KEY"',
                "-c", 'model_providers.hc_smoke.wire_api="responses"',
                "-c", "model_providers.hc_smoke.requires_openai_auth=false",
                "-c", "model_providers.hc_smoke.supports_websockets=false",
                "-c", "model_providers.hc_smoke.request_max_retries=0",
                "-c", "model_providers.hc_smoke.stream_max_retries=0",
                *evidence_codex_options(server), "Run the fixture.",
            ]
            run = subprocess.run(cmd, cwd=work, env=env, stdin=subprocess.DEVNULL, capture_output=True,
                                 text=True, timeout=30, check=False)
        assert run.returncode == 0, (run.stdout, run.stderr, [r["tools"] for r in requests[:1]])
        assert len(requests) == 2
        returned, = [i for i in requests[1]["input"] if i.get("call_id") == "evidence"
                     and i.get("type") == "function_call_output"]
        output = returned["output"]
        if isinstance(output, str):
            output = json.loads(output)
        if isinstance(output, dict):
            output = output["content"]
        evidence, = [block["text"] for block in output if block.get("text", "").startswith("{")]
        match, = json.loads(evidence)["matches"]
        assert match == {"line": 121, "first": 120, "last": 121,
                         "text": "".join(original.splitlines(keepends=True)[-2:])}, match
        metrics = _parse_codex_turn(run.stdout)
        assert metrics["final_text"] == "HC_EVIDENCE_OK", run.stdout
        assert metrics["evidence_mcp_calls"] == 1 and metrics["command_calls"] == 0, run.stdout
    print("PASS: Codex advertised artifact_evidence, returned exact original lines 120:121, and recorded one MCP call")


if __name__ == "__main__":
    main()

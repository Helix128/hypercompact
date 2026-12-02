#!/usr/bin/env python3
"""Exercise the installed Codex CLI through a local relay and fake Responses API."""

import http.client
import json
import os
from contextlib import contextmanager
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
import secrets
import shutil
import subprocess
import tempfile
from threading import Thread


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


class LocalHandler(BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def read_body(self):
        size = int(self.headers.get("Content-Length", "0"))
        if not 0 < size <= 4 * 1024 * 1024:
            self.send_error(413)
            return None
        return self.rfile.read(size)


def responses_events(response_id, item):
    response = {
        "id": response_id,
        "object": "response",
        "status": "completed",
        "output": [item],
        "usage": {"input_tokens": 100, "output_tokens": 10, "total_tokens": 110},
    }
    events = [
        ("response.created", {"response": {**response, "status": "in_progress", "output": []}}),
        ("response.output_item.added", {"output_index": 0, "item": item}),
        ("response.output_item.done", {"output_index": 0, "item": item}),
        ("response.completed", {"response": response}),
    ]
    for sequence, (event, data) in enumerate(events):
        payload = json.dumps({"type": event, "sequence_number": sequence, **data})
        yield f"event: {event}\ndata: {payload}\n\n".encode()


def main():
    codex = shutil.which("codex")
    if not codex:
        raise SystemExit("Codex CLI is required")

    token = secrets.token_urlsafe(24)
    outbound = []
    inbound = []

    class Fixture(LocalHandler):
        def do_POST(self):
            body = self.read_body()
            if body is None:
                return
            outbound.append((self.path, body, self.headers.get("Authorization")))
            request = json.loads(body)
            assert request["stream"] is True
            assert request["model"] == "gpt-5.4"
            attempt = len(outbound)
            prior_results = [item for item in request["input"]
                             if item["type"] == "function_call_output"]
            assert len(prior_results) == attempt - 1
            for index, result in enumerate(prior_results, 1):
                assert result["call_id"] == f"call_smoke_{index}"
                assert isinstance(result["output"], str)
                assert f"HC_PROXY_TOOL_RESULT_{index}" in result["output"]

            if attempt <= 2:
                assert any(tool.get("name") == "exec_command" for tool in request["tools"])
                item = {
                    "id": f"fc_smoke_{attempt}",
                    "type": "function_call",
                    "status": "completed",
                    "call_id": f"call_smoke_{attempt}",
                    "name": "exec_command",
                    "arguments": json.dumps({"cmd": f"printf '%s\\n' HC_PROXY_TOOL_RESULT_{attempt}"}),
                }
            else:
                item = {
                    "id": "msg_smoke",
                    "type": "message",
                    "role": "assistant",
                    "status": "completed",
                    "content": [{"type": "output_text", "text": "HC_PROXY_OK", "annotations": []}],
                }
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.end_headers()
            for event in responses_events(f"resp_smoke_{len(outbound)}", item):
                self.wfile.write(event)
                self.wfile.flush()

    with tempfile.TemporaryDirectory(prefix="hc-codex-smoke-") as directory, serve(Fixture) as upstream:
        root = Path(directory)
        (root / "home").mkdir()
        (root / "work").mkdir()

        class Relay(LocalHandler):
            def do_POST(self):
                if self.path != "/v1/responses":
                    self.send_error(404)
                    return
                if self.headers.get("Authorization") != f"Bearer {token}":
                    self.send_error(401)
                    return
                body = self.read_body()
                if body is None:
                    return
                inbound.append((self.path, body))
                connection = http.client.HTTPConnection("127.0.0.1", upstream, timeout=10)
                try:
                    connection.request("POST", self.path, body, {
                        "Content-Type": self.headers["Content-Type"],
                        "Authorization": "Bearer fixture-only",
                    })
                    response = connection.getresponse()
                    self.send_response(response.status)
                    self.send_header("Content-Type", response.headers["Content-Type"])
                    self.end_headers()
                    for line in response:
                        self.wfile.write(line)
                        self.wfile.flush()
                finally:
                    connection.close()

        with serve(Relay) as port:
            env = {key: os.environ[key] for key in ("PATH", "LANG", "LC_ALL", "TERM") if key in os.environ}
            env.update(HOME=str(root / "home"), CODEX_HOME=str(root / "home"), HC_SMOKE_KEY=token)
            command = [
                codex, "exec", "--ephemeral", "--skip-git-repo-check", "--ignore-user-config",
                "--sandbox", "read-only", "--json", "--color", "never", "-m", "gpt-5.4",
                "-c", 'model_provider="hc_smoke"',
                "-c", 'model_providers.hc_smoke.name="Hypercompact smoke"',
                "-c", f'model_providers.hc_smoke.base_url="http://127.0.0.1:{port}/v1"',
                "-c", 'model_providers.hc_smoke.env_key="HC_SMOKE_KEY"',
                "-c", 'model_providers.hc_smoke.wire_api="responses"',
                "-c", "model_providers.hc_smoke.requires_openai_auth=false",
                "-c", "model_providers.hc_smoke.supports_websockets=false",
                "-c", "model_providers.hc_smoke.request_max_retries=0",
                "-c", "model_providers.hc_smoke.stream_max_retries=0",
                "Ejecuta la herramienta de la fixture y termina.",
            ]
            run = subprocess.run(command, cwd=root / "work", env=env, stdin=subprocess.DEVNULL,
                                 capture_output=True, text=True, timeout=30, check=False)

    assert run.returncode == 0, (run.stdout, run.stderr)
    assert len(inbound) == len(outbound) == 3, (len(inbound), len(outbound), run.stdout)
    assert inbound == [(path, body) for path, body, _ in outbound]
    assert all(auth == "Bearer fixture-only" for _, _, auth in outbound)
    events = [json.loads(line) for line in run.stdout.splitlines()]
    messages = [event["item"]["text"] for event in events
                if event["type"] == "item.completed" and event["item"]["type"] == "agent_message"]
    assert messages[-1] == "HC_PROXY_OK", events
    assert sum(event["type"] == "turn.completed" for event in events) == 1, events
    follow_up = json.loads(inbound[1][1])["input"]
    replay = json.loads(inbound[2][1])["input"]
    assert replay[:len(follow_up)] == follow_up
    print(f"PASS: {len(inbound)} POST /v1/responses, bytes unchanged, SSE, two tool round-trips")
    print("PASS: tool output is a string and Codex replays the prior input prefix")


if __name__ == "__main__":
    main()

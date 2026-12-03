#!/usr/bin/env python3
"""Matched comprehension trials on a local GGUF model. No API calls."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import random
import re
import socket
import subprocess
import sys
import time
import urllib.error
import urllib.request

try:
    from llama_cpp import Llama, LlamaGrammar, __version__ as LLAMA_CPP_PYTHON_VERSION
except ImportError:
    Llama = None
    LlamaGrammar = None
    LLAMA_CPP_PYTHON_VERSION = None


DEFAULT_LLAMA_SERVER = Path("/tmp/hc-router-baseline/llama-cpp/llama-b12952/llama-server")


class GrammarSpec:
    """Wrap a GBNF grammar string for either llama-cpp-python or llama-server."""

    def __init__(self, grammar_str: str):
        self.grammar_str = grammar_str
        self._compiled = None

    def for_llama_cpp(self):
        if self._compiled is None:
            self._compiled = LlamaGrammar.from_string(self.grammar_str, verbose=False)
        return self._compiled


def _find_free_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


class LlamaServerClient:
    """Loopback llama-server client matching the Llama interface used by eval scripts."""

    def __init__(
        self,
        model_path: Path,
        server_bin: Path = DEFAULT_LLAMA_SERVER,
        n_ctx: int = 4096,
        threads: int = 4,
        batch_threads: int = 8,
        seed: int = 42,
        gpu_layers: int = 99,
        disable_thinking: bool = True,
    ):
        self.model_path = Path(model_path)
        self.server_bin = Path(server_bin).resolve(strict=True)
        self.seed = seed
        self.disable_thinking = disable_thinking
        self.port = _find_free_port()
        self.base_url = f"http://127.0.0.1:{self.port}"
        self._opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))

        lib_dirs = [str(self.server_bin.parent)]
        cudart_dir = self.server_bin.parent.parent / "cudart-llama-b12952-bin-ubuntu-cuda-12.8-x64"
        if cudart_dir.is_dir():
            lib_dirs.append(str(cudart_dir))
        env = dict(os.environ)
        existing_ld = env.get("LD_LIBRARY_PATH", "")
        env["LD_LIBRARY_PATH"] = ":".join(lib_dirs + ([existing_ld] if existing_ld else []))

        ver = subprocess.run(
            [str(self.server_bin), "--version"],
            env=env,
            text=True,
            capture_output=True,
            check=True,
        )
        self.runtime_version = " | ".join(line.strip() for line in ver.stdout.splitlines() if line.strip())

        cmd = [
            str(self.server_bin),
            "-m", str(self.model_path),
            "--host", "127.0.0.1",
            "--port", str(self.port),
            "-c", str(n_ctx),
            "-t", str(threads),
            "-tb", str(batch_threads),
            "--seed", str(seed),
            "-ngl", str(gpu_layers),
        ]
        if disable_thinking:
            cmd.extend(["--reasoning-budget", "0"])

        self.proc = subprocess.Popen(
            cmd,
            env=env,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.PIPE,
            text=True,
        )
        self._wait_ready()

    def _wait_ready(self, timeout_s: float = 90.0) -> None:
        deadline = time.monotonic() + timeout_s
        while time.monotonic() < deadline:
            if self.proc.poll() is not None:
                err = self.proc.stderr.read() if self.proc.stderr else ""
                raise RuntimeError(f"llama-server exited early ({self.proc.returncode}): {err[-600:]}")
            try:
                with self._opener.open(f"{self.base_url}/health", timeout=2.0) as resp:
                    if resp.status == 200:
                        return
            except Exception:
                time.sleep(0.25)
        self.close()
        raise TimeoutError(f"llama-server did not become healthy within {timeout_s}s")

    def _post_json(self, path: str, payload: dict) -> dict:
        req = urllib.request.Request(
            f"{self.base_url}{path}",
            data=json.dumps(payload).encode("utf-8"),
            headers={"Content-Type": "application/json"},
            method="POST",
        )
        try:
            with self._opener.open(req, timeout=180.0) as resp:
                return json.loads(resp.read().decode("utf-8"))
        except urllib.error.HTTPError as exc:
            body = exc.read().decode("utf-8", errors="replace")
            raise RuntimeError(f"llama-server {path} HTTP {exc.code}: {body}") from exc

    def reset(self) -> None:
        # Each /v1/chat/completions call is stateless.
        return None

    def tokenize(self, content: bytes, add_bos: bool = False) -> list[int]:
        res = self._post_json(
            "/tokenize",
            {"content": content.decode("utf-8", errors="replace"), "add_special": add_bos},
        )
        return res.get("tokens", [])

    def create_chat_completion(
        self,
        messages: list[dict],
        temperature: float = 0,
        max_tokens: int = 32,
        grammar=None,
        response_format=None,
    ) -> dict:
        payload = {
            "messages": messages,
            "temperature": temperature,
            "max_tokens": max_tokens,
            "seed": self.seed,
        }
        if self.disable_thinking:
            payload["chat_template_kwargs"] = {"enable_thinking": False}
        if grammar is not None:
            payload["grammar"] = grammar.grammar_str if isinstance(grammar, GrammarSpec) else str(grammar)
        if response_format is not None:
            payload["response_format"] = response_format
        return self._post_json("/v1/chat/completions", payload)

    def close(self) -> None:
        if getattr(self, "proc", None) is not None and self.proc.poll() is None:
            self.proc.terminate()
            try:
                self.proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                self.proc.kill()

    def __del__(self):
        self.close()


def fixtures():
    diagnostics = "".join(
        f"src/generated/fixture.rs:{10103 + n * 2}:4: error[E0308]: expected u64, found u32\n"
        for n in range(7)
    ) + "src/generated/fixture.rs:10120:9: warning: must not exceed 17 ms\n"
    yield (
        "compiler-position", "auto", diagnostics,
        "What is the absolute line number of the warning about 17 ms? Output only the integer.",
        "10120", {"literal", "codec/v1/diagnostics-columnar"},
    )


def multiformat_jobs():
    """Equivalent ES/EN prose, table, JSON, and compact notation comprehension."""
    items = [
        (
            "prose-en",
            "The test suite ran 248 tests successfully and 2 tests failed. The lease reaper must not exceed 17 ms.",
            "What is the maximum lease reaper limit in ms? Output only the integer.",
            "17",
        ),
        (
            "prose-es",
            "La suite de pruebas ejecutó 248 pruebas correctamente y 2 pruebas fallaron. El recolector de leases no debe superar 17 ms.",
            "¿Cuál es el límite máximo del recolector de leases en ms? Responde solo con el número entero.",
            "17",
        ),
        (
            "table-en",
            "| Service | Status | Latency_ms | Errors |\n|---|---|---|---|\n| auth | ok | 12 | 0 |\n| billing | warn | 17 | 1 |",
            "What is the Latency_ms of billing? Output only the integer.",
            "17",
        ),
        (
            "table-es",
            "| Servicio | Estado | Latencia_ms | Errores |\n|---|---|---|---|\n| auth | ok | 12 | 0 |\n| cobros | alerta | 17 | 1 |",
            "¿Cuál es la Latencia_ms de cobros? Responde solo con el número entero.",
            "17",
        ),
        (
            "json-en",
            '{"suite":"auth","passed":248,"failed":2,"lease_limit_ms":17}',
            "What is the value of lease_limit_ms? Output only the integer.",
            "17",
        ),
        (
            "compact-notation",
            "suite=auth ok=248 fail=2 lease_max=17ms",
            "What is the value of fail? Output only the integer.",
            "2",
        ),
    ]
    return [
        (case, text, question, expected, {"kind": case, "text": text})
        for case, text, question, expected in items
    ]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("model", type=Path, help="local GGUF file")
    parser.add_argument("--backend", choices=("llama-cpp-python", "llama-server"), default="llama-cpp-python")
    parser.add_argument("--server-bin", type=Path, default=DEFAULT_LLAMA_SERVER)
    parser.add_argument("--gpu-layers", type=int, default=99)
    parser.add_argument("--gguf-repo", default=None, help="Optional GGUF repo metadata for reports")
    parser.add_argument("--threads", type=int, default=4)
    parser.add_argument("--batch-threads", type=int, default=8)
    parser.add_argument("--chat-format", default="chatml")
    workload = parser.add_mutually_exclusive_group()
    workload.add_argument("--multiformat", action="store_true", help="Evaluate ES/EN prose, table, JSON, and compact formats")
    args = parser.parse_args()
    model_path = args.model.resolve(strict=True)
    with model_path.open("rb") as handle:
        digest = hashlib.file_digest(handle, "sha256").hexdigest()

    if args.backend == "llama-server":
        model = LlamaServerClient(
            model_path=model_path,
            server_bin=args.server_bin,
            n_ctx=4096,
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
        model = Llama(model_path=str(model_path), n_ctx=4096, n_threads=args.threads,
                      n_threads_batch=args.batch_threads,
                      seed=42, chat_format=args.chat_format, verbose=False)
        runtime_version = LLAMA_CPP_PYTHON_VERSION

    try:
        if args.multiformat:
            jobs = multiformat_jobs()
        else:
            cases = list(fixtures())
            process = subprocess.run(
                ["go", "run", "./tests/routerprobe"], text=True, capture_output=True, check=True,
                cwd=Path(__file__).resolve().parents[1],
                input=json.dumps([{"kind": kind, "original": original} for _, kind, original, *_ in cases]),
            )
            jobs = []
            for (case, _, original, question, expected, arms), candidates in zip(cases, json.loads(process.stdout), strict=True):
                actual = {v["kind"] for v in candidates if v["kind"] in arms}
                if actual != arms:
                    raise ValueError(f"{case}: expected {arms}, generated {actual}")
                jobs.extend((case, original, question, expected, v) for v in candidates if v["kind"] in arms)
        random.Random(42).shuffle(jobs)
        rows = []
        for case, original, question, expected, view in jobs:
            dictionary = view.get("dictionary")
            data = f"{dictionary}\n\n{view['text']}" if dictionary else view["text"]
            model.reset()
            start = time.perf_counter()
            instructions = "Read the artifact and answer the question."
            messages = [{"role": "user", "content": f"{instructions}\n\n{data}\n\n{question}"}]
            completion = model.create_chat_completion(messages, temperature=0, max_tokens=32)
            observed = completion["choices"][0]["message"]["content"].strip()
            usage = completion["usage"].copy()
            rows.append({
                "case": case, "kind": view["kind"], "expected": expected, "observed": observed,
                "passed": observed == expected, "seconds": round(time.perf_counter() - start, 3),
                "recovery_calls": 0,
                "recovered_artifact_tokens": 0,
                **usage,
            })
            print(f"{case} {view['kind']}: {'pass' if observed == expected else 'fail'}",
                  file=sys.stderr, flush=True)
    finally:
        if hasattr(model, "close"):
            model.close()
    summary = {}
    for row in rows:
        arm = summary.setdefault(row["kind"], {
            "trials": 0, "passes": 0, "total_tokens": 0, "recovery_calls": 0, "recovered_artifact_tokens": 0,
            "passes_after_recovery": 0,
        })
        arm["trials"] += 1
        arm["passes"] += row["passed"]
        arm["total_tokens"] += row["total_tokens"]
        arm["recovery_calls"] += row["recovery_calls"]
        arm["recovered_artifact_tokens"] += row["recovered_artifact_tokens"]
        arm["passes_after_recovery"] += bool(row["recovery_calls"]) and row["passed"]
    for arm in summary.values():
        arm["passes_per_1000_tokens"] = round(1000 * arm["passes"] / arm["total_tokens"], 4)
    print(json.dumps({
        "model": model_path.name,
        "gguf_repo": args.gguf_repo,
        "gguf_filename": model_path.name,
        "sha256": digest,
        "backend": args.backend,
        "runtime_version": runtime_version,
        "thinking_disabled": args.backend == "llama-server",
        "threads": args.threads,
        "batch_threads": args.batch_threads,
        "chat_format": args.chat_format,
        "temperature": 0,
        "seed": 42,
        "rows": rows,
        "summary": summary,
    }, indent=2))


if __name__ == "__main__":
    main()

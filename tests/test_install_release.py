import functools
import hashlib
import http.server
import io
import json
import os
import platform
import shutil
import subprocess
import tarfile
import tempfile
import threading
import unittest
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parent.parent
SCRIPT_PATH = REPO_ROOT / "scripts" / "install-release.sh"


def expected_os_arch() -> tuple[str, str]:
    sys_name = platform.system()
    if sys_name == "Linux":
        os_name = "linux"
    elif sys_name == "Darwin":
        os_name = "darwin"
    else:
        raise unittest.SkipTest(f"Unsupported OS for installer test: {sys_name}")

    machine = platform.machine().lower()
    if machine in ("x86_64", "amd64"):
        arch = "amd64"
    elif machine in ("aarch64", "arm64"):
        arch = "arm64"
    else:
        raise unittest.SkipTest(f"Unsupported arch for installer test: {machine}")

    return os_name, arch


class QuietHandler(http.server.SimpleHTTPRequestHandler):
    def log_message(self, format, *args):
        pass


def make_tarball(dest_path: Path, binaries: dict[str, bytes]) -> str:
    with tarfile.open(dest_path, "w:gz") as tf:
        for name, data in binaries.items():
            info = tarfile.TarInfo(name=name)
            info.size = len(data)
            info.mode = 0o644
            tf.addfile(info, io.BytesIO(data))
    return hashlib.sha256(dest_path.read_bytes()).hexdigest()


class InstallReleaseTests(unittest.TestCase):
    def test_syntax_and_executable(self):
        self.assertTrue(SCRIPT_PATH.is_file(), f"Missing {SCRIPT_PATH}")
        self.assertTrue(os.access(SCRIPT_PATH, os.X_OK), "install-release.sh must be executable")
        res = subprocess.run(
            ["sh", "-n", str(SCRIPT_PATH)],
            capture_output=True,
            text=True,
        )
        self.assertEqual(res.returncode, 0, res.stderr)

    def test_dry_run_default_and_custom_env(self):
        os_name, arch = expected_os_arch()
        archive = f"hypercompact_{os_name}_{arch}.tar.gz"

        res = subprocess.run(
            [str(SCRIPT_PATH), "--dry-run"],
            capture_output=True,
            text=True,
            env={
                "PATH": os.environ.get("PATH", "/usr/bin:/bin"),
                "HOME": "/tmp/hc-test-home",
            },
        )
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertIn(f"OS: {os_name}", res.stdout)
        self.assertIn(f"Arch: {arch}", res.stdout)
        self.assertIn(
            f"https://github.com/Helix128/hypercompact/releases/latest/download/{archive}",
            res.stdout,
        )
        self.assertIn("Install dir: /tmp/hc-test-home/.local/bin", res.stdout)

        custom = subprocess.run(
            [str(SCRIPT_PATH), "--dry-run"],
            capture_output=True,
            text=True,
            env={
                "PATH": os.environ.get("PATH", "/usr/bin:/bin"),
                "HOME": "/tmp/hc-test-home",
                "HYPERCOMPACT_VERSION": "v0.2.0",
                "HYPERCOMPACT_INSTALL_DIR": "/tmp/custom-bin",
                "HYPERCOMPACT_BASE_URL": "https://example.com/releases/",
            },
        )
        self.assertEqual(custom.returncode, 0, custom.stderr)
        self.assertIn(
            f"https://example.com/releases/download/v0.2.0/{archive}",
            custom.stdout,
        )
        self.assertIn("Install dir: /tmp/custom-bin", custom.stdout)

    def _run_with_server(
        self, binaries: dict[str, bytes], tamper_checksum: bool = False, version: str = "latest"
    ):
        if not (shutil.which("curl") or shutil.which("wget")):
            self.skipTest("curl or wget required")

        os_name, arch = expected_os_arch()
        archive = f"hypercompact_{os_name}_{arch}.tar.gz"

        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = Path(tmp)
            serve_dir = tmp_path / "www"
            download_path = "latest/download" if version == "latest" else f"download/{version}"
            dl_dir = serve_dir / download_path
            dl_dir.mkdir(parents=True)
            install_dir = tmp_path / "install-bin"

            archive_path = dl_dir / archive
            digest = make_tarball(archive_path, binaries)
            if tamper_checksum:
                digest = "0" * 64
            (dl_dir / "checksums.txt").write_text(
                f"{digest}  {archive}\n",
                encoding="utf-8",
            )

            handler = functools.partial(QuietHandler, directory=str(serve_dir))
            server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), handler)
            port = server.server_address[1]
            thread = threading.Thread(target=server.serve_forever, daemon=True)
            thread.start()
            try:
                res = subprocess.run(
                    [str(SCRIPT_PATH)],
                    capture_output=True,
                    text=True,
                    env={
                        "PATH": os.environ.get("PATH", "/usr/bin:/bin"),
                        "HOME": str(tmp_path),
                        "HYPERCOMPACT_BASE_URL": f"http://127.0.0.1:{port}",
                        "HYPERCOMPACT_VERSION": version,
                        "HYPERCOMPACT_INSTALL_DIR": str(install_dir),
                    },
                )
            finally:
                server.shutdown()
                server.server_close()
                thread.join(timeout=2)

            if res.returncode == 0:
                installed_files = {
                    name: (
                        (install_dir / name).is_file(),
                        os.access(install_dir / name, os.X_OK),
                        (install_dir / name).read_bytes() if (install_dir / name).is_file() else b"",
                    )
                    for name in binaries
                }
            else:
                installed_files = {}

            return res, install_dir, install_dir.exists(), installed_files

    def test_end_to_end_install(self):
        binaries = {
            "hypercomp": b"#!/bin/sh\necho hypercomp\n",
            "hc-hooks": b"#!/bin/sh\necho hc-hooks\n",
            "hc-proxy": b"#!/bin/sh\necho hc-proxy\n",
        }
        for version in ("latest", f"nightly-{'a' * 40}"):
            with self.subTest(version=version):
                res, install_dir, _, installed_files = self._run_with_server(binaries, version=version)
                self.assertEqual(res.returncode, 0, res.stderr)
                self.assertIn(str(install_dir), res.stdout)
                for name, content in binaries.items():
                    is_file, is_exec, actual_bytes = installed_files[name]
                    self.assertTrue(is_file, f"{name} not installed")
                    self.assertTrue(is_exec, f"{name} not executable")
                    self.assertEqual(actual_bytes, content)

    def test_checksum_mismatch_aborts_before_install(self):
        binaries = {
            "hypercomp": b"bin-hypercomp",
            "hc-hooks": b"bin-hc-hooks",
            "hc-proxy": b"bin-hc-proxy",
        }
        res, _, install_dir_exists, _ = self._run_with_server(binaries, tamper_checksum=True)
        self.assertNotEqual(res.returncode, 0)
        self.assertIn("checksum mismatch", res.stderr.lower())
        self.assertFalse(install_dir_exists, "install_dir should not be created on checksum mismatch")


class HypercompUpdateTests(unittest.TestCase):
    LAUNCHER_PATH = REPO_ROOT / "hypercomp"

    @classmethod
    def setUpClass(cls):
        cls.updater = None
        if shutil.which("go"):
            staging = tempfile.TemporaryDirectory()
            cls.addClassCleanup(staging.cleanup)
            cls.updater = Path(staging.name) / "hc-hooks"
            subprocess.run(["go", "build", "-o", cls.updater, "./cmd/hc-hooks"], cwd=REPO_ROOT, check=True)
            cls.launcher = Path(staging.name) / "hypercomp"
            shutil.copy2(cls.LAUNCHER_PATH, cls.launcher)

    def require_updater(self):
        if self.updater is None:
            self.skipTest("go binary not available")

    def test_syntax_and_help(self):
        self.assertTrue(self.LAUNCHER_PATH.is_file(), f"Missing {self.LAUNCHER_PATH}")
        self.assertTrue(os.access(self.LAUNCHER_PATH, os.X_OK), "hypercomp must be executable")
        syntax = subprocess.run(["sh", "-n", str(self.LAUNCHER_PATH)], capture_output=True, text=True)
        self.assertEqual(syntax.returncode, 0, syntax.stderr)

        self.require_updater()
        help_res = subprocess.run([str(self.launcher), "update", "--help"], capture_output=True, text=True)
        self.assertEqual(help_res.returncode, 0, help_res.stderr)
        self.assertIn("hypercomp update", help_res.stdout)

    def test_update_dry_run(self):
        self.require_updater()
        os_name, arch = expected_os_arch()
        archive = f"hypercompact_{os_name}_{arch}.tar.gz"
        res = subprocess.run(
            [str(self.launcher), "update", "--dry-run", "--version", "v0.1.0", "--dir", "/tmp/hc-upd"],
            capture_output=True,
            text=True,
        )
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertIn(f"Version: v0.1.0", res.stdout)
        self.assertIn(f"https://github.com/Helix128/hypercompact/releases/download/v0.1.0/{archive}", res.stdout)
        self.assertIn("Install dir: /tmp/hc-upd", res.stdout)

    def test_end_to_end_self_update(self):
        for channel in (None, "stable", "nightly"):
            with self.subTest(channel=channel):
                self._check_self_update(channel)

    def test_update_rejects_bad_checksum(self):
        for channel in ("stable", "nightly"):
            with self.subTest(channel=channel):
                self._check_self_update(channel, failure="checksum mismatch")

    def test_update_rejects_incomplete_archive(self):
        self._check_self_update("nightly", failure="hc-proxy missing")

    def test_update_rejects_unsafe_archive_path(self):
        self._check_self_update("nightly", failure="invalid archive entry")

    def _check_self_update(self, channel, failure=None):
        self.require_updater()

        os_name, arch = expected_os_arch()
        archive = f"hypercompact_{os_name}_{arch}.tar.gz"

        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = Path(tmp)
            serve_dir = tmp_path / "www"
            nightly = f"nightly-{'a' * 40}"
            dl_dir = serve_dir / (f"download/{nightly}" if channel == "nightly" else "latest/download")
            dl_dir.mkdir(parents=True)
            (serve_dir / "releases.json").write_text(json.dumps([
                {"tag_name": "v1.0.0", "prerelease": False, "draft": False},
                {"tag_name": f"nightly-{'b' * 40}", "prerelease": True, "draft": True},
                {"tag_name": nightly, "prerelease": True, "draft": False},
            ]), encoding="utf-8")
            install_dir = tmp_path / "bin"
            install_dir.mkdir()

            installed_launcher = install_dir / "hypercomp"
            shutil.copy2(self.LAUNCHER_PATH, installed_launcher)
            shutil.copy2(self.updater, install_dir / "hc-hooks")
            (install_dir / "hc-proxy").write_bytes(b"old-proxy")

            new_binaries = {
                "hypercomp": b"#!/bin/sh\necho hypercomp-v2\n",
                "hc-hooks": b"#!/bin/sh\necho hc-hooks-v2\n",
                "hc-proxy": b"#!/bin/sh\necho hc-proxy-v2\n",
            }
            if failure == "hc-proxy missing":
                del new_binaries["hc-proxy"]
            if failure == "invalid archive entry":
                new_binaries["../hc-proxy"] = new_binaries.pop("hc-proxy")
            digest = make_tarball(dl_dir / archive, new_binaries)
            if failure == "checksum mismatch":
                digest = "0" * 64
            (dl_dir / "checksums.txt").write_text(f"{digest}  {archive}\n", encoding="utf-8")

            handler = functools.partial(QuietHandler, directory=str(serve_dir))
            server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), handler)
            port = server.server_address[1]
            thread = threading.Thread(target=server.serve_forever, daemon=True)
            thread.start()
            try:
                args = [str(installed_launcher), "update"]
                if channel:
                    args += ["channel", channel]
                res = subprocess.run(
                    args,
                    capture_output=True,
                    text=True,
                    env={
                        "PATH": str(tmp_path / "empty-path"),
                        "HOME": str(tmp_path),
                        "HYPERCOMPACT_BASE_URL": f"http://127.0.0.1:{port}",
                        "HYPERCOMPACT_RELEASES_API_URL": f"http://127.0.0.1:{port}/releases.json",
                    },
                )
            finally:
                server.shutdown()
                server.server_close()
                thread.join(timeout=2)

            if failure:
                self.assertNotEqual(res.returncode, 0)
                self.assertIn(failure, res.stderr)
                self.assertEqual(installed_launcher.read_bytes(), self.LAUNCHER_PATH.read_bytes())
                self.assertEqual((install_dir / "hc-hooks").read_bytes(), self.updater.read_bytes())
                self.assertEqual((install_dir / "hc-proxy").read_bytes(), b"old-proxy")
                return
            self.assertEqual(res.returncode, 0, res.stderr)
            self.assertIn(str(install_dir), res.stdout)
            for name, expected in new_binaries.items():
                target = install_dir / name
                self.assertTrue(target.is_file(), f"{name} missing after update")
                self.assertTrue(os.access(target, os.X_OK), f"{name} not executable after update")
                self.assertEqual(target.read_bytes(), expected)


    def test_full_uninstall_requires_confirmation_and_removes_binaries(self):
        with tempfile.TemporaryDirectory() as tmp:
            bin_dir = Path(tmp)
            shutil.copy2(self.LAUNCHER_PATH, bin_dir / "hypercomp")
            log = bin_dir / "calls.log"
            hooks = bin_dir / "hc-hooks"
            hooks.write_text(f'#!/bin/sh\necho "$@" >> {log}\n')
            hooks.chmod(0o755)
            (bin_dir / "hc-proxy").write_text("x")
            launcher = str(bin_dir / "hypercomp")
            env = {"PATH": f"{bin_dir}:{os.environ.get('PATH', '/usr/bin:/bin')}", "HOME": tmp}

            declined = subprocess.run([launcher, "uninstall", "all"], input="n\n", capture_output=True, text=True, env=env)
            self.assertNotEqual(declined.returncode, 0)
            self.assertTrue((bin_dir / "hc-proxy").exists())
            self.assertFalse(log.exists())

            no_tty = subprocess.run([launcher, "uninstall"], stdin=subprocess.DEVNULL, capture_output=True, text=True, env=env)
            self.assertEqual(no_tty.returncode, 1, no_tty.stderr)
            self.assertTrue((bin_dir / "hc-proxy").exists())

            ok = subprocess.run([launcher, "uninstall", "all"], input="y\n", capture_output=True, text=True, env=env)
            self.assertEqual(ok.returncode, 0, ok.stderr)
            self.assertIn("uninstall all", log.read_text())
            for name in ("hypercomp", "hc-hooks", "hc-proxy"):
                self.assertFalse((bin_dir / name).exists(), name)

    def test_version_command(self):
        install_sh = REPO_ROOT / "install.sh"
        syntax = subprocess.run(["sh", "-n", str(install_sh)], capture_output=True, text=True)
        self.assertEqual(syntax.returncode, 0, syntax.stderr)

        help_res = subprocess.run([str(self.LAUNCHER_PATH), "--help"], capture_output=True, text=True)
        self.assertEqual(help_res.returncode, 0, help_res.stderr)
        self.assertIn("version", help_res.stdout)
        self.assertIn("-v", help_res.stdout)

        expected_git_ver = subprocess.run(
            ["git", "-C", str(REPO_ROOT), "describe", "--tags", "--always", "--dirty"],
            capture_output=True,
            text=True,
        ).stdout.strip()
        self.assertTrue(expected_git_ver)
        for arg in ("version", "-v", "--version"):
            res = subprocess.run([str(self.LAUNCHER_PATH), arg], capture_output=True, text=True)
            self.assertEqual(res.returncode, 0, res.stderr)
            self.assertEqual(res.stdout.strip(), f"hypercomp {expected_git_ver}")

        launcher_src = self.LAUNCHER_PATH.read_text(encoding="utf-8")
        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = Path(tmp)

            stamped = tmp_path / "hypercomp-stamped"
            stamped.write_text(launcher_src.replace('VERSION="dev"', 'VERSION="v1.2.3"', 1), encoding="utf-8")
            stamped.chmod(0o755)
            for arg in ("version", "-v", "--version"):
                res = subprocess.run([str(stamped), arg], capture_output=True, text=True)
                self.assertEqual(res.returncode, 0, res.stderr)
                self.assertEqual(res.stdout.strip(), "hypercomp v1.2.3")

            unstamped = tmp_path / "hypercomp-dev"
            unstamped.write_text(launcher_src, encoding="utf-8")
            unstamped.chmod(0o755)
            res = subprocess.run([str(unstamped), "version"], capture_output=True, text=True)
            self.assertEqual(res.returncode, 0, res.stderr)
            self.assertEqual(res.stdout.strip(), "hypercomp dev")


if __name__ == "__main__":
    unittest.main()

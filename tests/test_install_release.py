import functools
import hashlib
import http.server
import io
import json
import os
import platform
import shutil
import subprocess
import sys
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



def executable_magic():
    """Header bytes the updater accepts as a native executable on this platform."""
    if sys.platform == "darwin":
        return b"\xcf\xfa\xed\xfe"
    if sys.platform.startswith("win"):
        return b"MZ"
    return b"\x7fELF"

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


# Public throwaway test seeds; never used for real releases.
TEST_SEED = "01" * 32
OTHER_SEED = "02" * 32
_SIGNER = {}


def signer_tool():
    """Build cmd/hypercomp-sign once; None when Go is unavailable."""
    if "path" not in _SIGNER:
        path = None
        if shutil.which("go"):
            tmp = tempfile.mkdtemp()
            path = Path(tmp) / "hypercomp-sign"
            subprocess.run(["go", "build", "-o", path, "./cmd/hypercomp-sign"], cwd=REPO_ROOT, check=True)
        _SIGNER["path"] = path
    return _SIGNER["path"]


def sign_checksums(checksums: Path, seed: str = TEST_SEED) -> None:
    subprocess.run(
        [str(signer_tool()), "sign", str(checksums)],
        env={"HYPERCOMPACT_SIGNING_SEED": seed, "PATH": os.environ.get("PATH", "")},
        check=True,
    )


def pubkey(seed: str = TEST_SEED) -> str:
    return subprocess.run(
        [str(signer_tool()), "pubkey"],
        env={"HYPERCOMPACT_SIGNING_SEED": seed, "PATH": os.environ.get("PATH", "")},
        check=True, capture_output=True, text=True,
    ).stdout.strip()


def write_signed(checksums: Path, content: str, sig_mode: str = "good") -> None:
    """Write checksums.txt and its .sig. sig_mode: good, missing, wrong_key, tampered."""
    checksums.write_text(content, encoding="utf-8")
    if sig_mode == "tampered":
        sign_checksums(checksums)
        checksums.write_text(content.replace("  ", " ", 1) + "# tampered\n", encoding="utf-8")
    elif sig_mode == "wrong_key":
        sign_checksums(checksums, OTHER_SEED)
    elif sig_mode == "good":
        sign_checksums(checksums)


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
        self, binaries: dict[str, bytes], tamper_checksum: bool = False, version: str = "latest",
        sig_mode: str = "good",
    ):
        if not (shutil.which("curl") or shutil.which("wget")):
            self.skipTest("curl or wget required")
        if signer_tool() is None:
            self.skipTest("go binary not available to sign fixtures")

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
            write_signed(dl_dir / "checksums.txt", f"{digest}  {archive}\n", sig_mode)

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
                        "HYPERCOMPACT_TRUSTED_PUBKEYS": pubkey(),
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
        }
        for version in ("latest", f"nightly-{'a' * 40}"):
            with self.subTest(version=version):
                res, install_dir, _, installed_files = self._run_with_server(binaries, version=version)
                self.assertEqual(res.returncode, 0, res.stderr)
                self.assertIn(str(install_dir), res.stdout)
                is_file, is_exec, actual_bytes = installed_files["hypercomp"]
                self.assertTrue(is_file, "hypercomp not installed")
                self.assertTrue(is_exec, "hypercomp not executable")
                self.assertEqual(actual_bytes, binaries["hypercomp"])

    def test_checksum_mismatch_aborts_before_install(self):
        binaries = {
            "hypercomp": b"bin-hypercomp",
        }
        res, _, install_dir_exists, _ = self._run_with_server(binaries, tamper_checksum=True)
        self.assertNotEqual(res.returncode, 0)
        self.assertIn("checksum mismatch", res.stderr.lower())
        self.assertFalse(install_dir_exists, "install_dir should not be created on checksum mismatch")


    def test_bad_signature_aborts_before_install(self):
        if not shutil.which("openssl"):
            self.skipTest("openssl required for signature verification")
        for mode in ("missing", "wrong_key", "tampered"):
            with self.subTest(mode=mode):
                res, _, install_dir_exists, _ = self._run_with_server({"hypercomp": b"bin"}, sig_mode=mode)
                if "only the SHA-256 checksum was verified" in res.stderr:
                    self.skipTest("openssl lacks ed25519 raw verify")
                self.assertNotEqual(res.returncode, 0)
                self.assertRegex(res.stderr, "checksums.txt.sig|signature")
                self.assertFalse(install_dir_exists, "nothing may be installed")

    def test_trusted_keys_env_refused_for_non_loopback(self):
        res = subprocess.run(
            [str(SCRIPT_PATH)], capture_output=True, text=True,
            env={"PATH": os.environ.get("PATH", "/usr/bin:/bin"), "HOME": "/tmp/hc-test-home",
                 "HYPERCOMPACT_BASE_URL": "https://example.com/releases",
                 "HYPERCOMPACT_TRUSTED_PUBKEYS": "00" * 32},
        )
        self.assertNotEqual(res.returncode, 0)
        self.assertIn("loopback", res.stderr)


class HypercompUpdateTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.launcher = None
        if shutil.which("go"):
            staging = tempfile.TemporaryDirectory()
            cls.addClassCleanup(staging.cleanup)
            cls.launcher = Path(staging.name) / "hypercomp"
            subprocess.run(["go", "build", "-o", cls.launcher, "./cmd/hypercomp"], cwd=REPO_ROOT, check=True)

    def require_updater(self):
        if self.launcher is None:
            self.skipTest("go binary not available")

    def test_syntax_and_help(self):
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

    def test_update_rejects_bad_signature(self):
        for mode, msg in (("missing", "signature download"), ("wrong_key", "any trusted key"), ("tampered", "any trusted key")):
            with self.subTest(mode=mode):
                self._check_self_update("stable", failure=msg, sig_mode=mode)

    def test_trusted_keys_env_refused_for_https(self):
        self.require_updater()
        res = subprocess.run(
            [str(self.launcher), "update", "--dir", "/tmp/hc-upd-none"],
            capture_output=True, text=True,
            env={"PATH": "", "HOME": "/tmp", "HYPERCOMPACT_TRUSTED_PUBKEYS": "00" * 32},
        )
        self.assertNotEqual(res.returncode, 0)
        self.assertIn("loopback", res.stderr)

    def test_update_rejects_incomplete_archive(self):
        self._check_self_update("nightly", failure="hypercomp missing")

    def test_update_rejects_unsafe_archive_path(self):
        self._check_self_update("nightly", failure="invalid archive entry")

    def _check_self_update(self, channel, failure=None, sig_mode="good"):
        self.require_updater()

        os_name, arch = expected_os_arch()
        archive = f"hypercompact_{os_name}_{arch}.tar.gz"

        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = Path(tmp)
            serve_dir = tmp_path / "www"
            nightly = f"nightly-{'a' * 40}"
            dl_dir = serve_dir / (f"download/{nightly}" if channel == "nightly" else "download/v1.0.0")
            dl_dir.mkdir(parents=True)
            (serve_dir / "releases.json").write_text(json.dumps([
                {"tag_name": "v1.0.0", "prerelease": False, "draft": False},
                {"tag_name": f"nightly-{'b' * 40}", "prerelease": True, "draft": True},
                {"tag_name": nightly, "prerelease": True, "draft": False},
            ]), encoding="utf-8")
            install_dir = tmp_path / "bin"
            install_dir.mkdir()

            installed_launcher = install_dir / "hypercomp"
            shutil.copy2(self.launcher, installed_launcher)
            (install_dir / "hc-hooks").write_bytes(b"old-hooks")
            (install_dir / "hc-proxy").write_bytes(b"old-proxy")

            new_binaries = {
                "hypercomp": executable_magic() + b"\necho hypercomp-v2\n",
            }
            if failure == "hypercomp missing":
                del new_binaries["hypercomp"]
            if failure == "invalid archive entry":
                new_binaries["../hypercomp"] = new_binaries.pop("hypercomp")
            digest = make_tarball(dl_dir / archive, new_binaries)
            if failure == "checksum mismatch":
                digest = "0" * 64
            write_signed(dl_dir / "checksums.txt", f"{digest}  {archive}\n", sig_mode)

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
                        "HYPERCOMPACT_TRUSTED_PUBKEYS": pubkey(),
                    },
                )
            finally:
                server.shutdown()
                server.server_close()
                thread.join(timeout=2)

            if failure:
                self.assertNotEqual(res.returncode, 0)
                self.assertIn(failure, res.stderr)
                self.assertEqual(installed_launcher.read_bytes(), self.launcher.read_bytes())
                self.assertEqual((install_dir / "hc-hooks").read_bytes(), b"old-hooks")
                self.assertEqual((install_dir / "hc-proxy").read_bytes(), b"old-proxy")
                return
            self.assertEqual(res.returncode, 0, res.stderr)
            self.assertIn(str(install_dir), res.stdout)
            self.assertEqual(installed_launcher.read_bytes(), new_binaries["hypercomp"])
            self.assertTrue(os.access(installed_launcher, os.X_OK))
            self.assertFalse((install_dir / "hc-hooks").exists())
            self.assertFalse((install_dir / "hc-proxy").exists())

    def test_full_uninstall_requires_confirmation_and_removes_binaries(self):
        self.require_updater()
        with tempfile.TemporaryDirectory() as tmp:
            bin_dir = Path(tmp)
            shutil.copy2(self.launcher, bin_dir / "hypercomp")
            (bin_dir / "hc-hooks").write_text("legacy")
            (bin_dir / "hc-proxy").write_text("legacy")
            launcher = str(bin_dir / "hypercomp")
            env = {"PATH": f"{bin_dir}:{os.environ.get('PATH', '/usr/bin:/bin')}", "HOME": tmp}

            declined = subprocess.run([launcher, "uninstall", "all"], input="n\n", capture_output=True, text=True, env=env)
            self.assertNotEqual(declined.returncode, 0)
            self.assertTrue((bin_dir / "hypercomp").exists())
            self.assertTrue((bin_dir / "hc-proxy").exists())

            no_tty = subprocess.run([launcher, "uninstall"], stdin=subprocess.DEVNULL, capture_output=True, text=True, env=env)
            self.assertEqual(no_tty.returncode, 1, no_tty.stderr)
            self.assertTrue((bin_dir / "hypercomp").exists())

            # An answer counts only from a terminal; without one, --yes gives it.
            piped = subprocess.run([launcher, "uninstall", "all"], input="y\n", capture_output=True, text=True, env=env)
            self.assertNotEqual(piped.returncode, 0)
            self.assertTrue((bin_dir / "hypercomp").exists())

            ok = subprocess.run([launcher, "uninstall", "all", "--yes"], capture_output=True, text=True, env=env)
            self.assertEqual(ok.returncode, 0, ok.stderr)
            for name in ("hypercomp", "hc-hooks", "hc-proxy"):
                self.assertFalse((bin_dir / name).exists(), name)

    def test_version_command(self):
        self.require_updater()
        install_sh = REPO_ROOT / "install.sh"
        syntax = subprocess.run(["sh", "-n", str(install_sh)], capture_output=True, text=True)
        self.assertEqual(syntax.returncode, 0, syntax.stderr)

        help_res = subprocess.run([str(self.launcher), "--help"], capture_output=True, text=True)
        self.assertEqual(help_res.returncode, 0, help_res.stderr)
        self.assertIn("version", help_res.stdout)
        self.assertIn("-v", help_res.stdout)

        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = Path(tmp)
            stamped = tmp_path / "hypercomp-stamped"
            subprocess.run(
                ["go", "build", "-ldflags", "-X hypercompact/internal/adapters/cli/maincli.Version=v1.2.3", "-o", stamped, "./cmd/hypercomp"],
                cwd=REPO_ROOT,
                check=True,
            )
            for arg in ("version", "-v", "--version"):
                res = subprocess.run([str(stamped), arg], capture_output=True, text=True)
                self.assertEqual(res.returncode, 0, res.stderr)
                self.assertEqual(res.stdout.strip(), "hypercomp v1.2.3")

            res = subprocess.run([str(self.launcher), "version"], capture_output=True, text=True)
            self.assertEqual(res.returncode, 0, res.stderr)
            self.assertTrue(res.stdout.strip().startswith("hypercomp "))


if __name__ == "__main__":
    unittest.main()

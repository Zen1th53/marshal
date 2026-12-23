import hashlib
import json
import os
import pathlib
import shutil
import signal
import subprocess
import tempfile
import time
import unittest


ROOT = pathlib.Path(__file__).resolve().parents[2]


class CleanInstallSmokeTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.bin_dir = tempfile.mkdtemp(prefix="marshal-bin-")
        cls.marshal_bin = pathlib.Path(cls.bin_dir) / "marshal"
        subprocess.run(
            [
                "go",
                "build",
                "-buildvcs=false",
                "-ldflags",
                "-X github.com/Zen1th53/marshal/internal/cli.Version=v0.2.0",
                "-o",
                str(cls.marshal_bin),
                "./cmd/marshal",
            ],
            cwd=ROOT,
            check=True,
        )

    @classmethod
    def tearDownClass(cls):
        shutil.rmtree(cls.bin_dir, ignore_errors=True)

    def setUp(self):
        # The daemon is a real one. Nothing it keeps may be in the home folder,
        # or in a folder shared with a Marshal, of whoever runs this test.
        self.home = pathlib.Path(tempfile.mkdtemp(prefix="mh-")).resolve()
        self.addCleanup(shutil.rmtree, self.home, ignore_errors=True)
        (self.home / "tmp").mkdir()
        inherited = {
            name: value
            for name, value in os.environ.items()
            if not name.startswith(("XDG_", "MARSHAL_", "CODEX_", "CLAUDE", "TMUX"))
        }
        self.env = {
            **inherited,
            "HOME": str(self.home),
            "TMPDIR": str(self.home / "tmp"),
            "MARSHAL_ISOLATE_BY_HOME": "1",
            "MARSHAL_CLOUD_ENDPOINT": "off",
            "MARSHAL_WEB_OPEN": "0",
            "MARSHAL_NO_UPDATE_CHECK": "1",
            "MARSHAL_NO_USAGE_PROBES": "1",
        }

    def isolated_folder(self):
        """The folder this HOME's Marshal has instead of the shared ones."""
        code = hashlib.sha256(f"{os.geteuid()}\0{self.home}".encode()).hexdigest()[:12]
        return pathlib.Path("/tmp").resolve() / f"marshal-h{code}"

    def run_marshal(self, repo_path, *args, check=True):
        return subprocess.run(
            [str(self.marshal_bin), *args],
            cwd=repo_path,
            env=self.env,
            capture_output=True,
            text=True,
            check=check,
        )

    def wait_for_process(self, process, predicate, label):
        deadline = time.monotonic() + 10
        while time.monotonic() < deadline:
            if process.poll() is not None:
                stdout, stderr = process.communicate()
                self.fail(
                    f"{label} exited early with {process.returncode}: "
                    f"stdout={stdout!r} stderr={stderr!r}"
                )
            if predicate():
                return
            time.sleep(0.05)
        self.fail(f"timed out waiting for {label}")

    def stop_process(self, process):
        if process.poll() is None:
            process.send_signal(signal.SIGTERM)
            process.wait(timeout=10)
        if process.stdout:
            process.stdout.close()
        if process.stderr:
            process.stderr.close()

    def start_daemon(self, repo_path):
        socket_path = repo_path / ".marshal" / "runtime.sock"
        if socket_path.exists():
            socket_path.unlink()
        process = subprocess.Popen(
            [str(self.marshal_bin), "daemon"],
            cwd=repo_path,
            env=self.env,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            text=True,
        )
        self.wait_for_process(process, socket_path.exists, "daemon socket")
        return process

    def test_clean_user_lifecycle_isolated(self):
        # A short folder keeps the daemon socket inside the repository: a longer
        # socket path is placed elsewhere, and a Mac's own temporary folder is long.
        with tempfile.TemporaryDirectory(prefix="mr-", dir="/tmp") as repo_dir:
            repo_path = pathlib.Path(repo_dir).resolve()
            subprocess.run(["git", "init", "-b", "main"], cwd=repo_path, check=True)
            subprocess.run(
                ["git", "config", "user.name", "Test User"], cwd=repo_path, check=True
            )
            subprocess.run(
                ["git", "config", "user.email", "user@example.com"],
                cwd=repo_path,
                check=True,
            )
            (repo_path / "README.md").write_text(
                "# Test Repository\n", encoding="utf-8"
            )
            subprocess.run(["git", "add", "README.md"], cwd=repo_path, check=True)
            subprocess.run(
                ["git", "commit", "-m", "initial commit"], cwd=repo_path, check=True
            )

            version = self.run_marshal(repo_path, "version")
            self.assertIn("Marshal v0.2.0", version.stdout)

            initialized = self.run_marshal(repo_path, "init")
            self.assertIn("initialized", initialized.stdout)
            for name in (
                "CAPABILITIES.yaml",
                "PACK-VERSION.yaml",
                "RUNTIME-VERSION.yaml",
            ):
                self.assertTrue((repo_path / name).is_file())
            self.assertTrue((repo_path / ".marshal" / "state.db").is_file())

            # Since 0.9.2 doctor shows only what fails; --verbose lists every
            # check, including the NOT_RUN provider rows asserted below.
            doctor = self.run_marshal(repo_path, "doctor", "--verbose", check=False)
            self.assertIn(doctor.returncode, (0, 2))
            if doctor.returncode == 0:
                self.assertIn("MARSHAL Doctor Verdict: PASS", doctor.stdout)
            else:
                self.assertIn("MARSHAL Doctor Verdict: DEGRADED", doctor.stdout)
                self.assertTrue("bubblewrap" in doctor.stdout or "bwrap" in doctor.stdout)
            self.assertIn("[NOT_RUN]  codex", doctor.stdout)

            isolated = self.isolated_folder()
            self.addCleanup(shutil.rmtree, isolated, ignore_errors=True)
            daemon = self.start_daemon(repo_path)
            try:
                self.assertTrue(isolated.is_dir(), "the daemon used the shared folders")
                status = self.run_marshal(repo_path, "status")
                self.assertIn("Run: none yet", status.stdout)
                self.assertNotIn("tasks=", status.stdout)

                agent = self.run_marshal(
                    repo_path,
                    "agent",
                    "register",
                    "--name",
                    "AutoDev",
                    "--role",
                    "developer",
                )
                self.assertTrue(agent.stdout.strip().startswith("AGENT-"))

                tasks_file = repo_path / "tasks.json"
                tasks_file.write_text(
                    json.dumps(
                        [
                            {
                                "id": "TASK-SMOKE-001",
                                "title": "Add smoke verification artifact",
                                "status": "ready",
                                "risk": "R1",
                            }
                        ]
                    ),
                    encoding="utf-8",
                )
                imported = self.run_marshal(repo_path, "task", "import", "tasks.json")
                self.assertIn("added=1", imported.stdout)
                shown = self.run_marshal(
                    repo_path, "task", "show", "TASK-SMOKE-001"
                )
                self.assertIn("TASK-SMOKE-001", shown.stdout)

                backup_file = repo_path / "smoke-backup.db"
                backup = self.run_marshal(
                    repo_path, "state", "backup", "--output", str(backup_file)
                )
                self.assertIn("Backup created", backup.stdout)
                verified = self.run_marshal(
                    repo_path, "state", "verify-backup", str(backup_file)
                )
                self.assertIn("Backup verified", verified.stdout)

            finally:
                self.stop_process(daemon)

            restarted = self.start_daemon(repo_path)
            try:
                shown = self.run_marshal(
                    repo_path, "task", "show", "TASK-SMOKE-001"
                )
                self.assertIn("TASK-SMOKE-001", shown.stdout)
            finally:
                self.stop_process(restarted)


if __name__ == "__main__":
    unittest.main()

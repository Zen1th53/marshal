"""Exercise the real installer with local release fixtures and an isolated PATH and HOME."""
import hashlib
import pathlib
import re
import shutil
import subprocess
import tarfile
import tempfile
import unittest
import urllib.parse

ROOT = pathlib.Path(__file__).resolve().parents[2]

# The release binary is a stub that records what the installer asks of it.
MARSHAL_STUB = """#!/bin/sh
echo "$*" >> "$FIXTURES/marshal-calls"
case "$1" in
    version) echo "Marshal v0.0.5" ;;
esac
"""


EXPANSION = re.compile(r"\$\{(?:[A-Za-z_][A-Za-z0-9_]*|[0-9]+|[@*#?$!-]):?[-+=]")


def quotes_in_expansions(script):
    """Return (line, text) for each default/alternate expansion holding an unescaped quote.

    macOS /bin/sh is bash 3.2. Inside double quotes it reads an apostrophe in
    ${name:-...}, ${name:+...} or ${name:=...} as the start of a quoted string
    and fails with "unexpected EOF". It then ends the installer half way, and
    dash and bash 5 accept the same line, so Linux CI cannot see it by running
    the script. Double quotes there also differ between shells. Put such text
    in a plain variable first.
    """
    lines = script.splitlines()
    text = "\n".join(lines)
    found = []
    for match in EXPANSION.finditer(text):
        if lines[text.count("\n", 0, match.start())].lstrip().startswith("#"):
            continue
        depth, position = 1, match.end()
        while position < len(text) and depth:
            character = text[position]
            if character == "\\":
                position += 2
                continue
            if character in "'\"":
                number = text.count("\n", 0, position)
                found.append((number + 1, lines[number].strip()))
                break
            if text.startswith("${", position):
                depth += 1
                position += 1
            elif character == "}":
                depth -= 1
            position += 1
    return found


class InstallSyntaxTests(unittest.TestCase):
    def test_every_available_shell_parses_the_installer(self):
        checked = 0
        for command in (["/bin/sh"], ["dash"], ["bash"], ["bash", "--posix"], ["zsh", "--emulate", "sh"]):
            if not shutil.which(command[0]):
                continue
            with self.subTest(shell=" ".join(command)):
                result = subprocess.run([*command, "-n", str(ROOT / "install.sh")],
                                        capture_output=True, text=True, stdin=subprocess.DEVNULL)
                self.assertEqual((result.returncode, result.stderr), (0, ""))
            checked += 1
        self.assertGreater(checked, 0)

    def test_no_quotes_inside_default_expansions(self):
        self.assertEqual(quotes_in_expansions((ROOT / "install.sh").read_text(encoding="utf-8")), [])

    def test_quote_check_catches_the_line_that_broke_macos(self):
        # Line 224 of install.sh in 1.0.6.
        broken = """    add_todo "${command:-install $1 with your system's package manager}\""""
        self.assertEqual(quotes_in_expansions(broken), [(1, broken.strip())])
        for line in ("""x="${a:+it's}\"""", """x="${a:=it's}\"""", """x="${1:-"b"}\"""", """x="${a:-${b:-c}'s}\""""):
            with self.subTest(line=line):
                self.assertTrue(quotes_in_expansions(line))
        # The expansion opens on one line and the quote stands on a later one.
        spanning = """x=1\ny="${a:-first\n# it's}"\nz='2'"""
        self.assertEqual(quotes_in_expansions(spanning), [(3, "# it's}\"")])
        self.assertEqual(quotes_in_expansions("""y="${a:-first\nsecond}"\nz='2'"""), [])
        for line in ("""x="${a:-b}'s\"""", """x="${a:-it\\'s}\"""", """x="${1#"$HOME"/}\"""", """[ -n "${3:-}" ] || x='y'"""):
            with self.subTest(line=line):
                self.assertEqual(quotes_in_expansions(line), [])


class InstallTests(unittest.TestCase):
    def install(self, manager=None, present=(), uname=("Linux", "x86_64"), platform="linux_amd64",
                install_stub=False, env=None, on_path=False, runs=1, shell="/bin/bash", node="v22.24.0"):
        directory = tempfile.mkdtemp(prefix="marshal-install-")
        self.addCleanup(shutil.rmtree, directory, True)
        root = pathlib.Path(directory)
        home = root / "home"
        home.mkdir()
        commands = root / "commands"
        commands.mkdir()
        for name in ("tar", "gzip", "install", "sha256sum", "mktemp", "rm", "grep", "mkdir", "sed", "head"):
            (commands / name).symlink_to(shutil.which(name))

        def stub(name, body):
            path = commands / name
            if path.is_symlink():
                path.unlink()
            path.write_text("#!/bin/sh\n" + body + "\n")
            path.chmod(0o755)

        stub("uname", f'case "$1" in -s) echo {uname[0]};; -m) echo {uname[1]};; esac')
        stub("id", "echo 1000")
        if install_stub:
            # BSD install (macOS) has no -D; reject it as macOS does.
            stub("install", f'''for a in "$@"; do case "$a" in -D*) echo "install: illegal option -- D" >&2; exit 64;; esac; done
exec {shutil.which("install")} "$@"''')
        stub("sudo", 'echo "$*" >> "$FIXTURES/sudo-calls"')
        if manager:
            # A manager records that it ran and provides what it was asked for.
            stub(manager, f'''echo "$*" >> "$FIXTURES/manager-calls"
for a in "$@"; do case "$a" in
    git) printf '#!/bin/sh\\necho git version 2.50.0\\n' > "$COMMANDS/git"; /bin/chmod 755 "$COMMANDS/git" ;;
esac; done''')
        for name in present:
            stub(name, {"git": 'echo "git version 2.50.0"', "node": f"echo {node}"}.get(name, "exit 0"))
        binary = root / "marshal"
        binary.write_text(MARSHAL_STUB)
        binary.chmod(0o755)
        archive = root / f"marshal_0.0.5_{platform}.tar.gz"
        with tarfile.open(archive, "w:gz") as package:
            package.add(binary, arcname="marshal")
        digest = hashlib.sha256(archive.read_bytes()).hexdigest()
        (root / "checksums.txt").write_text(f"{digest}  {archive.name}\n")
        stub("curl", f'''destination=""
while [ "$#" -gt 0 ]; do
    if [ "$1" = -o ]; then shift; destination="$1"; fi
    url="$1"
    shift
done
case "$url" in
    */checksums.txt) /bin/cp "$FIXTURES/checksums.txt" "$destination" ;;
    */{archive.name}) /bin/cp "$FIXTURES/{archive.name}" "$destination" ;;
    *) exit 99 ;;
esac''')
        installed = root / "installed"
        path = str(commands) + (":" + str(installed) if on_path else "")
        environment = {"PATH": path, "HOME": str(home), "SHELL": shell, "FIXTURES": str(root),
                       "COMMANDS": str(commands), "MARSHAL_INSTALL_NONINTERACTIVE": "1",
                       "MARSHAL_VERSION": "v0.0.5", "MARSHAL_INSTALL_DIR": str(installed)}
        environment.update(env or {})
        for _ in range(runs):
            result = subprocess.run(["/bin/sh", str(ROOT / "install.sh")], env=environment,
                                    capture_output=True, text=True, stdin=subprocess.DEVNULL)
            self.assertEqual(result.returncode, 0 if "git" in present else 1, result.stderr)
        self.assertEqual((installed / "marshal").read_bytes(), binary.read_bytes())
        self.assertEqual((installed / "marshal").stat().st_mode & 0o777, 0o755)
        self.assertFalse((root / "sudo-calls").exists())
        if result.returncode:
            self.assertIn("Setup incomplete", result.stderr)
        else:
            self.assertIn("Start:\n", result.stderr)
            self.assertTrue(result.stderr.endswith("  cd /path/to/your/repository && marshal\n"), result.stderr)
        self.assertNotIn("marshal init", result.stderr)

        def read(name):
            p = root / name
            return p.read_text() if p.exists() else ""
        return result.stderr, read, home

    def test_bsd_install_without_dash_D(self):
        self.install(None, ("git",), uname=("Darwin", "arm64"), platform="darwin_arm64",
                     install_stub=True)

    def test_install_leaves_telemetry_registration_to_setup(self):
        out, read, _ = self.install(None, ("git",))
        self.assertEqual(read("marshal-calls"), "version\n")
        self.assertNotIn("Anonymous telemetry is on", out)

    def test_path_is_added_once_to_the_shell_startup_file(self):
        for shell, rc in (("/bin/bash", ".bashrc"), ("/bin/zsh", ".zshrc"), ("/bin/sh", ".profile")):
            with self.subTest(shell=shell):
                out, _, home = self.install(None, ("git", "claude", "node", "npm"), shell=shell, runs=2)
                text = (home / rc).read_text()
                self.assertEqual(text.count("installed:$PATH"), 1, text)
                self.assertIn("is in", out)  # the second run finds it
                self.assertNotIn("Left to do:", out)
                self.assertIn("# only in this terminal", out)

    def test_path_left_alone_when_asked(self):
        out, _, home = self.install(None, ("git",), env={"MARSHAL_NO_MODIFY_PATH": "1"})
        self.assertEqual(list(home.iterdir()), [])
        self.assertIn("Left to do:", out)
        self.assertIn("export PATH=", out)

    def test_path_already_set(self):
        out, _, home = self.install(None, ("git", "claude", "node", "npm"), on_path=True)
        self.assertEqual(list(home.iterdir()), [])
        self.assertIn("is on PATH", out)
        self.assertNotIn("Left to do:", out)

    def test_missing_tools_only_print_commands(self):
        for system, manager, prefix in (("Darwin", "brew", "brew install"),
                                        ("Linux", "brew", "brew install"),
                                        ("Linux", "apt-get", "sudo apt-get install -y")):
            for env in ({}, {"MARSHAL_INSTALL_DEPS": "1"}, {"MARSHAL_INSTALL_YES": "1"},
                        {"MARSHAL_INSTALL_DEPS": "1", "MARSHAL_INSTALL_YES": "1"}):
                with self.subTest(system=system, manager=manager, env=env):
                    out, read, _ = self.install(manager, uname=(system, "x86_64"),
                                                platform=system.lower() + "_amd64", env=env)
                    self.assertEqual(read("manager-calls"), "")
                    self.assertIn("git is missing: Marshal works inside Git repositories", out)
                    self.assertEqual(out.splitlines().count(f"  {prefix} git"), 1)

    def test_product_does_not_execute_sudo(self):
        command = re.compile(r'\b(?:Command|CommandContext)\s*\(\s*(?:[^,()]+,\s*)?["`]/?(?:usr/bin/)?sudo["`]')
        for folder in ("cmd", "internal"):
            for path in (ROOT / folder).rglob("*.go"):
                if not path.name.endswith("_test.go"):
                    self.assertIsNone(command.search(path.read_text()), path)

    def test_sudo_managers_are_never_run_without_a_terminal(self):
        for manager, command in (("apt-get", "sudo apt-get install -y git"), ("apt", "sudo apt install -y git"),
                                 ("dnf", "sudo dnf install -y git"), ("zypper", "sudo zypper install -y git"),
                                 ("pacman", "sudo pacman -S --needed --noconfirm git")):
            with self.subTest(manager=manager):
                out, read, _ = self.install(manager)
                self.assertEqual(read("manager-calls"), "")
                self.assertIn("! git is missing: Marshal works inside Git repositories", out)
                self.assertIn("Left to do:", out)
                self.assertIn(command, out)

    def test_deps_off_reports_only(self):
        out, read, _ = self.install("brew", uname=("Darwin", "arm64"), platform="darwin_arm64",
                                    env={"MARSHAL_INSTALL_DEPS": "0"})
        self.assertEqual(read("manager-calls"), "")
        self.assertIn("brew install git", out)

    def test_no_package_manager_has_manual_instructions(self):
        out, _, _ = self.install(None)
        self.assertIn("install git with your system's package manager", out)

    def test_coding_agents_are_listed(self):
        out, _, _ = self.install(None, ("git",))
        self.assertIn("No coding agent found", out)
        out, _, _ = self.install(None, ("git", "claude", "codex"))
        self.assertIn("Coding agents: claude codex", out)

    def test_node_is_named_when_an_agent_needs_it(self):
        needed = "install Node.js 22 or newer: https://nodejs.org/en/download"
        for present, node, named in ((("codex",), "", True), (("claude", "node", "npm"), "v20.19.0", True),
                                     (("claude", "node"), "v22.24.0", True), (("claude", "node", "npm"), "v22.24.0", False),
                                     (("agy",), "", False)):
            with self.subTest(present=present, node=node):
                out, _, _ = self.install(None, ("git", *present), node=node)
                self.assertEqual(needed in out, named, out)


class InstallFailureTests(unittest.TestCase):
    """A failed install prints a prefilled issue link with only uname, the tag and the step."""

    def fail_install(self, version="v0.0.5", curl_exit=22):
        directory = tempfile.mkdtemp(prefix="marshal-install-fail-")
        self.addCleanup(shutil.rmtree, directory, True)
        root = pathlib.Path(directory)
        home = root / "home-of-someone"
        home.mkdir()
        commands = root / "commands"
        commands.mkdir()
        for name in ("tar", "gzip", "install", "sha256sum", "mktemp", "rm", "grep", "mkdir", "sed", "head"):
            (commands / name).symlink_to(shutil.which(name))
        for name, body in (("uname", 'case "$1" in -s) echo Linux;; -m) echo x86_64;; esac'),
                           ("curl", f"exit {curl_exit}")):
            (commands / name).write_text("#!/bin/sh\n" + body + "\n")
            (commands / name).chmod(0o755)
        environment = {"PATH": str(commands), "HOME": str(home), "MARSHAL_INSTALL_NONINTERACTIVE": "1",
                       "MARSHAL_INSTALL_DIR": str(root / "installed")}
        if version is not None:
            environment["MARSHAL_VERSION"] = version
        result = subprocess.run(["/bin/sh", str(ROOT / "install.sh")], env=environment,
                                capture_output=True, text=True, stdin=subprocess.DEVNULL)
        self.assertEqual(result.returncode, 1, result.stderr)
        links = [line.strip() for line in result.stderr.splitlines() if "issues/new?" in line]
        self.assertEqual(len(links), 1, result.stderr)
        self.assertNotIn(str(home), links[0])
        self.assertNotIn("someone", links[0])
        return result.stderr, links[0]

    def test_download_failure_prints_a_prefilled_issue_link(self):
        out, link = self.fail_install()
        self.assertIn("could not download marshal_0.0.5_linux_amd64.tar.gz", out)
        self.assertTrue(link.startswith("https://github.com/Zen1th53/marshal/issues/new?template=bug_report.yml&labels=bug&"), link)
        self.assertIn("environment=Linux%20x86_64", link)
        self.assertIn("version=v0.0.5", link)
        self.assertIn("step%3A%20download%20", link)
        # Every prefilled key is a field of the bug form; GitHub drops others.
        form = (ROOT / ".github" / "ISSUE_TEMPLATE" / "bug_report.yml").read_text(encoding="utf-8")
        ids = set(re.findall(r"(?m)^    id: (\S+)$", form))
        keys = set(urllib.parse.parse_qs(urllib.parse.urlsplit(link).query)) - {"template", "labels", "title"}
        self.assertTrue(keys and keys <= ids, (keys, ids))

    def test_unresolved_release_names_latest(self):
        out, link = self.fail_install(version=None)
        self.assertIn("could not resolve the latest release", out)
        self.assertIn("version=latest", link)
        self.assertIn("step%3A%20resolve%20release%20", link)

    def test_a_hostile_version_cannot_change_the_link(self):
        _, link = self.fail_install(version='v1"&title=x <script>/' + "a" * 100)
        self.assertEqual(link.count("&title="), 1, link)
        self.assertNotIn("<", link)
        self.assertNotIn('"', link)
        self.assertNotIn("a" * 70, link)


if __name__ == "__main__":
    unittest.main()

"""Run the released CLI and score it against independent reference graphs."""
import argparse
import datetime
import json
import os
from pathlib import Path
import platform
import signal
import subprocess
import sys
import tempfile
import time

HERE = Path(__file__).resolve().parent
COMMIT = "3cccd34f0acc400a6dfd37a43b5830cb0134ae5d"
TIMEOUT = 900
DEFAULTS = ("CAPABILITIES.yaml", "PACK-VERSION.yaml", "RUNTIME-VERSION.yaml")
GIT = ("git", "-c", "core.hooksPath=/dev/null", "-c", "commit.gpgSign=false")
ENV = dict(os.environ, GIT_CONFIG_GLOBAL=os.devnull, GIT_CONFIG_NOSYSTEM="1",
           GOFLAGS="", GIT_TERMINAL_PROMPT="0", GIT_AUTHOR_NAME="Benchmark",
           GIT_COMMITTER_NAME="Benchmark", GIT_AUTHOR_EMAIL="benchmark@example.invalid",
           GIT_COMMITTER_EMAIL="benchmark@example.invalid",
           GIT_AUTHOR_DATE="2000-01-01T00:00:00Z", GIT_COMMITTER_DATE="2000-01-01T00:00:00Z")


def command(args, cwd=None, timeout=300, **kwargs):
    return subprocess.run(args, cwd=cwd, env=ENV, capture_output=True, check=True,
                          timeout=timeout, **kwargs).stdout


def git(repo, *args):
    return command((*GIT, *args), repo)


def write_json(path, value):
    path.write_text(json.dumps(value, indent=2, sort_keys=True) + "\n")


def measured(binary, repo, folder, run):
    stdout, stderr = (folder / f"create-{run}.{ext}" for ext in ("json", "stderr"))
    start = time.monotonic()
    timed_out = False
    with stdout.open("wb") as out, stderr.open("wb") as err:
        with subprocess.Popen([binary, "--json", "architecture", "create"], cwd=repo, env=ENV,
                              stdout=out, stderr=err, start_new_session=True) as child:
            while not (waited := os.wait4(child.pid, os.WNOHANG))[0]:
                if time.monotonic() - start >= TIMEOUT:
                    timed_out = True
                    try:
                        os.killpg(child.pid, signal.SIGKILL)
                    except ProcessLookupError:
                        pass
                    waited = os.wait4(child.pid, 0)
                    break
                time.sleep(0.01)
            child.returncode = os.waitstatus_to_exitcode(waited[1])
            seconds = time.monotonic() - start
    peak = waited[2].ru_maxrss * (1 if sys.platform == "darwin" else 1024)
    status = "timeout" if timed_out else ("ok" if child.returncode == 0 else "failed")
    return dict(seconds=round(seconds, 4), peak_rss_bytes=peak, status=status,
                exit_code=child.returncode)


def initialize(helper, repo):
    command((helper, "accuracy-bootstrap", repo), timeout=TIMEOUT)
    exclude = repo / ".git/info/exclude"
    rules = "\n/.marshal/\n/.marshal-extreme/\n"
    text = exclude.read_text()
    if not text.endswith(rules):
        exclude.write_text(text + rules)
    # Default project files can match an existing ignore rule.
    git(repo, "add", "-f", "--", *DEFAULTS)
    git(repo, "commit", "-qm", "Initialize MARSHAL project", "--", *DEFAULTS)


def prepare(repo, name, sha, helper):
    repo.mkdir(parents=True, exist_ok=True)
    if not (repo / ".git").exists():
        git(repo, "init", "-q")
    try:
        git(repo, "cat-file", "-e", sha + "^{commit}")
    except subprocess.CalledProcessError:
        git(repo, "fetch", "--depth=1", f"https://github.com/{name}.git", sha)
    try:
        head = git(repo, "rev-parse", "HEAD").decode().strip()
        branch = git(repo, "symbolic-ref", "--short", "HEAD").decode().strip()
    except subprocess.CalledProcessError:
        head, branch = "", ""
    if (repo / ".marshal" / "state.db").exists() and head != sha:
        # Only reuse our checkout, with its initialization commit and clean tree.
        if branch != "archbench" or git(repo, "rev-parse", "HEAD^").decode().strip() != sha:
            raise ValueError("existing benchmark checkout has a different baseline")
    else:
        if head != sha or branch != "archbench":
            git(repo, "switch", "-C", "archbench", sha)
        initialize(helper, repo)
    changes = git(repo, "diff", "--name-only", sha, "HEAD").decode().splitlines()
    if not set(changes) <= set(DEFAULTS):
        raise ValueError("initialization changed corpus files")
    if git(repo, "status", "--porcelain"):
        raise ValueError("benchmark checkout is dirty")


def canonical(raw):
    # Preserve original bytes when the command emits no timestamp. The v0.7.3
    # create schema emits none. Future top-level timestamp fields are removed.
    parsed = json.loads(raw)
    fields = {"timestamp", "created_at", "updated_at"} & parsed.keys()
    if not fields:
        return raw
    return json.dumps({key: val for key, val in parsed.items() if key not in fields}).encode()


def failure(exc):
    if isinstance(exc, subprocess.TimeoutExpired):
        return "setup command timed out"
    if isinstance(exc, subprocess.CalledProcessError):
        return f"{Path(exc.cmd[0]).name} exited {exc.returncode}"
    return str(exc)


def machine():
    if sys.platform == "darwin":
        raw = command(("/usr/sbin/system_profiler", "SPHardwareDataType"), text=True)
        hardware = ", ".join(line.strip() for line in raw.splitlines()
                             if line.strip().startswith(("Chip:", "Total Number of Cores:", "Memory:")))
        return f"{platform.system()} {platform.machine()}, {hardware}"
    return f"{platform.system()} {platform.machine()}, {os.cpu_count()} logical CPUs"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("helper", type=Path)
    parser.add_argument("scratch", type=Path)
    parser.add_argument("--reuse-create", action="store_true",
                        help="reuse recorded CLI invocations and rerun reference scoring and drift")
    args = parser.parse_args()
    scratch = args.scratch.resolve()
    scratch.mkdir(parents=True, exist_ok=True)
    binary = scratch / "marshal"
    # Verify the production sources used by both binaries before building.
    command((*GIT, "diff", "--exit-code", COMMIT, "--", "cmd", "internal", "go.mod", "go.sum"))
    if command((*GIT, "ls-files", "--others", "--", "cmd", "internal")):
        raise SystemExit("untracked files under the Marshal production sources")
    command(("go", "build", "-o", binary, "./cmd/marshal"), timeout=900)
    node_module = scratch / "node_modules/typescript/lib/typescript.js"
    if not node_module.exists():
        command(("npm", "install", "--prefix", scratch, "--cache", scratch / "npm-cache",
                 "--ignore-scripts", "--no-audit", "--no-fund", "typescript@5.9.3"))
    from accuracy_truth import build_reference
    from accuracy_metrics import score, summary, markdown
    from accuracy_drift import mutate
    from accuracy_spot import record

    metadata = dict(date=datetime.datetime.now(datetime.timezone.utc).date().isoformat(),
                    marshal_version="v0.7.3", marshal_commit=COMMIT, machine=machine(),
                    go=command(("go", "version"), text=True).strip(),
                    python=platform.python_version(),
                    node=command(("node", "--version"), text=True).strip(),
                    typescript="5.9.3")
    rows = []
    pins = (HERE / "corpus/real.txt").read_text().splitlines()
    # Keep the biggest checkout last so partial results cover the other sizes.
    for line in sorted(pins, key=lambda entry: " kubernetes/kubernetes " in entry):
        if not line.strip() or line.startswith("#"):
            continue
        language, name, sha = line.split()
        repo, folder = scratch / "corpus" / name, scratch / "results" / name.replace("/", "--")
        folder.mkdir(parents=True, exist_ok=True)
        row = dict(repository=name, language=language, commit=sha)
        print(name, flush=True)
        try:
            prepare(repo, name, sha, args.helper)
        except (ValueError, OSError, subprocess.SubprocessError) as exc:
            row.update(status="not run", reason=failure(exc))
            if isinstance(exc, subprocess.CalledProcessError):
                (folder / "setup.stderr").write_bytes(exc.stderr or exc.stdout or b"")
        else:
            previous_path = folder / "result.json"
            previous = json.loads(previous_path.read_bytes()) if args.reuse_create and previous_path.is_file() else {}
            if previous.get("commit") == sha and previous.get("marshal_commit") == COMMIT and previous.get("runs"):
                row["runs"] = previous["runs"]
            else:
                row["runs"] = [measured(binary, repo, folder, i) for i in (1, 2)]
            row["marshal_commit"] = COMMIT
            row["status"] = row["runs"][0]["status"]
            if row["status"] != "ok":
                raw = (folder / "create-1.json").read_text(errors="replace")
                try:
                    reason = json.loads(raw).get("error", row["status"])
                except ValueError:
                    reason = "CLI did not produce a complete JSON error"
                row["reason"] = reason.replace(str(repo), "<repository>").replace(str(scratch), "<scratch>")
            reference = build_reference(language, repo, sha, folder, scratch, node_module)
            row.update(reference=reference["method"], files=len(reference["files"]),
                       lines=reference["lines"], repository_files=reference["repository_files"],
                       repository_lines=reference["repository_lines"], reference_notes=reference["notes"])
            if row["status"] == "ok":
                first = (folder / "create-1.json").read_bytes()
                second = (folder / "create-2.json").read_bytes()
                row["deterministic"] = (canonical(first) == canonical(second)
                                        if row["runs"][1]["status"] == "ok" else None)
                draft = json.loads(first)
                contract = folder / "contract.json"
                write_json(contract, draft["contract"])
                evidence_file = folder / "evidence.json"
                try:
                    if not (args.reuse_create and previous.get("runs") == row["runs"] and evidence_file.is_file()):
                        evidence_file.write_bytes(command((args.helper, "accuracy-evidence", repo, contract),
                                                          timeout=TIMEOUT))
                    evidence = json.loads(evidence_file.read_text())
                except subprocess.SubprocessError as exc:
                    row["diagnostic_error"] = failure(exc)
                    evidence = None
                row.update(score(reference, draft, evidence))
                (folder / "mutation.stderr").unlink(missing_ok=True)
                row["drift"] = mutate(repo, binary, args.helper, sha, reference, draft, folder)
        rows.append(row)
        write_json(folder / "result.json", row)
        report = summary(metadata, rows)
        record(scratch, rows, report)
        write_json(scratch / "summary.json", report)
        (scratch / "architecture-accuracy.md").write_text(markdown(report))


if __name__ == "__main__":
    main()

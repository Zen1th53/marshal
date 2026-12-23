# Install Marshal

Marshal release binaries support Linux and macOS on amd64 and arm64. On Windows, use WSL2.

The quickest route is the installer, which does all of the below and refuses to
install a download whose checksum does not match:

```bash
curl -fsSL https://raw.githubusercontent.com/Zen1th53/marshal/main/install.sh | sh
```

To do it by hand instead:

1. Download the archive for your OS and CPU and `checksums.txt` from the
   same [GitHub release](https://github.com/Zen1th53/marshal/releases/latest).
   The archive is named `marshal_<version>_<os>_<cpu>.tar.gz`: `<os>` is
   `darwin` (macOS) or `linux`, and `<cpu>` is `arm64` (Apple Silicon, ARM
   Linux) or `amd64` (Intel and AMD). `uname -s` and `uname -m` tell you which
   you have (`x86_64` means `amd64`, `aarch64` means `arm64`). The downloads
   ship with SHA-256 checksums only, without detached signatures.
2. In the download directory, set `archive` to the exact filename you downloaded
   (the line below is the macOS Apple Silicon file of v1.0.8) and verify it.
   Continue only if the check succeeds.

   ```bash
   archive=marshal_1.0.8_darwin_arm64.tar.gz
   awk -v archive="$archive" '$2 == archive { print }' checksums.txt > marshal-checksum.txt
   # Linux
   sha256sum -c marshal-checksum.txt
   # macOS, in place of the Linux command
   shasum -a 256 -c marshal-checksum.txt
   ```

3. Extract and install the binary. Any directory on your `PATH` works;
   `$HOME/.local/bin` is the usual choice. If it is not on your `PATH`, the
   `export` line adds it for this terminal only; add it to your shell's startup
   file to keep it.

   ```bash
   tar -xzf "$archive" &&
     mkdir -p "$HOME/.local/bin" &&
     install -m 755 marshal "$HOME/.local/bin/marshal"
   export PATH="$HOME/.local/bin:$PATH"
   marshal version
   ```

4. In an existing Git repository, set up the project and then check it:

   ```bash
   cd /path/to/repository
   marshal init
   marshal doctor
   ```

   `marshal doctor` is for a project that is already set up. Before the first
   `marshal` or `marshal init` in a project it prints `Verdict: NOT SET UP` and exits
   with 2 (as for any verdict other than PASS), saying "Marshal isn't set up in this project yet"; that is expected.

5. Install and sign in to at least one coding CLI (`claude`, `codex`,
   `opencode` or `agy`) before the first run; without one the first screen says
   "No coding CLI is installed", lists the supported ones and waits for `r` (check again), Enter (go on to the Board) or `q`. Then launch a native provider
   session:

   ```bash
   marshal codex
   marshal claude
   marshal opencode
   ```

   Native OpenCode conversation and bounded tool evidence are automatically
   captured as project candidate memory when the OpenCode process exits.

Workers run on the host without a sandbox. Use a dedicated project directory;
`/` and `$HOME` itself are refused. Marshal needs Git. Provider
CLIs are not bundled; you need at least one to do work. Use
`marshal doctor --probe-providers` to probe installed providers.

Back up project state and stop old sessions before upgrading. Projects created
by v0.0.x keep their `.marshal/` state, and old schema-90 databases upgrade in
place. Recovery details are in
[the upgrade guide](https://github.com/Zen1th53/marshal/blob/main/docs/upgrading.md).

Anonymous telemetry is off unless you turn it on (answer `y` during project setup,
or run `marshal telemetry enable`); it then goes to `https://marshal.blackhat.uz`.
`marshal telemetry disable` turns it off, and `MARSHAL_CLOUD_ENDPOINT=off` prevents
all telemetry requests. Project content is never sent.

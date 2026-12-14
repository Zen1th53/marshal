# Security Policy

## Scope

A MARSHAL security issue includes a vulnerability in the executable runtime,
policy or approval enforcement, task ownership, sandbox/worktree handling,
secrets or memory controls, adapter execution, artifact provenance,
interoperability boundaries, release tooling, or documentation that would lead
operators to deploy an unsafe configuration.

The specification documents also welcome reports of concrete security
contradictions, but a missing future implementation is not by itself a runtime
vulnerability when its status is accurately documented.

## Supported Versions

Security fixes are assessed against the latest release and the main branch.

| Version | Status | Supported Platforms |
|---|---|---|
| **`main`** (unreleased) | **Active Support** | Linux and macOS, amd64 and arm64; Windows through WSL2 |
| **Latest 0.x release** ([Releases](https://github.com/Zen1th53/marshal/releases/latest)) | **Active Support** | Linux and macOS, amd64 and arm64; Windows through WSL2 |
| Earlier releases | See [SUPPORT.md](SUPPORT.md#release-support-life-cycle); update with `marshal update` | — |

The governed edition (`-tags governed`) adds worker confinement on Linux only.

## Reporting Privately

Do not disclose exploit details, credentials, private repository content, or
proof-of-concept attacks in a public issue.

Use GitHub's private vulnerability reporting:
<https://github.com/Zen1th53/marshal/security/advisories/new>.
`marshal report --security` builds a scrubbed report with the affected
version and environment to attach there; it never offers a public issue.

You can also send it from Marshal itself: on the Web Board, Settings →
**Report a problem**, tick **This is a security problem**, preview and
**Submit**; or run `marshal report --send --security`. The report goes only
to the Marshal Community Cloud, marked as a security problem, after you have
seen exactly what it holds; it is never posted publicly. Keep exploit details
out of it if you prefer the advisory form, and never paste live secrets: the
scrubber removes what it recognizes, not everything.

If that form is unavailable, contact the project maintainer through an
explicitly published private security contact. If neither private channel is
available, open a
minimal public issue asking the maintainer to establish one; include no
vulnerability details.

Useful reports include:

- affected commit, version, and environment;
- impacted trust boundary or asset;
- prerequisites and reproducible steps;
- expected and observed behavior;
- impact and likely scope;
- suggested mitigation, if known.

Do not include live secrets or data belonging to others.

## Coordinated Disclosure

Allow maintainers reasonable time to reproduce, assess, fix, and coordinate a
release before public disclosure. Maintainers should acknowledge receipt,
communicate material status changes, credit reporters who request credit, and
coordinate disclosure timing in good faith.

This policy does not authorize testing against systems, accounts, data, or
infrastructure you do not own or have explicit permission to test. Vendor-agent
or dependency vulnerabilities should also be reported to the affected upstream
project when the defect is not specific to MARSHAL.

# MARSHAL Support Policy

Welcome to the MARSHAL community support portal.

---

## Getting Help

### 1. Documentation & FAQs
Before opening a support issue, please consult:
- [README.md](../README.md) — Landing page & quick start
- [docs/index.md](../docs/index.md) — Complete documentation hub
- [docs/troubleshooting.md](../docs/troubleshooting.md) — Diagnostics and recovery guide
- [docs/bug-reports.md](../docs/bug-reports.md) — Problem reports and automatic crash reports

### 2. GitHub Issues (Bug Reports & Feature Requests)
- **Bug Reports**: First run `marshal report` in a terminal. It works even when the TUI will not open, saves a scrubbed report you can read, and opens a prefilled [Bug Report](https://github.com/Zen1th53/marshal/issues/new?template=bug_report.yml) form; attach the file after reading it. What a report holds is in [docs/bug-reports.md](../docs/bug-reports.md).
- **Feature Requests**: Open a [Feature Request](https://github.com/Zen1th53/marshal/issues/new?template=feature_request.yml).

### 3. Security Vulnerability Reports
**DO NOT** submit security vulnerabilities through public GitHub issues. Please follow the instructions in [SECURITY.md](SECURITY.md) for confidential reporting.

---

## Release Support Life Cycle

- **Latest release (`0.x`)**: Active maintenance and security fixes. Fixes ship in the next release, not as patches to older ones; update with `marshal update`.
- **Historical Releases (`v0.4.0` and earlier)**: Archived under historical Apache-2.0 grants; security patches backported for critical flaws upon request.

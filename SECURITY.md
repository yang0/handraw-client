# Security & Code Signing Policy

## Release Integrity & Verification

Official releases are published at:
https://github.com/yang0/handraw-client/releases

Every release publishes `SHA256SUMS` and its Ed25519 signature `SHA256SUMS.sig`, verified in CI via `tools/signsums` before publishing.

## Code Signing Policy (SignPath Foundation)

Free code signing is provided by [SignPath.io](https://signpath.io/), using a certificate by [SignPath Foundation](https://signpath.org/).

- **Build Environment**: Release artifacts are built exclusively from source on GitHub-hosted runners (`windows-latest` / `macos-latest`) via `.github/workflows/release.yml` using `-trimpath`.
- **Roles**:
  - **Committers & Reviewers**: Repository maintainers (`@yang0`) via GitHub issues and pull requests / `main`.
  - **Approvers**: `@yang0` approves official release signing requests in SignPath.
- **Scope**: Only official tagged builds (`v*`) from `https://github.com/yang0/handraw-client` are eligible for release signing.

## Privacy Policy

`handraw-client` follows a local-first architecture: prompts, generated images, reference images, local paths, and API keys stay strictly on your local machine. Optional anonymized telemetry (device UUID, version, OS/arch, feature counts, sanitized crash diagnostics) is disclosed in [README.md](README.md) and can be disabled anytime in **Settings → Preferences**.

## Reporting Security Issues

Please report security concerns via GitHub Issues:
https://github.com/yang0/handraw-client/issues

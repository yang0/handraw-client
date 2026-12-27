# Windows Authenticode Code Signing & False-Positive Playbook

Unsigned Windows Go executables (`handraw-windows-*.exe`, including when packaged inside `.zip`) frequently trigger Chrome Safe Browsing and Windows SmartScreen warnings whenever a new release SHA-256 is published.

## 1. Automated Authenticode Signing in GitHub Actions

`.github/workflows/release.yml` includes an optional Authenticode signing step right after `go build` and **before** creating `handraw-windows-<arch>.zip` and `SHA256SUMS`.

### Option A: SignPath Foundation (Free for open-source projects — already wired in CI)
1. Apply at https://signpath.org/ for the public repository `yang0/handraw-client`.
2. Configure in GitHub Settings → Secrets and variables → Actions:
   - **Secret**: `SIGNPATH_API_TOKEN`
   - **Variable** (or Secret): `SIGNPATH_ORGANIZATION_ID`
   - Optional **Variables**: `SIGNPATH_PROJECT_SLUG` (default `handraw-client`), `SIGNPATH_POLICY_SLUG` (default `release-signing`).

### Option B: Standard `.pfx` / `.p12` Code Signing Certificate (Fallback)
Configure two repository **Secrets** in `yang0/handraw-client`:
- `WINDOWS_SIGN_PFX_BASE64`: Base64-encoded PKCS#12 (`.pfx` / `.p12`) certificate file.
- `WINDOWS_SIGN_PFX_PASSWORD`: Password for the `.pfx` file.
- Optional repository **Variable**: `WINDOWS_SIGN_TIMESTAMP_URL` (defaults to `http://timestamp.digicert.com`).

When both secrets are present, the release workflow automatically runs `signtool.exe sign /fd SHA256 /tr ... /td SHA256` and `signtool.exe verify /pa` on both `amd64` and `arm64` binaries before zipping and computing `SHA256SUMS`.

### Option B: Recommended Certificate Providers for Open Source / Indie Apps
1. **SignPath.io Foundation (Free for open-source projects)** — https://signpath.org/  
   Provides free trusted Authenticode signing for public open-source repositories via GitHub Actions.
2. **Microsoft Azure Trusted Signing** (~USD \$9.99/mo)  
   Issues short-lived Microsoft-rooted certificates that establish Windows SmartScreen / Defender reputation rapidly.
3. **Certum Open Source Code Signing**  
   Low-cost cloud code signing certificate for open-source maintainers.

## 2. False-Positive Submission Links (When an Unsigned Release Is Flagged)

- **Google Chrome Safe Browsing error report**:  
  https://safebrowsing.google.com/safebrowsing/report_error/  
  Submit the flagged download URL (e.g. `https://handraw-style.com/static/client/<tag>/handraw-windows-amd64.zip`).
- **Google Search Console**:  
  Verify `handraw-style.com` under *Security & Manual Actions → Security issues*.
- **Microsoft Defender / SmartScreen submission**:  
  https://www.microsoft.com/en-us/wdsi/filesubmission  
  Choose **Software developer** and upload `handraw-windows-amd64.exe`.

# macOS Code Signing & Notarization Guide

On Apple Silicon Macs (M1–M6+) running macOS 15 Sequoia / macOS 26 Tahoe, Gatekeeper strictly checks app bundle signatures (`_CodeSignature/CodeResources`) on any `.app` downloaded from a browser (`com.apple.quarantine`).

## 1. Default Behavior (No Apple Developer Cert Yet)

`.github/workflows/release.yml` always seals the entire `手绘风.app` bundle (including `Info.plist`, icon, and bundled `gallery-thumbs.zip`) with verified ad-hoc signing (`codesign --force --deep --sign -` + `codesign --verify --deep --strict`).

However, because an ad-hoc bundle is **not notarized by Apple**, macOS 15+ / 26 Gatekeeper will still block the first launch of a browser-downloaded copy. Users can open it cleanly via **either**:

1. **System Settings** (macOS 15+ / 26):
   - Try opening `手绘风.app` once → dismiss the prompt → open **系统设置 → 隐私与安全性** → scroll to the bottom → click **仍要打开** (*Open Anyway*).
2. **One-line Terminal command** (works even when macOS displays「已损坏，无法打开」):
   ```bash
   xattr -dr com.apple.quarantine /Applications/手绘风.app
   ```
   (Ensure Apple Silicon M1–M6 Macs download **`handraw-darwin-arm64.zip`**, not `amd64`.)

Once opened, in-app self-updates automatically strip `com.apple.quarantine` after replacing the `.app` bundle.

## 2. Zero-Prompt Distribution (Apple Developer ID + Notarization)

To allow any Mac user (including M-series / M6 on macOS 15/26) to double-click and open with **zero Gatekeeper prompts**, configure an Apple Developer Program account (USD \$99/year) and add the following repository **Secrets** in `yang0/handraw-client`:

| Secret Name | Description |
| --- | --- |
| `APPLE_SIGN_CERT_P12_BASE64` | Base64-encoded `.p12` exported from Keychain Access containing your **Developer ID Application** certificate + private key |
| `APPLE_SIGN_CERT_PASSWORD` | Export password for the `.p12` file |
| `APPLE_SIGN_IDENTITY` | Exact signing identity string, e.g. `Developer ID Application: Your Name (TEAMID1234)` |
| `APPLE_NOTARY_APPLE_ID` | Apple ID email registered with your Apple Developer team |
| `APPLE_NOTARY_PASSWORD` | App-specific password generated at https://appleid.apple.com |
| `APPLE_TEAM_ID` | 10-character Apple Developer Team ID |

When the signing secrets are present, `.github/workflows/release.yml` automatically:
1. Signs `手绘风.app` with Hardened Runtime (`--options runtime --timestamp`) and `packaging/macos/entitlements.plist`;
2. Submits to Apple Notary Service (`xcrun notarytool submit --wait`);
3. Staples the notarization ticket (`xcrun stapler staple`) and verifies Gatekeeper acceptance via `spctl --assess --type execute`.

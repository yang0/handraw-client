#!/usr/bin/env python3
"""Mirror a signed handraw-client release and its artifacts to AtomGit Releases (#960).

Usage:
    ATOMGIT_TOKEN=<token> python3 tools/mirror-atomgit.py <tag> <artifacts_dir> [notes_file]

Notes:
    - Uses AtomGit / GitCode v5 API (https://api.atomgit.com/api/v5).
    - AtomGit's built-in Pull Mirror from GitHub handles git commits/tags;
      this script mirrors Release metadata and signed binary attachments when
      ATOMGIT_TOKEN is configured.
    - Release attachments use AtomGit / GitCode's 2-step pre-signed upload flow:
        1) GET /repos/{owner}/{repo}/releases/{tag}/upload_url?file_name={name}
        2) PUT <url> with the returned headers and raw file body
    - Idempotent: if the tag already has an AtomGit Release, its metadata is
      updated and existing attachments matching uploaded filenames are deleted
      before re-uploading.
    - Binaries are uploaded first and integrity manifests (SHA256SUMS /
      SHA256SUMS.sig) last (#906).
    - Tokens and pre-signed header values are passed to curl via stdin (-K -)
      so credentials never appear in process command-line arguments (#177).
"""
from __future__ import annotations

import json
import os
import subprocess
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path
from typing import Any

API_BASE = "https://api.atomgit.com/api/v5"


def _scrub(text: str, *secrets: str) -> str:
    out = text or ""
    for s in secrets:
        if s:
            out = out.replace(s, "***")
    return out


def _api(method: str, path: str, token: str, payload: dict[str, Any] | None = None) -> tuple[int, Any]:
    url = f"{API_BASE}{path}"
    data = None
    headers = {
        "User-Agent": "handraw-release-mirror/1.0",
        "Accept": "application/json",
        "Authorization": f"Bearer {token}",
    }
    if payload is not None:
        data = json.dumps(payload, ensure_ascii=False).encode("utf-8")
        headers["Content-Type"] = "application/json; charset=utf-8"
    req = urllib.request.Request(url, data=data, headers=headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=60) as resp:
            raw = resp.read().decode("utf-8", errors="replace")
            return resp.status, (json.loads(raw) if raw.strip() else {})
    except urllib.error.HTTPError as exc:
        raw = exc.read().decode("utf-8", errors="replace")
        try:
            parsed = json.loads(raw) if raw.strip() else {}
        except Exception:
            parsed = {"raw": _scrub(raw[:300], token)}
        return exc.code, parsed


def _curl_escape(val: str) -> str:
    return val.replace("\\", "\\\\").replace('"', '\\"').replace("\r", "").replace("\n", "")


def _upload_attachment(
    owner: str,
    repo: str,
    tag: str,
    token: str,
    file_path: Path,
    old_attach_ids: list[str] | None = None,
) -> None:
    esc_tag = urllib.parse.quote(tag, safe="")
    esc_name = urllib.parse.quote(file_path.name, safe="")
    for attempt in range(1, 4):
        t0 = time.monotonic()
        u_status, u_info = _api(
            "GET",
            f"/repos/{owner}/{repo}/releases/{esc_tag}/upload_url?file_name={esc_name}",
            token,
        )
        upload_url = ""
        upload_headers: dict[str, Any] = {}
        if u_status == 200 and isinstance(u_info, dict):
            upload_url = str(u_info.get("url") or u_info.get("upload_url") or "").strip()
            raw_hdrs = u_info.get("headers")
            if isinstance(raw_hdrs, dict):
                upload_headers = raw_hdrs
        if not upload_url:
            detail = _scrub(json.dumps(u_info, ensure_ascii=False)[:300], token)
            print(
                f"  -> attempt {attempt}/3 failed getting upload_url for {file_path.name} "
                f"(status={u_status}): {detail}",
                flush=True,
            )
            if attempt == 3:
                raise RuntimeError(f"upload_url for {file_path.name} failed ({u_status}): {detail}")
            time.sleep(3 * attempt)
            continue

        # Only delete existing matching attachments AFTER obtaining a valid pre-signed
        # upload_url so an API/permission error never wipes live release assets.
        if old_attach_ids:
            for att_id in list(old_attach_ids):
                esc_id = urllib.parse.quote(att_id, safe="")
                d_status, d_resp = _api(
                    "DELETE",
                    f"/repos/{owner}/{repo}/releases/{esc_tag}/attach_files/{esc_id}",
                    token,
                )
                if d_status not in (200, 204, 404):
                    detail = _scrub(json.dumps(d_resp, ensure_ascii=False)[:300], token)
                    raise RuntimeError(f"delete existing attachment {file_path.name} ({att_id}) failed ({d_status}): {detail}")
            old_attach_ids.clear()

        cfg_lines = [f'url = "{_curl_escape(upload_url)}"']
        has_content_type = False
        for k, v in upload_headers.items():
            key = str(k).strip()
            if not key or v is None:
                continue
            if key.lower() == "content-type":
                has_content_type = True
            if key.lower() == "host":
                continue
            cfg_lines.append(f'header = "{_curl_escape(key)}: {_curl_escape(str(v))}"')
        if not has_content_type:
            cfg_lines.append('header = "Content-Type: application/octet-stream"')
        curl_cfg = "\n".join(cfg_lines) + "\n"

        proc = subprocess.run(
            [
                "curl",
                "-fsS",
                "--http1.1",
                "-H",
                "Expect:",
                "--connect-timeout",
                "30",
                "--speed-limit",
                "10240",
                "--speed-time",
                "45",
                "--max-time",
                "300",
                "-K",
                "-",
                "-T",
                str(file_path),
            ],
            input=curl_cfg,
            capture_output=True,
            text=True,
        )
        elapsed = time.monotonic() - t0
        if proc.returncode == 0:
            print(f"  -> uploaded {file_path.name} in {elapsed:.1f}s", flush=True)
            return
        err_msg = _scrub((proc.stderr or proc.stdout or "").strip(), token, upload_url)
        print(
            f"  -> attempt {attempt}/3 failed PUT for {file_path.name} after {elapsed:.1f}s "
            f"(rc={proc.returncode}): {err_msg[:300]}",
            flush=True,
        )
        if attempt == 3:
            raise RuntimeError(f"upload {file_path.name} failed (rc={proc.returncode}): {err_msg[:400]}")
        time.sleep(3 * attempt)


def main() -> int:
    token = os.environ.get("ATOMGIT_TOKEN", "").strip()
    if not token:
        print("ATOMGIT_TOKEN is not set; skipping AtomGit release mirror.")
        return 0
    if len(sys.argv) < 3:
        print("usage: mirror-atomgit.py <tag> <artifacts_dir> [notes_file]", file=sys.stderr)
        return 2

    tag = sys.argv[1].strip()
    art_dir = Path(sys.argv[2])
    notes = ""
    if len(sys.argv) >= 4 and Path(sys.argv[3]).is_file():
        notes = Path(sys.argv[3]).read_text(encoding="utf-8", errors="replace").strip()
    if not notes:
        notes = f"手绘风桌面客户端 {tag}"

    owner = os.environ.get("ATOMGIT_OWNER", "yang0").strip() or "yang0"
    repo = os.environ.get("ATOMGIT_REPO", "handraw-client").strip() or "handraw-client"

    # Upload binaries first and integrity manifests (SHA256SUMS / SHA256SUMS.sig) last (#906).
    files = sorted(
        (p for p in art_dir.iterdir() if p.is_file()),
        key=lambda p: (1 if p.name in ("SHA256SUMS", "SHA256SUMS.sig") else 0, p.stat().st_size, p.name),
    )
    if not files:
        raise RuntimeError(f"no artifacts found in {art_dir}")

    esc_tag = urllib.parse.quote(tag, safe="")
    status, existing = _api("GET", f"/repos/{owner}/{repo}/releases/tags/{esc_tag}", token)
    existing_by_name: dict[str, list[str]] = {}
    if status == 200 and isinstance(existing, dict) and existing.get("tag_name"):
        print(f"Updating existing AtomGit release {tag}", flush=True)
        p_status, p_resp = _api(
            "PATCH",
            f"/repos/{owner}/{repo}/releases/{esc_tag}",
            token,
            {"tag_name": tag, "name": f"手绘风 {tag}", "body": notes, "prerelease": False},
        )
        if p_status not in (200, 201, 204):
            detail = _scrub(json.dumps(p_resp, ensure_ascii=False)[:300], token)
            raise RuntimeError(f"update AtomGit release {tag} failed ({p_status}): {detail}")

        if isinstance(existing.get("assets"), list):
            for item in existing["assets"]:
                if isinstance(item, dict) and item.get("type") == "attach" and item.get("name") and item.get("id") is not None:
                    existing_by_name.setdefault(str(item["name"]), []).append(str(item["id"]))
    else:
        c_status, created = _api(
            "POST",
            f"/repos/{owner}/{repo}/releases",
            token,
            {
                "tag_name": tag,
                "name": f"手绘风 {tag}",
                "body": notes,
                "prerelease": False,
                "target_commitish": "main",
            },
        )
        if c_status not in (200, 201) or not isinstance(created, dict) or not created.get("tag_name"):
            detail = _scrub(json.dumps(created, ensure_ascii=False)[:300], token)
            raise RuntimeError(f"create AtomGit release failed ({c_status}): {detail}")
        print(f"Created AtomGit release {tag}", flush=True)

    for fp in files:
        print(f"Uploading {fp.name} ({fp.stat().st_size} bytes) to AtomGit release {tag}...", flush=True)
        _upload_attachment(owner, repo, tag, token, fp, existing_by_name.get(fp.name))

    print(f"AtomGit release mirror complete: https://atomgit.com/{owner}/{repo}/releases/tag/{tag}", flush=True)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())

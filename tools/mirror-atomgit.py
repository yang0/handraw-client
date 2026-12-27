#!/usr/bin/env python3
"""Mirror a signed handraw-client release and its artifacts to AtomGit Releases (#960).

Usage:
    ATOMGIT_TOKEN=<token> python3 tools/mirror-atomgit.py <tag> <artifacts_dir> [notes_file]

Notes:
    - Uses AtomGit / GitCode v5 API (https://api.atomgit.com/api/v5).
    - AtomGit's built-in Pull Mirror from GitHub handles git commits/tags;
      this script mirrors Release metadata and signed binary attachments when
      ATOMGIT_TOKEN is configured.
    - Idempotent: if the tag already has an AtomGit Release, its title/body are
      updated and existing attachments with matching names are replaced cleanly.
    - Binaries are uploaded first and integrity manifests (SHA256SUMS /
      SHA256SUMS.sig) last (#906).
    - Attachment upload uses curl stdin config (-K -) so the bearer token never
      appears in process command-line arguments (#177).
    - AtomGit's v5 attachment upload endpoint follows the GitCode v5 API schema
      (/repos/{owner}/{repo}/releases/{tag}/upload_file or
      /repos/{owner}/{repo}/releases/{id}/attach_files); verify against your
      account token permissions when enabling automated Action uploads.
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
            parsed = {"raw": raw[:300]}
        return exc.code, parsed


def _upload_attachment(owner: str, repo: str, release_id: int | str, token: str, file_path: Path) -> None:
    url = f"{API_BASE}/repos/{owner}/{repo}/releases/{release_id}/attach_files"
    # Pass the bearer token via curl stdin config (-K -) so it never appears in
    # process command-line arguments (#177).
    curl_cfg = f'header = "Authorization: Bearer {token}"\n'
    for attempt in range(1, 4):
        t0 = time.monotonic()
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
                "-X",
                "POST",
                url,
                "-F",
                f"file=@{file_path}",
            ],
            input=curl_cfg,
            capture_output=True,
            text=True,
        )
        elapsed = time.monotonic() - t0
        if proc.returncode == 0:
            print(f"  -> uploaded {file_path.name} in {elapsed:.1f}s", flush=True)
            return
        err_msg = (proc.stderr or proc.stdout or "").replace(token, "***").strip()
        print(
            f"  -> attempt {attempt}/3 failed for {file_path.name} after {elapsed:.1f}s "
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

    # Check if release already exists for this tag.
    esc_tag = urllib.parse.quote(tag, safe="")
    status, existing = _api("GET", f"/repos/{owner}/{repo}/releases/tags/{esc_tag}", token)
    release_ref: int | str
    existing_by_name: dict[str, list[int]] = {}
    if status == 200 and isinstance(existing, dict) and (existing.get("id") or existing.get("tag_name")):
        release_ref = int(existing["id"]) if existing.get("id") else str(existing["tag_name"])
        print(f"Updating existing AtomGit release ref={release_ref} for {tag}", flush=True)
        _api(
            "PATCH",
            f"/repos/{owner}/{repo}/releases/{release_ref}",
            token,
            {"tag_name": tag, "name": f"手绘风 {tag}", "body": notes, "prerelease": False},
        )
        # Collect ALL existing attachment IDs per filename so duplicates are deleted (#906).
        a_status, cur_att = _api("GET", f"/repos/{owner}/{repo}/releases/{release_ref}/attach_files?per_page=100", token)
        if a_status == 200 and isinstance(cur_att, list):
            for item in cur_att:
                if isinstance(item, dict) and item.get("name") and item.get("id"):
                    existing_by_name.setdefault(str(item["name"]), []).append(int(item["id"]))
        elif isinstance(existing.get("assets"), list):
            for item in existing["assets"]:
                if isinstance(item, dict) and item.get("type") == "attach" and item.get("name") and item.get("id"):
                    existing_by_name.setdefault(str(item["name"]), []).append(int(item["id"]))
        for fp in files:
            for att_id in existing_by_name.get(fp.name, []):
                _api("DELETE", f"/repos/{owner}/{repo}/releases/{release_ref}/attach_files/{att_id}", token)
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
        if c_status not in (200, 201) or not isinstance(created, dict) or not (created.get("id") or created.get("tag_name")):
            raise RuntimeError(f"create AtomGit release failed ({c_status}): {created}")
        release_ref = int(created["id"]) if created.get("id") else str(created["tag_name"])
        print(f"Created AtomGit release ref={release_ref} for {tag}", flush=True)

    for fp in files:
        print(f"Uploading {fp.name} ({fp.stat().st_size} bytes) to AtomGit release {release_ref}...", flush=True)
        _upload_attachment(owner, repo, release_ref, token, fp)

    print(f"AtomGit release mirror complete: https://atomgit.com/{owner}/{repo}/releases/tag/{tag}", flush=True)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())

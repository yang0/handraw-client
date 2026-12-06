#!/usr/bin/env python3
"""Build the pre-bundled Gallery 480px WebP thumbnail archive (gallery-thumbs.zip)
and incremental metadata manifest (gallery-thumbs.json) (#322).

Usage:
    python3 tools/build_gallery_thumbs.py \
        --src /srv/handraw/content/handraw-static/images \
        --out-dir /data/handraw/client-releases \
        --public-base https://handraw-style.com/static/client
"""
from __future__ import annotations

import argparse
import datetime as dt
import hashlib
import io
import json
import os
import sys
import zipfile
from pathlib import Path

from PIL import Image, ImageOps

INCLUDE_SUBDIRS = ("individual", "layouts", "colors", "tones")
ALLOWED_EXTS = {".webp", ".png", ".jpg", ".jpeg"}


def encode_thumb_webp(src_path: Path, max_width: int, quality: int) -> bytes:
    with Image.open(src_path) as im:
        im = ImageOps.exif_transpose(im)
        if im.mode not in ("RGB", "RGBA"):
            im = im.convert("RGBA" if "A" in im.getbands() else "RGB")
        w, h = im.size
        if max_width > 0 and w > max_width:
            new_h = max(1, round(h * (max_width / float(w))))
            im = im.resize((max_width, new_h), Image.Resampling.LANCZOS)
        buf = io.BytesIO()
        im.save(buf, format="WEBP", quality=quality, method=4)
        return buf.getvalue()


def collect_source_files(src_root: Path) -> list[tuple[str, Path]]:
    items: list[tuple[str, Path]] = []
    for sub in INCLUDE_SUBDIRS:
        sub_dir = src_root / sub
        if not sub_dir.is_dir():
            continue
        for p in sorted(sub_dir.rglob("*")):
            if not p.is_file() or p.suffix.lower() not in ALLOWED_EXTS:
                continue
            rel = "images/" + p.relative_to(src_root).as_posix()
            items.append((rel, p))
    items.sort(key=lambda x: x[0])
    return items


def build_pack(src_root: Path, out_dir: Path, public_base: str, version: str, max_width: int, quality: int) -> dict:
    files = collect_source_files(src_root)
    if not files:
        raise RuntimeError(f"no gallery images found under {src_root}")

    thumbs_dir = out_dir / "gallery-thumbs"
    thumbs_dir.mkdir(parents=True, exist_ok=True)
    # Ensure nginx / non-owner readers can always traverse gallery-thumbs/
    # regardless of the invoking user's umask (#372).
    os.chmod(thumbs_dir, 0o755)
    zip_name = f"gallery-thumbs-{version}.zip"
    zip_path = thumbs_dir / zip_name
    tmp_zip = thumbs_dir / f".{zip_name}.tmp"

    generated_at = dt.datetime.now(dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
    file_hashes: dict[str, str] = {}
    encoded_entries: list[tuple[str, bytes]] = []
    total_raw = 0

    for rel, src_path in files:
        data = encode_thumb_webp(src_path, max_width=max_width, quality=quality)
        digest = hashlib.sha256(data).hexdigest()[:16]
        file_hashes[rel] = digest
        encoded_entries.append((rel, data))
        total_raw += len(data)

    manifest = {
        "version": version,
        "generatedAt": generated_at,
        "width": max_width,
        "count": len(encoded_entries),
        "files": file_hashes,
    }
    manifest_bytes = json.dumps(manifest, ensure_ascii=False, separators=(",", ":")).encode("utf-8")

    # WebP is already compressed: use ZIP_STORED so runtime random reads cost
    # near-zero CPU (<0.2ms) while archive size stays virtually identical.
    with zipfile.ZipFile(tmp_zip, "w", compression=zipfile.ZIP_STORED) as zf:
        zi_meta = zipfile.ZipInfo("manifest.json", date_time=(2026, 1, 1, 0, 0, 0))
        zi_meta.compress_type = zipfile.ZIP_DEFLATED
        zf.writestr(zi_meta, manifest_bytes)
        for rel, data in encoded_entries:
            zi = zipfile.ZipInfo(rel, date_time=(2026, 1, 1, 0, 0, 0))
            zi.compress_type = zipfile.ZIP_STORED
            zf.writestr(zi, data)

    os.chmod(tmp_zip, 0o644)
    os.replace(tmp_zip, zip_path)

    zip_bytes = zip_path.read_bytes()
    zip_sha256 = hashlib.sha256(zip_bytes).hexdigest()
    zip_size = len(zip_bytes)

    pub_base = public_base.rstrip("/")
    rel_zip = f"gallery-thumbs/{zip_name}"
    meta = {
        "version": version,
        "generatedAt": generated_at,
        "width": max_width,
        "count": len(encoded_entries),
        "size": zip_size,
        "sha256": zip_sha256,
        "file": rel_zip,
        "url": f"{pub_base}/{rel_zip}",
        "files": file_hashes,
    }
    meta_path = out_dir / "gallery-thumbs.json"
    tmp_meta = out_dir / ".gallery-thumbs.json.tmp"
    tmp_meta.write_text(json.dumps(meta, ensure_ascii=False, separators=(",", ":")) + "\n", encoding="utf-8")
    os.chmod(tmp_meta, 0o644)
    os.replace(tmp_meta, meta_path)

    print(
        f"Built {zip_path} ({len(encoded_entries)} images, raw={total_raw/1024/1024:.2f} MiB, "
        f"zip={zip_size/1024/1024:.2f} MiB, sha256={zip_sha256[:16]}...)",
        flush=True,
    )
    return meta


def main() -> int:
    ap = argparse.ArgumentParser(description="Build gallery-thumbs.zip baseline pack")
    ap.add_argument("--src", required=True, help="Source images directory (containing individual/, layouts/, colors/, tones/)")
    ap.add_argument("--out-dir", required=True, help="Output directory (e.g. /data/handraw/client-releases)")
    ap.add_argument("--public-base", default="https://handraw-style.com/static/client", help="Public URL base for static client assets")
    ap.add_argument("--version", default=dt.datetime.now(dt.timezone.utc).strftime("%Y.%m.%d.1"), help="Monotonic pack version")
    ap.add_argument("--width", type=int, default=480, help="Maximum thumbnail width in pixels")
    ap.add_argument("--quality", type=int, default=72, help="WebP quality (1-100)")
    args = ap.parse_args()
    build_pack(Path(args.src), Path(args.out_dir), args.public_base, args.version, args.width, args.quality)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())

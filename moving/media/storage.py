"""Path-safe local filesystem storage under MEDIA_DIR."""

from __future__ import annotations

import re
import shutil
import time
import uuid
from datetime import UTC, datetime
from pathlib import Path

SUBDIRS = ("originals", "medium", "thumbs", "keyframes", "chunks")
_UPLOAD_ID_RE = re.compile(r"^[a-f0-9]{32}$")


class MediaStorage:
    """Manages media file paths safely confined within MEDIA_DIR."""

    def __init__(self, root: Path) -> None:
        self.root = root.resolve()

    def ensure_dirs(self) -> None:
        self.root.mkdir(parents=True, exist_ok=True)
        for sub in SUBDIRS:
            (self.root / sub).mkdir(parents=True, exist_ok=True)

    def new_rel_path(self, subdir: str, ext: str) -> str:
        if subdir not in SUBDIRS:
            raise ValueError(f"Invalid media subdir: {subdir}")
        clean_ext = ext.lower().lstrip(".")
        if not clean_ext.isalnum() or len(clean_ext) > 8:
            clean_ext = "bin"
        day = datetime.now(UTC).strftime("%Y/%m/%d")
        rel = f"{subdir}/{day}/{uuid.uuid4().hex}.{clean_ext}"
        full = self.resolve_rel(rel)
        full.parent.mkdir(parents=True, exist_ok=True)
        return rel

    def resolve_rel(self, rel_path: str) -> Path:
        candidate = (self.root / rel_path).resolve()
        if candidate == self.root or self.root not in candidate.parents:
            raise ValueError("Path escapes MEDIA_DIR")
        return candidate

    def chunk_session_dir(self, upload_id: str) -> Path:
        if not _UPLOAD_ID_RE.fullmatch(upload_id):
            raise ValueError("Invalid upload session ID")
        return self.resolve_rel(f"chunks/{upload_id}")

    def cleanup_stale_chunks(self, *, max_age_seconds: int = 6 * 3600) -> None:
        chunks_root = self.root / "chunks"
        if not chunks_root.is_dir():
            return
        cutoff = time.time() - max_age_seconds
        for child in chunks_root.iterdir():
            if not child.is_dir():
                continue
            try:
                if child.stat().st_mtime < cutoff:
                    shutil.rmtree(child, ignore_errors=True)
            except OSError:
                continue

    def delete_rel(self, rel_path: str | None) -> None:
        if not rel_path:
            return
        try:
            full = self.resolve_rel(rel_path)
            if full.is_file():
                full.unlink()
        except ValueError:
            return

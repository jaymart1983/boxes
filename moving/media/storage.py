"""Path-safe local filesystem storage under MEDIA_DIR."""

from __future__ import annotations

import uuid
from datetime import UTC, datetime
from pathlib import Path

SUBDIRS = ("originals", "medium", "thumbs", "keyframes")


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

    def delete_rel(self, rel_path: str | None) -> None:
        if not rel_path:
            return
        try:
            full = self.resolve_rel(rel_path)
            if full.is_file():
                full.unlink()
        except ValueError:
            return

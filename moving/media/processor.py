"""Image resize/thumbnailing, ffmpeg video keyframe extraction, and labeled contact sheets."""

from __future__ import annotations

import io
import json
import logging
import shutil
import subprocess
from dataclasses import dataclass
from pathlib import Path

from PIL import Image, ImageDraw, ImageFont, ImageOps

from moving.media.storage import MediaStorage

log = logging.getLogger("moving.media")

MEDIUM_MAX_DIM = 1280
THUMB_MAX_DIM = 400
MAX_VIDEO_KEYFRAMES = 10


@dataclass(frozen=True)
class ProcessedPhoto:
    rel_path: str
    medium_path: str
    thumb_path: str
    mime_type: str
    byte_size: int
    width: int
    height: int


@dataclass(frozen=True)
class ExtractedKeyframe:
    frame_index: int
    timestamp_sec: float
    rel_path: str
    thumb_path: str


@dataclass(frozen=True)
class ProcessedVideo:
    rel_path: str
    medium_path: str | None
    thumb_path: str | None
    mime_type: str
    byte_size: int
    duration_sec: float | None
    width: int | None
    height: int | None
    keyframes: tuple[ExtractedKeyframe, ...]


def _save_jpeg_variant(img: Image.Image, target: Path, *, max_dim: int, quality: int) -> None:
    copy = img.copy()
    copy.thumbnail((max_dim, max_dim), Image.Resampling.LANCZOS)
    if copy.mode not in ("RGB", "L"):
        copy = copy.convert("RGB")
    target.parent.mkdir(parents=True, exist_ok=True)
    copy.save(target, format="JPEG", quality=quality, optimize=True)


def process_photo_bytes(
    storage: MediaStorage,
    raw_bytes: bytes,
    *,
    fallback_ext: str = "jpg",
) -> ProcessedPhoto:
    """Validate an image with Pillow, apply EXIF orientation, and store original + medium + thumb."""
    storage.ensure_dirs()
    with Image.open(io.BytesIO(raw_bytes)) as opened:
        fmt = (opened.format or "JPEG").upper()
        oriented = ImageOps.exif_transpose(opened)
        width, height = oriented.size

        ext_map = {"JPEG": "jpg", "PNG": "png", "WEBP": "webp", "GIF": "gif"}
        mime_map = {
            "JPEG": "image/jpeg",
            "PNG": "image/png",
            "WEBP": "image/webp",
            "GIF": "image/gif",
        }
        ext = ext_map.get(fmt, fallback_ext)
        mime_type = mime_map.get(fmt, "image/jpeg")

        orig_rel = storage.new_rel_path("originals", ext)
        orig_full = storage.resolve_rel(orig_rel)
        orig_full.write_bytes(raw_bytes)

        medium_rel = storage.new_rel_path("medium", "jpg")
        _save_jpeg_variant(oriented, storage.resolve_rel(medium_rel), max_dim=MEDIUM_MAX_DIM, quality=84)

        thumb_rel = storage.new_rel_path("thumbs", "jpg")
        _save_jpeg_variant(oriented, storage.resolve_rel(thumb_rel), max_dim=THUMB_MAX_DIM, quality=78)

    return ProcessedPhoto(
        rel_path=orig_rel,
        medium_path=medium_rel,
        thumb_path=thumb_rel,
        mime_type=mime_type,
        byte_size=len(raw_bytes),
        width=width,
        height=height,
    )


def _probe_video(path: Path) -> tuple[float | None, int | None, int | None]:
    ffprobe = shutil.which("ffprobe")
    if not ffprobe:
        return None, None, None
    try:
        proc = subprocess.run(  # noqa: S603
            [
                ffprobe,
                "-v",
                "error",
                "-print_format",
                "json",
                "-show_format",
                "-show_streams",
                str(path),
            ],
            capture_output=True,
            text=True,
            timeout=20,
            check=False,
        )
        if proc.returncode != 0:
            return None, None, None
        info = json.loads(proc.stdout or "{}")
        duration = None
        fmt_dur = (info.get("format") or {}).get("duration")
        if fmt_dur is not None:
            try:
                duration = float(fmt_dur)
            except (TypeError, ValueError):
                duration = None
        width = height = None
        for stream in info.get("streams") or []:
            if stream.get("codec_type") == "video":
                width = int(stream["width"]) if stream.get("width") else None
                height = int(stream["height"]) if stream.get("height") else None
                break
        return duration, width, height
    except Exception as exc:  # noqa: BLE001
        log.warning("ffprobe failed: %s", exc)
        return None, None, None


def _extract_frame(ffmpeg_bin: str, video_path: Path, timestamp_sec: float, out_path: Path) -> bool:
    out_path.parent.mkdir(parents=True, exist_ok=True)
    proc = subprocess.run(  # noqa: S603
        [
            ffmpeg_bin,
            "-y",
            "-ss",
            f"{max(0.0, timestamp_sec):.2f}",
            "-i",
            str(video_path),
            "-frames:v",
            "1",
            "-vf",
            f"scale='min({MEDIUM_MAX_DIM},iw)':-2",
            "-q:v",
            "4",
            str(out_path),
        ],
        capture_output=True,
        timeout=30,
        check=False,
    )
    return proc.returncode == 0 and out_path.is_file() and out_path.stat().st_size > 0


ARCHIVAL_VIDEO_SHRINK_BYTES = 40 * 1024 * 1024


def _transcode_archival_mp4(ffmpeg_bin: str, src_path: Path, dst_path: Path) -> bool:
    """Shrink oversized raw phone videos (>40MB) into a crisp faststart MP4 for lean storage and quick playback."""
    dst_path.parent.mkdir(parents=True, exist_ok=True)
    try:
        proc = subprocess.run(  # noqa: S603
            [
                ffmpeg_bin,
                "-y",
                "-i",
                str(src_path),
                "-vf",
                "scale='min(1280,iw)':-2",
                "-r",
                "30",
                "-c:v",
                "libx264",
                "-preset",
                "veryfast",
                "-crf",
                "26",
                "-pix_fmt",
                "yuv420p",
                "-c:a",
                "aac",
                "-b:a",
                "96k",
                "-movflags",
                "+faststart",
                str(dst_path),
            ],
            capture_output=True,
            timeout=600,
            check=False,
        )
        return proc.returncode == 0 and dst_path.is_file() and dst_path.stat().st_size > 0
    except Exception as exc:  # noqa: BLE001
        log.warning("Archival video shrink failed, keeping original: %s", exc)
        return False


def process_video_file(
    storage: MediaStorage,
    src_path: Path,
    *,
    mime_type: str = "video/mp4",
    ext: str = "mp4",
) -> ProcessedVideo:
    """Store video into MEDIA_DIR (shrinking >40MB raw phone clips via ffmpeg) and extract keyframes."""
    storage.ensure_dirs()
    ffmpeg_bin = shutil.which("ffmpeg")
    src_size = src_path.stat().st_size

    saved_mime = mime_type or "video/mp4"
    orig_rel: str | None = None
    orig_full: Path | None = None

    if ffmpeg_bin and src_size > ARCHIVAL_VIDEO_SHRINK_BYTES:
        candidate_rel = storage.new_rel_path("originals", "mp4")
        candidate_full = storage.resolve_rel(candidate_rel)
        if _transcode_archival_mp4(ffmpeg_bin, src_path, candidate_full) and candidate_full.stat().st_size < src_size:
            orig_rel = candidate_rel
            orig_full = candidate_full
            saved_mime = "video/mp4"
        else:
            storage.delete_rel(candidate_rel)

    if orig_rel is None or orig_full is None:
        orig_rel = storage.new_rel_path("originals", ext)
        orig_full = storage.resolve_rel(orig_rel)
        shutil.copyfile(src_path, orig_full)

    byte_size = orig_full.stat().st_size
    duration, width, height = _probe_video(orig_full)
    keyframes: list[ExtractedKeyframe] = []
    medium_rel: str | None = None
    thumb_rel: str | None = None

    if ffmpeg_bin:
        if duration and duration > 0.5:
            count = min(MAX_VIDEO_KEYFRAMES, max(1, int(duration // 2) + 1))
            if count == 1:
                timestamps = [min(0.5, duration / 2)]
            else:
                step = duration / count
                timestamps = [round(i * step + min(0.25, step / 4), 2) for i in range(count)]
        else:
            timestamps = [0.0]

        for idx, ts in enumerate(timestamps):
            kf_rel = storage.new_rel_path("keyframes", "jpg")
            kf_full = storage.resolve_rel(kf_rel)
            if not _extract_frame(ffmpeg_bin, orig_full, ts, kf_full):
                continue
            kf_thumb_rel = storage.new_rel_path("thumbs", "jpg")
            with Image.open(kf_full) as frame_img:
                _save_jpeg_variant(frame_img, storage.resolve_rel(kf_thumb_rel), max_dim=THUMB_MAX_DIM, quality=76)
            keyframes.append(
                ExtractedKeyframe(
                    frame_index=idx,
                    timestamp_sec=ts,
                    rel_path=kf_rel,
                    thumb_path=kf_thumb_rel,
                )
            )
            if idx == 0:
                medium_rel = kf_rel
                thumb_rel = kf_thumb_rel

    return ProcessedVideo(
        rel_path=orig_rel,
        medium_path=medium_rel,
        thumb_path=thumb_rel,
        mime_type=saved_mime,
        byte_size=byte_size,
        duration_sec=duration,
        width=width,
        height=height,
        keyframes=tuple(keyframes),
    )


def build_contact_sheet(
    tiles: list[tuple[Path, str]],
    *,
    tile_size: int = 380,
    columns: int = 3,
) -> bytes:
    """Stitch up to 9 labeled images into one JPEG contact sheet for fast AI visual inspection."""
    if not tiles:
        raise ValueError("No tiles supplied for contact sheet")
    limited = tiles[:9]
    cols = min(columns, len(limited))
    rows = (len(limited) + cols - 1) // cols
    banner_h = 34
    pad = 8
    cell_w = tile_size
    cell_h = tile_size + banner_h

    canvas_w = cols * cell_w + (cols + 1) * pad
    canvas_h = rows * cell_h + (rows + 1) * pad
    sheet = Image.new("RGB", (canvas_w, canvas_h), color=(20, 24, 33))
    draw = ImageDraw.Draw(sheet)
    font = ImageFont.load_default()

    for idx, (img_path, label) in enumerate(limited):
        r, c = divmod(idx, cols)
        x = pad + c * (cell_w + pad)
        y = pad + r * (cell_h + pad)

        # High-contrast label header
        draw.rectangle([x, y, x + cell_w, y + banner_h], fill=(15, 23, 42))
        draw.text((x + 10, y + 10), label[:42], fill=(248, 250, 252), font=font)

        # Fit image into square tile without cropping edges off (so corner items stay visible!)
        tile_box = Image.new("RGB", (cell_w, tile_size), color=(30, 41, 59))
        try:
            with Image.open(img_path) as im:
                im = ImageOps.exif_transpose(im).convert("RGB")
                im.thumbnail((cell_w, tile_size), Image.Resampling.LANCZOS)
                ox = (cell_w - im.width) // 2
                oy = (tile_size - im.height) // 2
                tile_box.paste(im, (ox, oy))
        except Exception as exc:  # noqa: BLE001
            log.warning("Contact sheet failed to open %s: %s", img_path, exc)
            td = ImageDraw.Draw(tile_box)
            td.text((20, tile_size // 2), "Image unavailable", fill=(248, 113, 113), font=font)

        sheet.paste(tile_box, (x, y + banner_h))

    out = io.BytesIO()
    sheet.save(out, format="JPEG", quality=82, optimize=True)
    return out.getvalue()

"""Pytest fixtures backed by a live PostgreSQL 16 database."""

from __future__ import annotations

import io
import os
import subprocess
from collections.abc import Iterator
from pathlib import Path
from typing import Any

import psycopg
import pytest
from fastapi.testclient import TestClient
from PIL import Image

from moving.auth.google_oidc import GoogleOidcClient
from moving.config import Settings
from moving.main import create_app

REPO_ROOT = Path(__file__).resolve().parent.parent
MIGRATIONS_DIR = REPO_ROOT / "db" / "migrations"
DEFAULT_TEST_DB = "postgres://moving:testpassword@127.0.0.1:5439/moving_test"


def _extract_up_sql(path: Path) -> str:
    text = path.read_text(encoding="utf-8")
    if "-- migrate:down" in text:
        text = text.split("-- migrate:down", 1)[0]
    return text


@pytest.fixture(scope="session")
def test_db_url() -> str:
    url = os.environ.get("TEST_DATABASE_URL") or DEFAULT_TEST_DB
    with psycopg.connect(url, autocommit=True) as conn:
        with conn.cursor() as cur:
            cur.execute("DROP SCHEMA public CASCADE; CREATE SCHEMA public;")
            for migration in sorted(MIGRATIONS_DIR.glob("*.sql")):
                cur.execute(_extract_up_sql(migration))
    return url


@pytest.fixture(autouse=True)
def clean_tables(test_db_url: str) -> None:
    with psycopg.connect(test_db_url, autocommit=True) as conn:
        with conn.cursor() as cur:
            cur.execute(
                """
                TRUNCATE TABLE
                    audit_log, ingest_watermark, upload_ticket,
                    location_photo_box_tag, media_keyframe, media_asset,
                    disposition_item, box_item, box, storage_location,
                    personal_access_token, oauth_token, oauth_code, oauth_client,
                    oidc_tx, user_session, app_user
                RESTART IDENTITY CASCADE
                """
            )


class FakeGoogleOidcClient(GoogleOidcClient):
    """Test double that verifies real state/nonce/PKCE transactions while mocking Google HTTP calls."""

    def __init__(self, settings: Settings) -> None:
        super().__init__(settings)
        self.next_claims: dict[str, Any] = {}
        self.last_nonce: str = ""

    def start_authorization(self, db, *, next_path: str | None) -> str:
        url = super().start_authorization(db, next_path=next_path)
        from urllib.parse import parse_qs, urlsplit

        qs = parse_qs(urlsplit(url).query)
        self.last_nonce = qs["nonce"][0]
        return url

    async def exchange_code(self, code: str, code_verifier: str) -> dict[str, Any]:
        return {"id_token": f"fake-token:{code}:{code_verifier}"}

    def verify_id_token(self, id_token: str) -> dict[str, Any]:
        claims = dict(self.next_claims)
        claims.setdefault("nonce", self.last_nonce)
        claims.setdefault("email_verified", True)
        return claims


@pytest.fixture()
def settings(test_db_url: str, tmp_path: Path) -> Settings:
    return Settings(
        database_url=test_db_url,
        public_origin="http://127.0.0.1:8000",
        session_key="test-session-key-at-least-32-bytes-long-abc123",
        google_client_id="test-google-client-id.apps.googleusercontent.com",
        google_client_secret="test-google-client-secret",
        allowed_emails=frozenset({"alice@example.com", "bob@example.com"}),
        admin_emails=frozenset({"alice@example.com"}),
        session_days=60,
        media_dir=tmp_path / "media",
        web_dir=tmp_path / "no-web",
        app_name="Moving Manager",
        app_short_name="Boxes",
        dev_login_enabled=True,
        max_upload_bytes=20 * 1024 * 1024,
    )


@pytest.fixture()
def oidc_fake(settings: Settings) -> FakeGoogleOidcClient:
    return FakeGoogleOidcClient(settings)


@pytest.fixture()
def client(settings: Settings, oidc_fake: FakeGoogleOidcClient) -> Iterator[TestClient]:
    app = create_app(settings, oidc_client=oidc_fake)
    with TestClient(app, base_url="http://127.0.0.1:8000") as tc:
        yield tc


@pytest.fixture()
def authed_client(client: TestClient) -> TestClient:
    resp = client.post(
        "/api/auth/dev-login",
        json={"email": "alice@example.com", "display_name": "Alice"},
        headers={"Origin": "http://127.0.0.1:8000"},
    )
    assert resp.status_code == 200
    client.headers.update({"Origin": "http://127.0.0.1:8000"})
    return client


def make_test_jpeg(color: tuple[int, int, int] = (34, 139, 34), size: tuple[int, int] = (640, 480)) -> bytes:
    img = Image.new("RGB", size, color=color)
    buf = io.BytesIO()
    img.save(buf, format="JPEG", quality=85)
    return buf.getvalue()


def make_test_mp4(tmp_path: Path, seconds: int = 3) -> bytes:
    out = tmp_path / "sample.mp4"
    proc = subprocess.run(
        [
            "ffmpeg",
            "-y",
            "-f",
            "lavfi",
            "-i",
            f"testsrc=duration={seconds}:size=320x240:rate=10",
            "-c:v",
            "libx264",
            "-pix_fmt",
            "yuv420p",
            str(out),
        ],
        capture_output=True,
        check=True,
    )
    assert proc.returncode == 0
    return out.read_bytes()

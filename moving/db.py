"""PostgreSQL connection pool helpers."""

from __future__ import annotations

from collections.abc import Iterator
from contextlib import contextmanager
from typing import Any

from psycopg import Connection
from psycopg.rows import dict_row
from psycopg.types.json import Jsonb
from psycopg_pool import ConnectionPool


class Database:
    """Thin wrapper over psycopg ConnectionPool using dict rows."""

    def __init__(self, database_url: str, *, min_size: int = 2, max_size: int = 12) -> None:
        self._pool = ConnectionPool(
            conninfo=database_url,
            min_size=min_size,
            max_size=max_size,
            kwargs={"row_factory": dict_row, "autocommit": False},
            open=False,
        )

    def open(self) -> None:
        self._pool.open(wait=True)

    def close(self) -> None:
        self._pool.close()

    @contextmanager
    def connection(self) -> Iterator[Connection[dict[str, Any]]]:
        with self._pool.connection() as conn:
            yield conn

    def fetch_one(self, query: str, params: tuple[Any, ...] | dict[str, Any] = ()) -> dict[str, Any] | None:
        with self.connection() as conn:
            with conn.cursor() as cur:
                cur.execute(query, params)
                row = cur.fetchone()
            conn.commit()
            return row

    def fetch_all(self, query: str, params: tuple[Any, ...] | dict[str, Any] = ()) -> list[dict[str, Any]]:
        with self.connection() as conn:
            with conn.cursor() as cur:
                cur.execute(query, params)
                rows = cur.fetchall()
            conn.commit()
            return list(rows)

    def execute(self, query: str, params: tuple[Any, ...] | dict[str, Any] = ()) -> int:
        with self.connection() as conn:
            with conn.cursor() as cur:
                cur.execute(query, params)
                count = cur.rowcount
            conn.commit()
            return count

    def audit(
        self,
        actor_type: str,
        actor_id: str,
        action: str,
        detail: dict[str, Any] | None = None,
    ) -> None:
        self.execute(
            "INSERT INTO audit_log (actor_type, actor_id, action, detail) VALUES (%s, %s, %s, %s)",
            (actor_type, actor_id, action, Jsonb(detail or {})),
        )

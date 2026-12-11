"""
Locust load and end-to-end user-journey test suite for Music Jam.

Covers:
  - Room lifecycle: genre discovery, creating rooms ("Any" + AI-moderated genres),
    joining rooms via room UUID, and host room rotation.
  - Host music playback: polling queue, finishing songs (DELETE /api/room/queue),
    manual host skipping & YouTube embed-error auto-skipping (POST /api/room/skip),
    including 409 Conflict concurrency handling.
  - Quota-safe AI moderation: submitting a curated 8-track pool of 11-char YouTube
    videoIds (cached for 30m by musicjam-youtube /lookup and musicjam-llm) without
    draining the 100-searches/day YouTube search.list quota, plus host review
    approvals/rejections and block overrides (POST /api/room/requests/decision).
  - Room moderation (kick flow): host fetching members (GET /api/room/getRoomMembers),
    kicking guests (DELETE /api/room/removeRoomMember), guest detection of 401
    kick state, and 403 Forbidden role-boundary checks on host-only endpoints.
  - Reconnection & offline recovery: simulating dropped connections via /offline.html,
    /api/genres, and /healthz probes, restoring HttpOnly userId session cookies via
    GET /api/session, idempotent same-cookie re-joins, and cleared-cookie recovery.

Environment variables (all optional):
  - LOCUST_AI_GENRE_RATIO   Float 0.0..1.0 (default: 0.5). Fraction of created rooms
                            that use an AI-filtered genre instead of "Any".
                            Set to 0 for 100% zero-YouTube-quota runs.
  - LOCUST_YT_SEARCH_MAX    Int >= 0 (default: 0). Hard process-wide cap on live
                            GET /api/youtube/search calls (100 quota units each).
  - LOCUST_LOAD_STATIC      "1" or "0" (default: "1"). Also fetch HTML/CSS/JS pages
                            to simulate real browser traffic through Nginx.
  - LOCUST_KICK_PROBABILITY Float 0.0..1.0 (default: 0.35). Chance a host kicks a
                            random guest during a member-moderation task.
  - LOCUST_CONNECT_TIMEOUT  Float > 0 (default: 2.0). Socket connect timeout in seconds.
  - LOCUST_READ_TIMEOUT     Float > 0 (default: 5.0). Socket read timeout in seconds.
  - LOCUST_TASK_RPS         Float >= 0 (default: 0). Target tasks/sec per user via
                            constant_throughput. Set to 0 for no wait time (constant(0)),
                            removing closed-loop sleep self-throttling.
  - LOCUST_POOL_CONCURRENCY Int >= 0 (default: 1024). Shared FastHttpUser TCP connection
                            pool size per worker process. Set to 0 for per-user pools.
  - LOCUST_DNS_CACHE_TTL    Float >= 0 (default: 60.0). Seconds to cache resolved host
                            addresses per worker, preventing gevent getaddrinfo queueing.
  - LOCUST_DISABLE_IPV6     "1" or "0" (default: "1"). Prefer IPv4 resolution (avoids
                            failed ::1 connect attempts against IPv4-only Docker ports).

Usage examples:
  # Web UI (http://localhost:8089) targeting http://127.0.0.1:8000 across 8 workers:
  locust -f tests/locustfile.py --processes 8

  # High-load API stress test (skip Nginx static files, push Go backend to failure):
  LOCUST_LOAD_STATIC=0 locust -f tests/locustfile.py --processes 8 --headless -u 1000 -r 200 -t 1m

  # Headless 1-minute run (zero YouTube API quota):
  LOCUST_AI_GENRE_RATIO=0 locust -f tests/locustfile.py --headless -u 20 -r 4 -t 1m

  # Headless AI + playback + kick + reconnect run:
  LOCUST_AI_GENRE_RATIO=0.5 locust -f tests/locustfile.py --headless -u 15 -r 3 -t 1m
"""

from __future__ import annotations

import copy
from dataclasses import dataclass
import os
import random
import threading
import time
from typing import Any
from urllib.parse import urlencode

from gevent.lock import Semaphore
import gevent.socket
from geventhttpclient.client import HTTPClientPool
from geventhttpclient.connectionpool import ConnectionPool
from locust import constant, constant_throughput, events, task
from locust.contrib.fasthttp import FAILURE_EXCEPTIONS, FastHttpUser


# ---------------------------------------------------------------------------
# Configuration
# ---------------------------------------------------------------------------


def _env_float(
    name: str,
    default: float,
    minimum: float = 0.0,
    maximum: float | None = 1.0,
) -> float:
    raw = os.getenv(name, "").strip()
    if not raw:
        return default
    try:
        value = float(raw)
    except ValueError:
        return default
    value = max(minimum, value)
    if maximum is not None:
        value = min(maximum, value)
    return value


def _env_int(name: str, default: int, minimum: int = 0) -> int:
    raw = os.getenv(name, "").strip()
    if not raw:
        return default
    try:
        value = int(raw)
    except ValueError:
        return default
    return max(minimum, value)


DEFAULT_HOST = os.getenv("LOCUST_DEFAULT_HOST", "http://127.0.0.1:8000")
AI_GENRE_RATIO = _env_float("LOCUST_AI_GENRE_RATIO", 0.5)
YT_SEARCH_MAX = _env_int("LOCUST_YT_SEARCH_MAX", 0)
LOAD_STATIC = os.getenv("LOCUST_LOAD_STATIC", "1").strip().lower() not in ("0", "false", "no")
KICK_PROBABILITY = _env_float("LOCUST_KICK_PROBABILITY", 0.35)
CONNECT_TIMEOUT = _env_float("LOCUST_CONNECT_TIMEOUT", 2.0, minimum=0.1, maximum=None)
READ_TIMEOUT = _env_float("LOCUST_READ_TIMEOUT", 5.0, minimum=0.1, maximum=None)
TASK_RPS = _env_float("LOCUST_TASK_RPS", 0.0, minimum=0.0, maximum=None)
POOL_CONCURRENCY = _env_int("LOCUST_POOL_CONCURRENCY", 1024, minimum=0)
DNS_CACHE_TTL = _env_float("LOCUST_DNS_CACHE_TTL", 60.0, minimum=0.0, maximum=None)
DISABLE_IPV6 = os.getenv("LOCUST_DISABLE_IPV6", "1").strip().lower() not in ("0", "false", "no")


_DNS_CACHE: dict[tuple[str, int, int], tuple[float, list[Any]]] = {}
_DNS_LOCKS: dict[tuple[str, int, int], Semaphore] = {}
_DNS_CACHE_PID: int | None = None


def _install_cached_dns_resolver() -> None:
    """
    Caches geventhttpclient DNS lookups per (host, port, family) inside each worker.

    Prevents thousands of virtual users from queueing behind gevent's 10-thread
    getaddrinfo ThreadPool (which runs before socket connect timeouts apply) and
    avoids wasted IPv6 ::1 connection attempts when targeting IPv4-only Docker ports.
    """
    if getattr(ConnectionPool._resolve, "_musicjam_cached", False):
        return

    original_resolve = ConnectionPool._resolve

    def _cached_resolve(self: ConnectionPool) -> list[Any]:
        global _DNS_CACHE_PID
        host = self._connection_host
        port = self._connection_port
        use_ipv4_only = (self.disable_ipv6 or DISABLE_IPV6) and ":" not in host
        family = gevent.socket.AF_INET if use_ipv4_only else 0
        if DNS_CACHE_TTL <= 0.0:
            if use_ipv4_only and not self.disable_ipv6:
                self.disable_ipv6 = True
            return original_resolve(self)

        pid = os.getpid()
        if _DNS_CACHE_PID != pid:
            _DNS_CACHE.clear()
            _DNS_LOCKS.clear()
            _DNS_CACHE_PID = pid

        key = (host, port, family)
        now = time.monotonic()
        cached = _DNS_CACHE.get(key)
        if cached is not None and now < cached[0]:
            return cached[1]

        lock = _DNS_LOCKS.get(key)
        if lock is None:
            lock = Semaphore(1)
            _DNS_LOCKS[key] = lock

        with lock:
            now = time.monotonic()
            cached = _DNS_CACHE.get(key)
            if cached is not None and now < cached[0]:
                return cached[1]
            info = gevent.socket.getaddrinfo(
                host,
                port,
                family,
                gevent.socket.SOCK_STREAM,
                gevent.socket.SOL_TCP,
            )
            _DNS_CACHE[key] = (time.monotonic() + DNS_CACHE_TTL, info)
            return info

    _cached_resolve._musicjam_cached = True  # type: ignore[attr-defined]
    ConnectionPool._resolve = _cached_resolve  # type: ignore[method-assign]


_install_cached_dns_resolver()


_SHARED_CLIENT_POOL: HTTPClientPool | None = None
_SHARED_CLIENT_POOL_PID: int | None = None


def _get_shared_client_pool() -> HTTPClientPool | None:
    """Returns a per-process shared HTTPClientPool (each user still has its own CookieJar)."""
    global _SHARED_CLIENT_POOL, _SHARED_CLIENT_POOL_PID
    if POOL_CONCURRENCY <= 0:
        return None
    pid = os.getpid()
    if _SHARED_CLIENT_POOL is None or _SHARED_CLIENT_POOL_PID != pid:
        _SHARED_CLIENT_POOL = HTTPClientPool(
            concurrency=POOL_CONCURRENCY,
            connection_timeout=CONNECT_TIMEOUT,
            network_timeout=READ_TIMEOUT,
            disable_ipv6=DISABLE_IPV6,
            insecure=True,
        )
        _SHARED_CLIENT_POOL_PID = pid
    return _SHARED_CLIENT_POOL


@events.test_stop.add_listener
def _close_shared_client_pool(**_kwargs: Any) -> None:
    """Closes idle pooled sockets cleanly between Web UI runs."""
    global _SHARED_CLIENT_POOL
    if _SHARED_CLIENT_POOL is not None and _SHARED_CLIENT_POOL_PID == os.getpid():
        _SHARED_CLIENT_POOL.close()
        _SHARED_CLIENT_POOL = None


def _build_wait_time():
    """Returns a non-self-throttling wait_time (zero wait by default, or constant_throughput)."""
    if TASK_RPS > 0.0:
        return constant_throughput(TASK_RPS)
    return constant(0)

FALLBACK_GENRES = [
    "Any",
    "Rock",
    "Pop",
    "Hip-Hop",
    "Electronic",
    "Classical",
    "Jazz",
    "Metal",
    "Reggae",
    "Country",
    "R&B",
]

# Fixed 8-track pool of valid 11-character YouTube video IDs spanning multiple genres.
# Keeping this pool small allows musicjam-youtube (/lookup, 1 quota unit) and
# musicjam-llm (/moderate) to serve repeated requests from their 30-minute caches.
SONG_CATALOG: list[dict[str, str]] = [
    {
        "videoId": "fJ9rUzIMcZQ",
        "title": "Queen - Bohemian Rhapsody",
        "channel": "Queen Official",
    },
    {
        "videoId": "tAGnKpE4NCI",
        "title": "Metallica - Nothing Else Matters",
        "channel": "Metallica",
    },
    {
        "videoId": "4Tr0otuiQuU",
        "title": "Beethoven - Moonlight Sonata",
        "channel": "Classical Tunes",
    },
    {
        "videoId": "FGBhQbmPwH8",
        "title": "Daft Punk - One More Time",
        "channel": "Daft Punk",
    },
    {
        "videoId": "zqNTltOGh5c",
        "title": "Miles Davis - So What",
        "channel": "Miles Davis",
    },
    {
        "videoId": "K4DyBUG242c",
        "title": "Cartoon - On & On (feat. Daniel Levi)",
        "channel": "NoCopyrightSounds",
    },
    {
        "videoId": "bM7SZ5SBzyY",
        "title": "Alan Walker - Fade",
        "channel": "NoCopyrightSounds",
    },
    {
        "videoId": "5qap5aO4i9A",
        "title": "lofi hip hop beats to relax/study to",
        "channel": "Lofi Girl",
    },
]

SEARCH_QUERIES = ["queen rock", "daft punk", "beethoven piano", "jazz miles davis"]
NONEXISTENT_ROOM_CODE = "00000000-0000-4000-8000-000000000000"


# ---------------------------------------------------------------------------
# Shared Coordination State (Active Rooms & Optional YouTube Search Budget)
# ---------------------------------------------------------------------------


@dataclass(frozen=True)
class RoomEntry:
    code: str
    genre: str
    host_name: str
    created_at: float


class RoomRegistry:
    """Thread/greenlet-safe registry so GuestUsers can join live HostUser rooms."""

    def __init__(self) -> None:
        self._lock = threading.Lock()
        self._rooms: dict[str, RoomEntry] = {}

    def register(self, entry: RoomEntry) -> None:
        with self._lock:
            self._rooms[entry.code] = entry

    def unregister(self, code: str | None) -> None:
        if not code:
            return
        with self._lock:
            self._rooms.pop(code, None)

    def is_active(self, code: str | None) -> bool:
        if not code:
            return False
        with self._lock:
            return code in self._rooms

    def pick_random(self) -> RoomEntry | None:
        with self._lock:
            if not self._rooms:
                return None
            return random.choice(list(self._rooms.values()))


class SearchQuotaGuard:
    """Strictly caps live /api/youtube/search calls across the entire test run."""

    def __init__(self, limit: int) -> None:
        self._limit = limit
        self._used = 0
        self._lock = threading.Lock()

    def try_acquire(self) -> bool:
        if self._limit <= 0:
            return False
        with self._lock:
            if self._used >= self._limit:
                return False
            self._used += 1
            return True


ROOM_REGISTRY = RoomRegistry()
YT_SEARCH_BUDGET = SearchQuotaGuard(YT_SEARCH_MAX)
_USER_SEQ_LOCK = threading.Lock()
_USER_SEQ = 0


def _next_participant_name(prefix: str) -> str:
    """Generates a valid participant name within membership.MaxNameLength (<= 30 chars)."""
    global _USER_SEQ
    with _USER_SEQ_LOCK:
        _USER_SEQ += 1
        seq = _USER_SEQ
    return f"{prefix}_{seq % 100000}"[:30]


# ---------------------------------------------------------------------------
# Shared Base Helpers
# ---------------------------------------------------------------------------


class MusicJamBaseUser(FastHttpUser):
    abstract = True
    host = DEFAULT_HOST
    wait_time = _build_wait_time()
    connection_timeout = CONNECT_TIMEOUT
    network_timeout = READ_TIMEOUT
    max_retries = 0
    max_redirects = 5
    concurrency = 1

    def __init__(self, *args: Any, **kwargs: Any) -> None:
        self.client_pool = _get_shared_client_pool()
        super().__init__(*args, **kwargs)

        original_send = self.client._send_request_safe_mode
        original_request = self.client.request

        def _send_with_clean_error(*send_args: Any, **send_kwargs: Any) -> Any:
            resp = original_send(*send_args, **send_kwargs)
            if getattr(resp, "status_code", 0) == 0:
                err = getattr(resp, "error", None)
                original_err = getattr(err, "original", None)
                if original_err is not None and isinstance(original_err, FAILURE_EXCEPTIONS):
                    resp.error = original_err
            return resp

        def _request_with_clean_error(*req_args: Any, **req_kwargs: Any) -> Any:
            resp = original_request(*req_args, **req_kwargs)
            if getattr(resp, "status_code", 0) == 0:
                transport_error = getattr(resp, "error", None)
                if transport_error is not None:
                    original_failure = resp.failure
                    resp.failure = lambda exc=None: original_failure(transport_error)
            return resp

        self.client._send_request_safe_mode = _send_with_clean_error  # type: ignore[method-assign]
        self.client.request = _request_with_clean_error  # type: ignore[method-assign]

    def _clear_cookies(self) -> None:
        self.client.cookiejar.clear()

    def _snapshot_user_cookies(self) -> list[Any]:
        return [copy.copy(c) for c in self.client.cookiejar if c.name == "userId"]

    def _has_user_cookie(self) -> bool:
        return any(c.name == "userId" and bool(c.value) for c in self.client.cookiejar)

    def _restore_user_cookies(self, cookies: list[Any]) -> None:
        self.client.cookiejar.clear()
        for cookie in cookies:
            self.client.cookiejar.set_cookie(copy.copy(cookie))

    def _fetch_static_bundle(self, paths: list[tuple[str, str]]) -> None:
        """Loads HTML/CSS/JS files when LOCUST_LOAD_STATIC=1."""
        if not LOAD_STATIC:
            return
        for url, stat_name in paths:
            self.client.get(url, name=stat_name)

    def _simulate_offline_probe(self, return_to: str) -> None:
        """Simulates frontend/js/offline.js pinging the server before returning to the room."""
        if LOAD_STATIC:
            query = urlencode({"reason": "offline", "returnTo": return_to})
            self.client.get(f"/offline.html?{query}", name="GET /offline.html")
            self.client.get("/js/offline.js?v=1", name="GET /static (css/js)")
        self.client.get("/healthz", name="GET /healthz")
        self.client.get("/api/genres", name="GET /api/genres")


# ---------------------------------------------------------------------------
# Host User Journey (Room Creation, Playback, Skip, AI Review, Kick, Reconnect)
# ---------------------------------------------------------------------------


class HostUser(MusicJamBaseUser):
    """Simulates the room host device (laptop/TV playing music and moderating requests)."""

    weight = 1
    wait_time = _build_wait_time()

    def on_start(self) -> None:
        self.host_name: str = _next_participant_name("Host")
        self.room_code: str | None = None
        self.room_genre: str = "Any"
        self.available_genres: list[str] = list(FALLBACK_GENRES)
        self.latest_queue: list[dict[str, Any]] = []
        self.latest_requests: list[dict[str, Any]] = []
        self.decided_requests: set[str] = set()
        self.poll_cycles: int = 0
        self._create_new_jam()

    def on_stop(self) -> None:
        ROOM_REGISTRY.unregister(self.room_code)
        self.room_code = None

    def _choose_genre(self) -> str:
        filtered = [g for g in self.available_genres if g.lower() != "any"]
        if filtered and random.random() < AI_GENRE_RATIO:
            return random.choice(filtered)
        return "Any"

    def _create_new_jam(self) -> bool:
        """Executes the start-page flow: load /, fetch genres, create room, open /host.html."""
        old_code = self.room_code
        if old_code:
            ROOM_REGISTRY.unregister(old_code)
            self.room_code = None

        # Start with a clean browser cookie jar when launching a brand-new jam session
        self._clear_cookies()
        self.latest_queue = []
        self.latest_requests = []
        self.decided_requests.clear()
        self.poll_cycles = 0
        self.host_name = _next_participant_name("Host")

        self._fetch_static_bundle(
            [
                ("/", "GET / (start page)"),
                ("/css/style.css?v=genre-1", "GET /static (css/js)"),
                ("/js/api.js?v=1", "GET /static (css/js)"),
                ("/js/room.js?v=genre-2", "GET /static (css/js)"),
            ]
        )

        with self.client.get("/api/genres", name="GET /api/genres", catch_response=True) as resp:
            if resp.status_code == 200:
                try:
                    genres = resp.json()
                    if isinstance(genres, list) and genres:
                        self.available_genres = [str(g) for g in genres]
                    resp.success()
                except ValueError as exc:
                    resp.failure(f"Invalid /api/genres JSON: {exc}")
            else:
                resp.failure(f"Unexpected /api/genres status {resp.status_code}")

        genre = self._choose_genre()
        room_title = f"{self.host_name} Jam"[:40]
        query = urlencode({"name": self.host_name, "genre": genre, "roomName": room_title})

        with self.client.post(
            f"/api/room/create?{query}",
            name="POST /api/room/create",
            catch_response=True,
        ) as resp:
            if resp.status_code != 200:
                resp.failure(f"Room creation failed with status {resp.status_code}: {resp.text}")
                return False
            try:
                payload = resp.json()
            except ValueError as exc:
                resp.failure(f"Invalid JSON from /api/room/create: {exc}")
                return False

            code = payload.get("code")
            if not code or payload.get("isHost") is not True:
                resp.failure(f"Unexpected /api/room/create payload: {payload}")
                return False
            if not self._has_user_cookie():
                resp.failure("Missing HttpOnly userId cookie on /api/room/create")
                return False
            resp.success()

        self.room_code = str(code)
        self.room_genre = genre

        self._fetch_static_bundle(
            [
                ("/host.html", "GET /host.html"),
                ("/js/queue.js?v=1", "GET /static (css/js)"),
                ("/js/members.js?v=2", "GET /static (css/js)"),
                ("/js/moderation.js?v=1", "GET /static (css/js)"),
                ("/js/song-search.js?v=2", "GET /static (css/js)"),
                ("/js/player.js?v=2", "GET /static (css/js)"),
                ("/js/host.js?v=genre-4", "GET /static (css/js)"),
            ]
        )

        # Verify host session restoration (matches loadSessionWithRetry in host.js)
        with self.client.get("/api/session", name="GET /api/session (host)", catch_response=True) as resp:
            if resp.status_code != 200:
                resp.failure(f"Host /api/session returned {resp.status_code}")
                return False
            try:
                session_data = resp.json()
            except ValueError as exc:
                resp.failure(f"Invalid /api/session JSON: {exc}")
                return False
            if session_data.get("roomCode") != self.room_code or not session_data.get("isHost"):
                resp.failure(f"Host session mismatch: {session_data}")
                return False
            resp.success()

        ROOM_REGISTRY.register(
            RoomEntry(
                code=self.room_code,
                genre=self.room_genre,
                host_name=self.host_name,
                created_at=time.time(),
            )
        )

        # Seed an initial song so the host player has music queued quickly
        self._submit_host_song(use_legacy_queue_post=False)
        return True

    def _submit_host_song(self, use_legacy_queue_post: bool = False) -> None:
        song = random.choice(SONG_CATALOG)
        if use_legacy_queue_post:
            with self.client.post(
                "/api/room/queue",
                json=song,
                name="POST /api/room/queue (legacy add)",
                catch_response=True,
            ) as resp:
                if resp.status_code == 200:
                    resp.success()
                else:
                    resp.failure(f"Legacy POST /api/room/queue failed ({resp.status_code})")
            return

        with self.client.post(
            "/api/room/requests",
            json=song,
            name="POST /api/room/requests (host add song)",
            catch_response=True,
        ) as resp:
            if resp.status_code == 202:
                resp.success()
            else:
                resp.failure(f"Host POST /api/room/requests failed ({resp.status_code}): {resp.text}")

    @task(6)
    def poll_dashboard(self) -> None:
        """Matches host.js 3-second poll of /api/room/requests and /api/room/getRoomMembers."""
        if not self.room_code and not self._create_new_jam():
            return

        self.poll_cycles += 1
        with self.client.get(
            "/api/room/requests",
            name="GET /api/room/requests (host poll)",
            catch_response=True,
        ) as resp:
            if resp.status_code != 200:
                resp.failure(f"Host poll /api/room/requests failed ({resp.status_code})")
                return
            try:
                state = resp.json()
                self.latest_queue = state.get("queue") or []
                self.latest_requests = state.get("requests") or []
                resp.success()
            except ValueError as exc:
                resp.failure(f"Invalid JSON from /api/room/requests: {exc}")
                return

        query = urlencode({"code": self.room_code})
        self.client.get(
            f"/api/room/getRoomMembers?{query}",
            name="GET /api/room/getRoomMembers",
        )

    @task(3)
    def play_and_advance_music(self) -> None:
        """
        Simulates the host YouTube player:
          - Fetches live queue (GET /api/room/queue)
          - Seeds a track if the queue is empty
          - Otherwise either finishes current track (DELETE /api/room/queue)
            or skips it (POST /api/room/skip with reason='host' or 'youtube_error_150').
        """
        if not self.room_code and not self._create_new_jam():
            return

        with self.client.get(
            "/api/room/queue",
            name="GET /api/room/queue",
            catch_response=True,
        ) as resp:
            if resp.status_code != 200:
                resp.failure(f"Host GET /api/room/queue failed ({resp.status_code})")
                return
            try:
                queue = resp.json() or []
                self.latest_queue = queue
                resp.success()
            except ValueError as exc:
                resp.failure(f"Invalid queue JSON: {exc}")
                return

        if not queue:
            self._submit_host_song(use_legacy_queue_post=False)
            return

        current_song = queue[0]
        song_id = current_song.get("id")
        if not song_id:
            return

        if random.random() < 0.6:
            # Simulate YT.PlayerState.ENDED -> advanceQueue(songId)
            with self.client.delete(
                "/api/room/queue",
                json={"songId": song_id},
                name="DELETE /api/room/queue (finish song)",
                catch_response=True,
            ) as resp:
                if resp.status_code in (200, 409):
                    if resp.status_code == 200:
                        try:
                            self.latest_queue = resp.json() or []
                        except ValueError:
                            pass
                    resp.success()
                else:
                    resp.failure(f"DELETE /api/room/queue failed ({resp.status_code}): {resp.text}")
        else:
            # Simulate manual Skip button or YouTube copyright/embed block auto-skip
            reason = random.choice(["host", "youtube_error_150"])
            with self.client.post(
                "/api/room/skip",
                json={"songId": song_id, "reason": reason},
                name="POST /api/room/skip (host skip)",
                catch_response=True,
            ) as resp:
                if resp.status_code in (200, 409):
                    if resp.status_code == 200:
                        try:
                            self.latest_queue = resp.json() or []
                        except ValueError:
                            pass
                    resp.success()
                else:
                    resp.failure(f"POST /api/room/skip failed ({resp.status_code}): {resp.text}")

    @task(3)
    def review_ai_requests(self) -> None:
        """
        Polls live requests and approves/rejects AI 'review' requests or overrides
        AI 'block' verdicts (testing POST /api/room/requests/decision).
        """
        if not self.room_code and not self._create_new_jam():
            return

        with self.client.get(
            "/api/room/requests",
            name="GET /api/room/requests (host poll)",
            catch_response=True,
        ) as resp:
            if resp.status_code != 200:
                resp.failure(f"Host /api/room/requests failed ({resp.status_code})")
                return
            try:
                state = resp.json()
                self.latest_queue = state.get("queue") or []
                self.latest_requests = state.get("requests") or []
                resp.success()
            except ValueError as exc:
                resp.failure(f"Invalid JSON from /api/room/requests: {exc}")
                return

        candidates: list[tuple[str, str]] = []
        for req in self.latest_requests:
            req_id = req.get("id")
            status = req.get("status")
            queued = req.get("queued", False)
            reason = str(req.get("reason") or "")
            if not req_id or queued or req_id in self.decided_requests:
                continue

            if status == "review":
                decision = "allow" if random.random() < 0.75 else "block"
                candidates.append((req_id, decision))
            elif (
                status == "block"
                and reason != "Decided by the host."
                and "no longer in this room" not in reason
                and random.random() < 0.35
            ):
                # Host override of an AI rejection (appended at end of queue)
                candidates.append((req_id, "allow"))

        if not candidates:
            return

        req_id, decision = candidates[0]
        self.decided_requests.add(req_id)

        with self.client.post(
            "/api/room/requests/decision",
            json={"requestId": req_id, "decision": decision},
            name="POST /api/room/requests/decision",
            catch_response=True,
        ) as resp:
            # 409 is expected if the requesting guest was kicked or request state changed mid-flight
            if resp.status_code in (200, 409):
                if resp.status_code == 200:
                    try:
                        state = resp.json()
                        self.latest_queue = state.get("queue") or []
                        self.latest_requests = state.get("requests") or []
                    except ValueError:
                        pass
                resp.success()
            else:
                resp.failure(f"Host decision failed ({resp.status_code}): {resp.text}")

    @task(2)
    def host_request_song(self) -> None:
        """Host adds another song (covering both /api/room/requests and legacy /api/room/queue)."""
        if not self.room_code and not self._create_new_jam():
            return
        self._submit_host_song(use_legacy_queue_post=(random.random() < 0.25))

    @task(2)
    def kick_guest(self) -> None:
        """Fetches room members and kicks a non-host participant with KICK_PROBABILITY."""
        if not self.room_code and not self._create_new_jam():
            return

        query = urlencode({"code": self.room_code})
        with self.client.get(
            f"/api/room/getRoomMembers?{query}",
            name="GET /api/room/getRoomMembers",
            catch_response=True,
        ) as resp:
            if resp.status_code != 200:
                resp.failure(f"getRoomMembers failed ({resp.status_code})")
                return
            try:
                members = resp.json() or []
                resp.success()
            except ValueError as exc:
                resp.failure(f"Invalid getRoomMembers JSON: {exc}")
                return

        guests = [m for m in members if not m.get("isHost") and m.get("id")]
        if not guests or random.random() >= KICK_PROBABILITY:
            return

        target = random.choice(guests)
        target_id = target["id"]

        with self.client.delete(
            "/api/room/removeRoomMember",
            json={"memberId": target_id},
            name="DELETE /api/room/removeRoomMember (kick guest)",
            catch_response=True,
        ) as resp:
            if resp.status_code == 200:
                try:
                    remaining = resp.json() or []
                except ValueError as exc:
                    resp.failure(f"Invalid removeRoomMember JSON: {exc}")
                    return
                if any(m.get("id") == target_id for m in remaining):
                    resp.failure(f"Kicked member {target_id} still present in member list")
                else:
                    resp.success()
            elif resp.status_code == 404:
                # Member was already removed concurrently
                resp.success()
            else:
                resp.failure(f"removeRoomMember failed ({resp.status_code}): {resp.text}")

    @task(1)
    def reconnect_host_session(self) -> None:
        """
        Simulates a temporary Wi-Fi drop on the host device:
          1. Saves & clears HttpOnly userId cookie (without tearing down pooled sockets)
          2. Runs /offline.html + /healthz + /api/genres recovery check
          3. Restores userId cookie and verifies GET /api/session restores host role & roomCode
        """
        if not self.room_code and not self._create_new_jam():
            return

        saved_cookies = self._snapshot_user_cookies()
        if not saved_cookies:
            return

        self._clear_cookies()

        self._simulate_offline_probe(return_to="/host.html")
        self._restore_user_cookies(saved_cookies)

        with self.client.get(
            "/api/session",
            name="GET /api/session (host reconnect)",
            catch_response=True,
        ) as resp:
            if resp.status_code != 200:
                resp.failure(f"Host reconnect /api/session failed ({resp.status_code})")
                return
            try:
                data = resp.json()
            except ValueError as exc:
                resp.failure(f"Invalid JSON on host reconnect: {exc}")
                return
            if data.get("roomCode") != self.room_code or data.get("isHost") is not True:
                resp.failure(f"Host session corrupted after reconnect: {data}")
                return
            resp.success()

    @task(1)
    def rotate_room(self) -> None:
        """Occasionally ends the current jam and starts a new room after enough poll cycles."""
        if self.poll_cycles < 6:
            return
        self._create_new_jam()


# ---------------------------------------------------------------------------
# Guest User Journey (Join, Request Songs, Detect Kick, Reconnect, Auth Checks)
# ---------------------------------------------------------------------------


class GuestUser(MusicJamBaseUser):
    """Simulates phone guests joining rooms via QR link, requesting songs, and reconnecting."""

    weight = 4
    wait_time = _build_wait_time()

    def on_start(self) -> None:
        self.guest_name: str = _next_participant_name("Guest")
        self.room_code: str | None = None
        self._join_active_room(keep_existing_cookie=False)

    def _handle_kicked_or_ended(self) -> None:
        """Resets local room tracking after a 401 (kicked) or retired room so the guest re-joins."""
        self.room_code = None

    def _join_active_room(self, keep_existing_cookie: bool = False) -> bool:
        entry = ROOM_REGISTRY.pick_random()
        if entry is None:
            # Hosts are still ramping up; probe /healthz and retry on next task tick
            self.client.get("/healthz", name="GET /healthz")
            return False

        if not keep_existing_cookie:
            self._clear_cookies()
            self.guest_name = _next_participant_name("Guest")

        target_code = entry.code
        join_page_query = urlencode({"code": target_code})
        self._fetch_static_bundle(
            [
                (f"/join.html?{join_page_query}", "GET /join.html"),
                ("/js/api.js?v=1", "GET /static (css/js)"),
                ("/js/join.js?v=1", "GET /static (css/js)"),
            ]
        )

        join_api_query = urlencode({"code": target_code, "name": self.guest_name})
        with self.client.post(
            f"/api/room/join?{join_api_query}",
            name="POST /api/room/join",
            catch_response=True,
        ) as resp:
            if resp.status_code == 404:
                # Room was retired/not found; remove from registry
                ROOM_REGISTRY.unregister(target_code)
                resp.success()
                return False
            if resp.status_code != 200:
                resp.failure(f"Guest join failed ({resp.status_code}): {resp.text}")
                return False
            try:
                data = resp.json()
            except ValueError as exc:
                resp.failure(f"Invalid /api/room/join JSON: {exc}")
                return False
            if data.get("code") != target_code or data.get("isHost") is not False:
                resp.failure(f"Unexpected /api/room/join response: {data}")
                return False
            if not self._has_user_cookie():
                resp.failure("Missing userId cookie after /api/room/join")
                return False
            resp.success()

        self.room_code = target_code
        self._fetch_static_bundle(
            [
                (f"/guest.html?{join_page_query}", "GET /guest.html"),
                ("/js/guest.js?v=genre-3", "GET /static (css/js)"),
            ]
        )

        # Verify session immediately after joining
        with self.client.get(
            "/api/session",
            name="GET /api/session (guest)",
            catch_response=True,
        ) as resp:
            if resp.status_code == 401:
                # Possible race if host kicked immediately after join
                self._handle_kicked_or_ended()
                resp.success()
                return False
            if resp.status_code != 200:
                resp.failure(f"Guest /api/session returned {resp.status_code}")
                return False
            try:
                session_data = resp.json()
            except ValueError as exc:
                resp.failure(f"Invalid guest /api/session JSON: {exc}")
                return False
            if session_data.get("roomCode") != target_code:
                resp.failure(f"Guest session room mismatch: {session_data}")
                return False
            resp.success()

        return True

    @task(6)
    def poll_room_state(self) -> None:
        """
        Matches guest.js 3-second polling of /api/room/requests (plus /api/room/queue).
        Gracefully detects 401 Unauthorized when kicked by the host (showEnded() flow).
        """
        if not self.room_code:
            self._join_active_room(keep_existing_cookie=False)
            return

        with self.client.get(
            "/api/room/requests",
            name="GET /api/room/requests (guest poll)",
            catch_response=True,
        ) as resp:
            if resp.status_code in (401, 404):
                # Kicked by host or room ended — mirrors guest.js lines 61-64 (showEnded)
                self._handle_kicked_or_ended()
                resp.success()
                return
            if resp.status_code != 200:
                resp.failure(f"Guest poll /api/room/requests failed ({resp.status_code})")
                return
            resp.success()

        with self.client.get(
            "/api/room/queue",
            name="GET /api/room/queue",
            catch_response=True,
        ) as resp:
            if resp.status_code in (401, 404):
                self._handle_kicked_or_ended()
                resp.success()
                return
            if resp.status_code != 200:
                resp.failure(f"Guest GET /api/room/queue failed ({resp.status_code})")
                return
            resp.success()

        # If the host rotated away from this room, migrate to an active room next cycle
        if not ROOM_REGISTRY.is_active(self.room_code):
            self._handle_kicked_or_ended()

    @task(3)
    def request_song(self) -> None:
        """
        Submits a song request (POST /api/room/requests).
        Uses the curated cache-friendly SONG_CATALOG by default, only calling live
        /api/youtube/search if explicitly opted in via LOCUST_YT_SEARCH_MAX > 0.
        """
        if not self.room_code and not self._join_active_room(keep_existing_cookie=False):
            return

        song: dict[str, str] | None = None
        if YT_SEARCH_BUDGET.try_acquire():
            query = urlencode({"q": random.choice(SEARCH_QUERIES)})
            with self.client.get(
                f"/api/youtube/search?{query}",
                name="GET /api/youtube/search (opt-in)",
                catch_response=True,
            ) as resp:
                if resp.status_code == 200:
                    try:
                        results = resp.json() or []
                        if results:
                            picked = random.choice(results)
                            song = {
                                "videoId": picked["videoId"],
                                "title": picked["title"],
                                "channel": picked.get("channel", ""),
                            }
                        resp.success()
                    except (ValueError, KeyError) as exc:
                        resp.failure(f"Invalid search response: {exc}")
                else:
                    resp.failure(f"YouTube search returned {resp.status_code}")

        if song is None:
            song = random.choice(SONG_CATALOG)

        with self.client.post(
            "/api/room/requests",
            json=song,
            name="POST /api/room/requests (guest add song)",
            catch_response=True,
        ) as resp:
            if resp.status_code == 202:
                resp.success()
            elif resp.status_code in (401, 404):
                # Kicked by host right before submitting song request
                self._handle_kicked_or_ended()
                resp.success()
            else:
                resp.failure(f"Guest song request failed ({resp.status_code}): {resp.text}")

    @task(2)
    def reconnect_guest(self) -> None:
        """
        Exercises 3 real-world guest reconnection scenarios:
          1. Network drop -> /offline.html probe -> restore userId cookie -> GET /api/session
          2. Idempotent re-join/rename with existing userId cookie -> POST /api/room/join
          3. Cleared cookie (new browser tab) -> 401 on GET /api/session -> fresh re-join
        """
        mode = random.choice(["cookie_reconnect", "idempotent_rejoin", "lost_cookie"])

        if mode == "cookie_reconnect" and self.room_code:
            saved_cookies = self._snapshot_user_cookies()
            expected_room = self.room_code
            if saved_cookies:
                self._clear_cookies()
                self._simulate_offline_probe(return_to=f"/guest.html?code={expected_room}")
                self._restore_user_cookies(saved_cookies)

                with self.client.get(
                    "/api/session",
                    name="GET /api/session (guest reconnect)",
                    catch_response=True,
                ) as resp:
                    if resp.status_code == 200:
                        try:
                            data = resp.json()
                        except ValueError as exc:
                            resp.failure(f"Invalid JSON on guest reconnect: {exc}")
                            return
                        if data.get("roomCode") == expected_room:
                            resp.success()
                        else:
                            resp.failure(f"Unexpected roomCode after reconnect: {data}")
                    elif resp.status_code in (401, 404):
                        # Host kicked this guest while offline; re-join cleanly
                        self._handle_kicked_or_ended()
                        resp.success()
                        self._join_active_room(keep_existing_cookie=True)
                    else:
                        resp.failure(f"Guest reconnect /api/session failed ({resp.status_code})")
                return

        if mode == "idempotent_rejoin" and self.room_code and ROOM_REGISTRY.is_active(self.room_code):
            # Re-joining the same room with the same userId cookie updates/preserves Member.ID
            self.guest_name = _next_participant_name("Rejoin")
            query = urlencode({"code": self.room_code, "name": self.guest_name})
            with self.client.post(
                f"/api/room/join?{query}",
                name="POST /api/room/join (reconnect same cookie)",
                catch_response=True,
            ) as resp:
                if resp.status_code == 200:
                    resp.success()
                elif resp.status_code == 404:
                    self._handle_kicked_or_ended()
                    resp.success()
                else:
                    resp.failure(f"Idempotent re-join failed ({resp.status_code})")
            return

        # Mode 3 (or fallback when not currently in a room): lost cookie -> 401 -> fresh join
        self._clear_cookies()
        self.room_code = None

        with self.client.get(
            "/api/session",
            name="[AuthCheck] GET /api/session (no cookie -> 401)",
            catch_response=True,
        ) as resp:
            if resp.status_code == 401:
                resp.success()
            else:
                resp.failure(f"Expected 401 without cookie, got {resp.status_code}")

        self._join_active_room(keep_existing_cookie=False)

    @task(1)
    def verify_guest_restrictions_and_edge_cases(self) -> None:
        """
        Verifies authorization & validation boundaries:
          - Guests cannot skip songs (POST /api/room/skip -> 403 Forbidden, or 401 if kicked)
          - Guests cannot kick members (DELETE /api/room/removeRoomMember -> 403, or 401 if kicked)
          - Joining a non-existent room UUID returns 404 Not Found without corrupting session
        """
        # 1. Invalid room code check (returns 404 before touching session state)
        bad_query = urlencode({"code": NONEXISTENT_ROOM_CODE, "name": "GhostGuest"})
        with self.client.post(
            f"/api/room/join?{bad_query}",
            name="[EdgeCase] POST /api/room/join (missing room -> 404)",
            catch_response=True,
        ) as resp:
            if resp.status_code == 404:
                resp.success()
            else:
                resp.failure(f"Expected 404 for unknown room, got {resp.status_code}")

        if not self.room_code:
            return

        # 2. Guest attempting host-only skip
        with self.client.post(
            "/api/room/skip",
            json={"songId": "unauthorized-check", "reason": "host"},
            name="[AuthCheck] POST /api/room/skip (guest -> 403)",
            catch_response=True,
        ) as resp:
            if resp.status_code == 403:
                resp.success()
            elif resp.status_code == 401:
                self._handle_kicked_or_ended()
                resp.success()
            else:
                resp.failure(f"Expected 403/401 for guest skip, got {resp.status_code}")

        if not self.room_code:
            return

        # 3. Guest attempting host-only kick
        with self.client.delete(
            "/api/room/removeRoomMember",
            json={"memberId": NONEXISTENT_ROOM_CODE},
            name="[AuthCheck] DELETE /api/room/removeRoomMember (guest -> 403)",
            catch_response=True,
        ) as resp:
            if resp.status_code == 403:
                resp.success()
            elif resp.status_code == 401:
                self._handle_kicked_or_ended()
                resp.success()
            else:
                resp.failure(f"Expected 403/401 for guest removeRoomMember, got {resp.status_code}")

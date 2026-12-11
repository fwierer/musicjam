# Music Jam

Music Jam is a shared listening app for parties and get-togethers. One **host** device (a laptop or TV) plays the music. **Guests** join on their phones by scanning a QR code, search YouTube, and request songs for a shared queue. No account is needed. A local AI genre filter checks requests against the host's selected room genre, with uncertain requests reviewed by the host. Broader occasion-based moderation is planned.

## Quick Start: Test Mode vs. Prod Mode

### Test Mode (Fake YouTube API — zero Google quota)

Use test mode for local QA, CI, and Locust load tests. It starts the dockerized `fake-youtube` bounded context (`backend/FakeYouTube`, port `8085`) under Docker Compose's `test` profile and points `musicjam-youtube` at it via `YOUTUBE_API_BASE_URL` — keeping the full `app` / `llm` / `youtube` pipeline active without burning YouTube Data API v3 quota or requiring a real `YOUTUBE_API_KEY`.

1. **Start the stack in test mode:**

   ```bash
   # Linux / macOS (bash/zsh)
   YOUTUBE_API_BASE_URL=http://fake-youtube:8085 docker compose --profile test up --build -d
   ```

   ```powershell
   # Windows (PowerShell)
   $env:YOUTUBE_API_BASE_URL="http://fake-youtube:8085"; docker compose --profile test up --build -d
   ```

   *(Alternatively, add `YOUTUBE_API_BASE_URL=http://fake-youtube:8085` to `.env` and run `docker compose --profile test up --build -d`. Remember to remove/comment it out before switching back to prod mode.)*

2. **Verify test mode is active:**

   ```bash
   curl http://localhost:8085/healthz
   curl "http://localhost:8081/search?q=queen"
   ```

   Built-in searchable terms include `queen`, `rock`, `metallica`, `beethoven`, `piano`, `daft punk`, `electronic`, `miles davis`, `jazz`, `lofi`, `hip-hop`, `ncs`, and wildcards (`all`, `music`, `song`, `test` — returning 5 tracks). All 8 tracks and 4 search queries in `tests/locustfile.py` are supported, plus `ageRestrVid` for negative lookup tests.

3. **Run tests against test mode:**

   ```bash
   # Locust load / E2E tests (safe to enable live search via LOCUST_YT_SEARCH_MAX)
   LOCUST_YT_SEARCH_MAX=1000 LOCUST_AI_GENRE_RATIO=0.5 locust -f tests/locustfile.py --headless -u 15 -r 3 -t 1m

   # Or open the Locust Web UI at http://localhost:8089
   LOCUST_YT_SEARCH_MAX=1000 locust -f tests/locustfile.py
   ```

   You can also open `http://localhost:8000` in your browser to test manually, or run Go unit tests without Docker:

   ```bash
   (cd backend/FakeYouTube && go test -race -v ./...) && (cd backend/YouTube && go test -race -v ./...)
   ```

### Prod Mode (Real YouTube Data API v3)

1. **Ensure `.env` has your real `YOUTUBE_API_KEY` and does NOT set `YOUTUBE_API_BASE_URL`:**

   ```env
   YOUTUBE_API_KEY=your-real-youtube-api-key
   ```

2. **Stop `fake-youtube` (if previously running) and start the normal stack:**

   ```bash
   docker compose --profile test stop fake-youtube
   docker compose up --build -d
   ```

   *(Or tear down everything cleanly first with `docker compose --profile test down` and then run `docker compose up --build -d`.)*

3. **Test prod mode safely (without burning YouTube search quota):**

   ```bash
   # Smoke check API Gateway & YouTube service
   curl http://localhost:8000/healthz

   # Quota-safe Locust run (LOCUST_YT_SEARCH_MAX defaults to 0; uses cached 8-track pool)
   LOCUST_YT_SEARCH_MAX=0 LOCUST_AI_GENRE_RATIO=0.5 locust -f tests/locustfile.py --headless -u 15 -r 3 -t 1m
   ```

   Open `http://localhost:8000` (or `http://<YOUR_LAN_IP>:8000`) to verify live YouTube search and playback in the browser.

## Load Testing with Locust

`tests/locustfile.py` uses `FastHttpUser` with a shared per-worker connection pool and cached IPv4 DNS resolution so Locust can saturate the backend instead of bottlenecking on a single Python core or `getaddrinfo` queue.

> **Requirement:** To properly exhaust the Docker backend, run Locust with **at least 8 worker processes / CPU threads** (`--processes 8` or higher, or `--processes -1` to use all cores). Running with fewer workers bottlenecks Locust itself before the backend reaches saturation.

1. **Start the stack in Test Mode** (zero YouTube API quota):

   ```bash
   # Optional: clear room JSON files left over from previous load runs so startup stays fast
   rm -f database/room_*.json

   YOUTUBE_API_BASE_URL=http://fake-youtube:8085 docker compose --profile test up --build -d
   curl http://127.0.0.1:8000/healthz
   ```

2. **Run Locust with at least 8 workers** (from the project root):

   * **Web UI** (recommended for stepping up load gradually):

     ```bash
     # Linux / macOS: at least 8 worker processes, API-only traffic (skip Nginx static files)
     LOCUST_LOAD_STATIC=0 locust -f tests/locustfile.py --processes 8
     ```

     Open `http://localhost:8089`, keep **Host** as `http://127.0.0.1:8000`, start with a baseline (e.g. `100` users, ramp `20` — use at least `40` users with 8 workers so every worker gets at least one `HostUser`), and use **Edit** to ramp up in stages (`250` → `500` → `1000` → `2000` → `4000`). Keep total users within the worker connection pools (`workers × LOCUST_POOL_CONCURRENCY`, e.g. ≤ ~8,000 for 8 workers) rather than spawning 100k users in one process.

     *(Note: `--processes` is supported on Linux/macOS/WSL; on native Windows, start one `--master` terminal and at least 8 `--worker` terminals.)*

   * **Headless CLI** (auto-saves an HTML report):

     ```bash
     LOCUST_LOAD_STATIC=0 locust -f tests/locustfile.py --processes 8 --headless \
       -u 1000 -r 100 -t 2m \
       --html tests/locust_report.html
     ```

3. **Environment variables** (all optional):

   | Env var | Default | Effect |
   |---|---|---|
   | `LOCUST_DEFAULT_HOST` | `http://127.0.0.1:8000` | Default target URL |
   | `LOCUST_LOAD_STATIC` | `1` | Set to `0` to skip Nginx HTML/CSS/JS so 100% of load hits the Go API |
   | `LOCUST_CONNECT_TIMEOUT` | `2.0` | Socket connect timeout in seconds |
   | `LOCUST_READ_TIMEOUT` | `5.0` | Socket read timeout in seconds (lower e.g. to `2.0` for stricter SLA failures) |
   | `LOCUST_AI_GENRE_RATIO` | `0.5` | Fraction of rooms using AI genre moderation (`0` = pure core/membership/db load) |
   | `LOCUST_YT_SEARCH_MAX` | `0` | Cap on `/api/youtube/search` calls (safe to raise e.g. to `1000` in Test Mode) |
   | `LOCUST_POOL_CONCURRENCY` | `1024` | Shared keep-alive TCP pool size per worker process (`0` = per-user pools) |
   | `LOCUST_DNS_CACHE_TTL` | `60.0` | Seconds to cache resolved addresses per worker |
   | `LOCUST_DISABLE_IPV6` | `1` | Prefer IPv4 resolution (avoids failed `::1` attempts on IPv4-only Docker ports) |
   | `LOCUST_TASK_RPS` | `0` | Per-user task RPS cap (`0` = no wait time between tasks) |

   Example combining full API + fake YouTube search + a stricter 2 s read timeout:

   ```bash
   LOCUST_LOAD_STATIC=0 LOCUST_YT_SEARCH_MAX=1000 LOCUST_READ_TIMEOUT=2.0 \
     locust -f tests/locustfile.py --processes 8
   ```

4. **Tear down when finished:**

   Press `Ctrl+C` in Locust, then optionally stop the containers:

   ```bash
   docker compose --profile test down
   ```

## Tech stack

| Part | Choice |
|---|---|
| Frontend | HTML, Bootstrap 5, vanilla JS |
| Backend | Go (`net/http`) |
| Live data | In-memory for now, Redis planned (rooms, queues, cache with TTL) |
| Search / playback | YouTube Data API v3 and YouTube IFrame Player API |
| QR codes | qrcode.js |
| Genre filter | Local Ollama model, structured JSON verdicts |
| Hosting | Render or Railway (QR codes need HTTPS) |

## Membership Microservice

Participant data and host roles are owned by the separate `musicjam-membership` container on internal port `8083`. Jam Session Core calls it over HTTP through `MEMBERSHIP_URL=http://membership:8083`. The browser continues to use the existing Core endpoints, so no frontend change is required.

- `Member` defines the public member ID, private session identity, name, and host role. Private session IDs are excluded from public JSON responses.
- `CleanName` validates participant names.
- `Registry` provides `Add`, `Remove`, `Member`, `Members`, `List`, `IsHost`, and `HostID`. It owns the per-room participant collection and protects the host from removal.
- `New` creates a registry with its host; `Restore` reconstructs it from a detached persisted snapshot and preserves public IDs. The Core supplies its existing UUID generator.
- All membership files live in `backend/membership/`: `server/` implements the service API and durable writes, `client/` is the Core HTTP adapter, and `cmd/service/main.go` starts the standalone executable. Its Dockerfile is in `backend/membership/Dockerfile`. The service shares the backend Go module and runs in its own container.
- The service writes `membership_<room-id>.json` files to `/app/data`, stored in the `membership_data` Docker volume. It commits changes to disk before updating its in-memory state.
- On first startup, Core migrates membership snapshots from existing room files. Existing service-owned data always wins, so restarting Core cannot resurrect a removed guest. Room JSON files retain compatibility snapshots for migration and native development.
- Membership and host roles are checked against the service on protected Core requests. An unavailable configured service returns `503`; Core never falls back to cached permissions. Pending AI admissions and host approvals also check the requester.
- The internal service API supports `PUT /rooms/{code}` (create-if-absent migration), `GET/POST /rooms/{code}/members`, `DELETE /rooms/{code}/members/{memberId}` and `POST /rooms/{code}/authorize`. Removal verifies the requesting host and cannot remove the host itself.
- Internal snapshots contain private session IDs and must stay on the trusted Docker network. No membership port is published on the host. Browser-facing member lists omit those IDs.
- Without `MEMBERSHIP_URL`, native development and unit tests explicitly use the in-process registry. Docker configures the separate service and waits for its healthcheck before starting Core.

Build and start membership, then recreate only Core without restarting Ollama or the other services:

```powershell
docker compose up -d --build membership
docker compose up -d --build --no-deps app
docker compose ps
```

The stack now contains seven Docker services: frontend/gateway, Core, membership, RabbitMQ, YouTube, LLM and database. Do not remove the `membership_data` volume to restart the service; it contains the authoritative membership state.

## Membership changes through RabbitMQ

```text
Membership --publish--> membership.changes (topic exchange)
                                |
                          member.* binding
                                |
                                v
                    musicjam.membership.changes (queue)
                                |
                                v
                         MusicJam Core (consumer)
```

RabbitMQ runs in its own container (`musicjam-rabbitmq`). Membership publishes `member.added`, `member.updated` and `member.removed`. Core subscribes through its durable queue and updates its membership snapshot, participant names, sessions and pending requests. HTTP remains the command path for room creation, joining, removal and live authorization; change notifications use RabbitMQ. Browsers keep using Core's existing endpoints.

`backend/membership/events/events.go` declares the exchange and queue and implements publishing, acknowledgements and reconnects. `backend/membership/server/server.go` saves each change in the same JSON write as membership state (a persistent outbox) and retries publication until RabbitMQ confirms. `backend/membership_events.go` applies the subscribed changes in Core. Per-room revisions prevent duplicate or delayed messages and HTTP replies from restoring stale membership.

The publisher also declares the durable queue binding, so messages queue even if Core is offline. RabbitMQ stores its data in `rabbitmq_data`; its hostname is fixed so recreating the container retains the same broker identity. Messages include internal session identities and stay on the trusted Docker network. AMQP port 5672 is internal. The management UI is available only locally at `http://localhost:15672` (development credentials: `musicjam` / `musicjam`). Both Go services use `RABBITMQ_URL`; leaving it unset disables messaging for native development.

```powershell
docker compose up -d --build rabbitmq membership app
docker compose logs -f membership app
```

For the optional real-broker Go integration test, set `RABBITMQ_TEST_URL` to a separate disposable RabbitMQ instance and run `go test . -run TestRabbitMQMembershipDelivery -v` in `backend`. Never point this test at the active app broker: it uses the production queue names.

## YouTube API

- **Search** goes through our backend (`/api/youtube/search`), which calls the YouTube Data API v3 `search` endpoint. This keeps the API key (`YOUTUBE_API_KEY`) on the server.
- Results are limited to embeddable, syndicated music videos (category 10) in the configured region (`YOUTUBE_REGION`, default `IT`), 5 results per search.
- **Playback** uses the YouTube IFrame Player API on the host page. When a song ends, the host moves the queue to the next song.
- **Quota:** about 100 searches per day, so we search only on submit and will cache results.
- The player has to stay visible, and extracting the audio is not allowed by YouTube's terms.

## Functional requirements

- The host creates a room and gets a room code and a QR code
- Guests join by QR code or room code, without an account
- Guests and the host search for songs on YouTube
- Everyone adds songs to a shared queue and sees it update
- Only the host device plays audio, and it plays the queue in order
- **AI filter:** when a room is created, the host picks an occasion. Every added song is checked against it: the server sends the title, artist and occasion to an LLM, which returns `allow`, `review` or `block`
  - `review` lets the host decide (also used for unknown songs or AI errors)
  - The host can always override the AI
  - Verdicts are cached per song and occasion
  - Song titles are untrusted input, so only the three verdict values are accepted (protection against prompt injection)
- **Session cleanup:** a room is deleted when the host ends it, when the host has been gone for more than 10 minutes, after 1 hour of inactivity, or after 24 hours at most

## Currently implemented

- **Hosting sessions:** the host creates a room (identified by a cryptographic UUID v4 and an optional room name) and gets a QR code linking to the join page on the host's LAN IP (`http://<LAN_IP>:8000`)
- **Joining a session:** guests join by scanning the QR code or opening the join link (`/join.html?code=<uuid>`). A 24-hour `HttpOnly` cookie identifies each user
- **Per-room JSON persistence:** each room saves its state (`members`, `queue`, `requests`, `genre`, `name`) to `database/room_<uuid>.json` so active rooms and member sessions survive server restarts
- **Offline & timeout handling:** frontend requests enforce explicit timeouts (`frontend/js/api.js`) with an automatic reconnection indicator and a dedicated troubleshooting page (`frontend/offline.html`)
- **The queue:** everyone can add songs. The queue refreshes every 3 seconds, and only the host can advance it. A song is removed only if it is still the current one, so a delayed "ended" event can't skip the next song
- **YouTube player:** search through the backend, and playback on the host page that moves to the next song automatically
- **Room genre:** the host selects a genre when creating a room. `All genres` keeps the unfiltered behavior.
- **Local genre moderation:** filtered requests are checked with Ollama before admission. Only `allow` reaches the playable queue; `review` requires a host decision, and `block` is rejected. Both host and guests can request songs.
- **Host review:** the host can approve or reject uncertain requests and override rejections. An overridden rejection is appended at the end. Earlier unresolved requests hold later approvals so ordinary admission keeps request order.
- **Verified metadata:** the classifier receives server-fetched YouTube titles and channels, not the browser's submitted labels. Search results supply a short-lived metadata cache; other video IDs use `videos.list`.
- **Failure handling:** missing metadata, unavailable Ollama, timeouts, and invalid model output require host review. Classification runs outside the global room mutex with panic recovery. Decisions are cached for 30 minutes per model, genre, and verified song metadata.

## Run locally

Install [Go](https://go.dev/dl/) and [Ollama](https://ollama.com/download). The default local model is [qwen3:4b](https://ollama.com/library/qwen3:4b).

```powershell
ollama pull qwen3:4b
ollama serve
```

If the Ollama desktop application is already running, a separate `ollama serve` is unnecessary. In a second terminal, from `backend`:

```powershell
$env:YOUTUBE_API_KEY = "your-youtube-api-key"
# Optional settings (these are the defaults):
$env:OLLAMA_URL = "http://127.0.0.1:11434"
$env:OLLAMA_MODEL = "qwen3:4b"
go run .
```

Open the local network URL printed in the terminal (e.g. `http://192.168.x.x:8000`), enter your name, choose an optional room name and genre, and create a jam. Guests scan the QR code on their phone, enter their name, and join. Start playback once on the host device. Pending and rejected requests appear separately from the playable queue; the host decides reviews under **Song requests**.

Genre classification uses text metadata and the model's knowledge, not audio analysis. It can be wrong, particularly for obscure songs, covers, and remixes. Missing local setup never silently approves a filtered song. No OpenAI key is used. The broader occasion-based AI filter and automatic session cleanup described above are still planned.

The local Ollama request uses [structured outputs](https://docs.ollama.com/capabilities/structured-outputs); the backend additionally validates the returned decision and reason.

```powershell
# In backend, without Ollama or a real YouTube key:
go test ./...
```

## UI design (AI draft)

<img width="780" height="1688" alt="Guest search   pick (phone)" src="https://github.com/user-attachments/assets/400e6422-55b6-4929-b423-0fc453264a41" />
<img width="780" height="1688" alt="Guest session ended (phone)" src="https://github.com/user-attachments/assets/bbbd5baa-87c4-4ebf-95a6-2cca96225c24" />
<img width="2880" height="1800" alt="Host screen (laptop TV)" src="https://github.com/user-attachments/assets/c07d9dc4-0e9d-4afd-bdf3-fc39f6d326c8" />
<img width="2560" height="1600" alt="Start page (desktop)" src="https://github.com/user-attachments/assets/63a04029-7269-42d5-9d0a-66c6fc1fd4a3" />

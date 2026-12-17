# Music Jam — Purely Scientific Comic Script (Problem & Engineered Solution)

This document provides **two scientific storyboard scripts**:
1. **Part A — Full 6-Panel Technical & Empirical Comic Script** (standalone scientific visual narrative covering distributed systems failure modes, bounded-context Docker decomposition, RabbitMQ transactional outbox consistency, anti-spoofing local LLM moderation, zero-quota deterministic testing, and Locust scalability findings).
2. **Part B — Ultra-Compact 3-Panel Poster Strip Variant** (42 words total, designed if you wish to illustrate the *Why? / How?* block on the A1 poster as a scientific comic strip without exceeding the 200-word poster limit).

**Visual Tone & Art Direction:**
- **Purely scientific diagram-comic aesthetic** (clean architectural line art, protocol packet callouts, state-machine badges, and empirical latency plots; no anthropomorphic mascots, slapstick, or informal slang).
- **Color Coding:** Blue (`#1D4ED8`) = Synchronous HTTP; Amber (`#D97706`) = Asynchronous RabbitMQ AMQP & Fail-Safe Review; Purple (`#7C3AED`) = Local `qwen3:4b` LLM Verification; Green (`#16A34A`) = Verified / Zero-Error Regime; Red (`#DC2626`) = Fault / Spoof / Timeout Cliff.

---

## Part A: Full 6-Panel Standalone Scientific Comic Script

### Panel 1 — Problem Formulation: Failure Modes in Shared Listening Queues
- **Visual Composition:**
  Split diagnostic diagram of a naive monolithic party-queue server connected to one host loudspeaker laptop and multiple guest smartphones. Three red fault vectors converge on the monolith:
  1. *Semantic Drift:* A classical track (`Beethoven - Moonlight Sonata`) injected into a `Rock` session queue.
  2. *Client Metadata Spoofing:* An HTTP request packet showing tampered JSON `{ "videoId": "4Tr0otuiQuU", "title": "AC/DC - Back In Black" }`.
  3. *Quota & State Fragility:* YouTube Data API v3 meter hitting its `100 searches/day` ceiling alongside an in-memory crash wiping active sessions.
- **Top Caption:**
  `1. PROBLEM: Unmoderated monolithic queues fail under off-genre requests, client title spoofing, strict API quotas, and single-process crashes.`
- **Technical Callout Box:**
  `Research Question: How can a decoupled microservice architecture enforce spoof-resistant local AI genre moderation while preserving session state and low latency under concurrent load?`

---

### Panel 2 — Bounded-Context Decomposition & Gateway Isolation
- **Visual Composition:**
  Architectural cross-section of the Docker Compose network (`docker-compose.yml`). On the left, Host and Guest browsers connect exclusively to port `:8000` on `musicjam-frontend` (Nginx API Gateway). Inside a dashed internal network boundary sit the isolated Go (`net/http`) microservices: `musicjam-app` (Core), `musicjam-membership` (`:8083`), `musicjam-rabbitmq` (`:5672`), `musicjam-llm` (`:8082`), `musicjam-youtube` (`:8081`), and `musicjam-db` (`:8084`). Lock icons mark internal-only session tokens and server-held `YOUTUBE_API_KEY`.
- **Top Caption:**
  `2. ARCHITECTURE: Seven containerized microservices isolate data ownership behind an Nginx API Gateway.`
- **Technical Callout Box:**
  `Ingress: Browser -> Nginx (:8000) -> Core. Inter-service traffic uses direct internal DNS; private session IDs and API credentials never leave the Docker network.`

---

### Panel 3 — Event-Driven Membership via Transactional Disk Outbox & RabbitMQ
- **Visual Composition:**
  Sequence zoom-in between `musicjam-app`, `musicjam-membership`, and `musicjam-rabbitmq`.
  - Step A: Protected host/guest commands check `POST /rooms/{code}/authorize` synchronously (`HTTP 503` fail-closed if unreachable—never falling back to stale cached privileges).
  - Step B: On guest join or removal, `musicjam-membership` atomically writes both state and an outbox record to `membership_<room>.json` *before* updating memory, then publishes `member.added` / `member.removed` to the durable `membership.changes` topic exchange with AMQP publisher confirms.
  - Step C: `musicjam-app` consumes `musicjam.membership.changes`, checking monotonic per-room revision counters to discard out-of-order or duplicate events.
- **Top Caption:**
  `3. CONSISTENCY: Transactional disk outbox and RabbitMQ publisher confirms synchronize participant state asynchronously.`
- **Technical Callout Box:**
  `Guarantee: Disk-first outbox retries + durable queue bindings + per-room revision numbers prevent lost removals or stale guest resurrection across restarts.`

---

### Panel 4 — Spoof-Resistant Local LLM Moderation & Fail-Safe Human Review
- **Visual Composition:**
  Flow schematic inside `musicjam-llm` (`Go + bundled Ollama qwen3:4b`).
  1. Guest submits `{ videoId: "4Tr0otuiQuU", title: "Fake Rock Label" }`; Core returns `202 Accepted` immediately outside the global mutex.
  2. `musicjam-llm` discards the browser's title and queries `GET http://youtube:8081/lookup?id=4Tr0otuiQuU`, retrieving canonical metadata (`"Beethoven - Moonlight Sonata"`).
  3. Ollama `qwen3:4b` runs local inference with structured JSON output enforcement and a 30-minute verdict cache, routing into three deterministic states: `ALLOW` (ordered admission), `BLOCK` (rejected with model reasoning + host override), or `REVIEW` (fail-safe human-in-the-loop fallback on timeout, invalid output, or lookup failure).
- **Top Caption:**
  `4. AI MODERATION: Server-verified metadata lookups block client spoofing before local qwen3:4b structured classification.`
- **Technical Callout Box:**
  `Safety Invariant: Untrusted titles never reach the prompt unchecked; every model, network, or metadata fault degrades deterministically to manual host review.`

---

### Panel 5 — Deterministic Zero-Quota Software Verification
- **Visual Composition:**
  Two-tier software verification matrix:
  - Left: Terminal grid showing **31 passing Go unit & integration tests (`go test -race`)** across 5 Go modules (`Core/Room: 8`, `Membership/Outbox/RabbitMQ: 13`, `YouTube + FakeYouTube: 6`, `LLM: 3`, `Database: 1`), testing concurrent access, crash outbox replay, and prompt-injection guards.
  - Right: `musicjam-fake-youtube` (`:8085`, `--profile test`) plugged seamlessly into `YOUTUBE_API_BASE_URL`, serving deterministic 11-char video metadata (including restricted video edge cases) at **0 Google API quota cost**.
- **Top Caption:**
  `5. VERIFICATION: Thirty-one Go race-detector tests and a FakeYouTube service enable deterministic, zero-quota CI and E2E testing.`
- **Technical Callout Box:**
  `Contract Parity: Full Nginx -> Core -> LLM -> YouTube pipeline executes under realistic multi-role load without exhausting the 100-searches/day API limit.`

---

### Panel 6 — Empirical Load Evaluation & Bottleneck Identification
- **Visual Composition:**
  Clean dual-curve plot of the 8-worker `FastHttpUser` Locust stress test ($N = 113{,}100$ requests, ramping $300 \to 8{,}213$ concurrent users).
  - Green shaded region ($\le 2{,}300$ users): **1,718 req/s peak throughput** at 800 users ($p_{50} = 91\text{ ms}$, $p_{95} = 870\text{ ms}$, **0.0 fail/s**); **0% failure rate** sustained through 2,300 users.
  - Red saturation cliff ($> 3{,}800$ users): Response time hits the `5,000 ms` read-timeout ceiling, with a magnifying glass pointing to synchronous `room_<uuid>.json` temp-file renames in `musicjam-db` and global mutex contention in `musicjam-app` — paired with an arrow pointing to the next engineering iteration (`Redis + per-room sharded locks`).
- **Top Caption:**
  `6. EMPIRICAL RESULT: Locust stress testing (113,100 requests) confirms 0% errors up to 2,300 users and pinpoints the I/O saturation boundary.`
- **Technical Callout Box:**
  `Conclusion & Next Step: Architecture scales well beyond target party workloads (1,718 req/s peak); replacing synchronous JSON writes with Redis removes the >3,800-user bottleneck.`

---

## Part B: Ultra-Compact 3-Panel Poster Strip Variant *(42 Words Total)*

*Use this condensed strip if you want to embed the comic directly inside the **Why? / How?** zone of the A1 poster while remaining within the 200-word poster cap:*

| Panel | Visual Sketch | On-Poster Caption *(14 words each; $\le 2$ lines at 24 pt)* |
| :---: | :--- | :--- |
| **1. Problem** | Guest phones injecting off-genre/spoofed song JSON into a single crashing party server. | **Problem:** Shared queues face off-genre spam, client title spoofing, and single-node state loss. |
| **2. System** | Nginx Gateway routing to Go Core, RabbitMQ outbox, and `qwen3:4b` + `/lookup` check. | **Method:** Seven Docker services combine RabbitMQ outbox events with server-verified local `qwen3:4b` moderation. |
| **3. Proof** | Mini Locust curve showing `1,718 req/s` peak (0% error $\le 2.3\text{k}$ users) + `REVIEW` badge. | **Finding:** Thirty-one Go tests pass; stack sustains 1,718 req/s with fail-safe host review. |

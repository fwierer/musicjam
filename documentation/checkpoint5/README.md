# MusicJam — Checkpoint 5 Overview

Minimal overview of the current 7-container architecture in [`docker-compose.yml`](../../docker-compose.yml), including the `membership` microservice and `RabbitMQ` event broker.

## Architecture, Gateway & RabbitMQ Flow

```mermaid
flowchart LR
    Browser["Host & Guest Browsers (UI + YT.Player)"]
    IFrame["YouTube IFrame Player API (External)"]

    Browser <-->|"Controls / playback"| IFrame
    Browser <-->|"HTTP :8000 (UI + /api/*)"| GW["API Gateway: musicjam-frontend (Nginx :8000 -> :80)"]

    subgraph DockerInternal["Internal Docker Network (Direct HTTP + AMQP)"]
        GW -->|"/api/* & /healthz"| App["Jam Session Core: musicjam-app (:8000)"]

        App -->|"HTTP GET /search"| YT["Search Catalog: musicjam-youtube (:8081)"]
        App -->|"HTTP POST /moderate"| LLM["Moderation: musicjam-llm (:8082 + Ollama)"]
        LLM -->|"HTTP GET /lookup (Verified metadata)"| YT
        App -->|"HTTP GET/PUT/DELETE /rooms"| DB["Room Persistence: musicjam-db (:8084)"]

        App -->|"HTTP join / remove / authorize"| Mem["Membership: musicjam-membership (:8083)"]
        Mem -.->|"AMQP publish member.* (:5672)"| RMQ["Broker: musicjam-rabbitmq (:5672 / UI :15672)"]
        RMQ -.->|"AMQP consume queue"| App

        DB --- DBVol[("./database/room_<uuid>.json")]
        LLM --- LLMVol[("ollama_models + Verdict Cache")]
        YT --- YTCache[("Metadata Cache + YOUTUBE_API_KEY")]
        Mem --- MemVol[("membership_data + Outbox")]
        RMQ --- RMQVol[("rabbitmq_data")]
    end
```

## Flow Summary

- **Browser → API Gateway (`musicjam-frontend`):** Only Nginx (`:8000`) faces the browser; it serves static files and forwards `/api/*` and `/healthz` to `musicjam-app`.
- **Synchronous HTTP (Commands & Lookups):**
  - `musicjam-app` calls `youtube` (`:8081`), `llm` (`:8082`), `db` (`:8084`), and `membership` (`:8083`) directly over internal HTTP.
  - `musicjam-llm` calls `musicjam-youtube` (`GET /lookup`) directly to verify song metadata before querying Ollama.
- **Asynchronous AMQP via RabbitMQ (`musicjam-rabbitmq`):**
  - Sits between `musicjam-membership` and `musicjam-app` on internal port `5672` (management UI available locally at `127.0.0.1:15672`).
  - On join, update, or removal, `membership` saves an outbox entry and publishes `member.added` / `member.updated` / `member.removed` to the `membership.changes` topic exchange; `musicjam-app` consumes the durable `musicjam.membership.changes` queue to keep its local room and session state in sync.

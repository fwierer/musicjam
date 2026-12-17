# Music Jam — A1 Scientific Poster Draft & Layout Blueprint

> **Design Rubric Compliance Summary**
> - **Total Poster Word Count (including title, headings, body text & figure captions; excluding team names & sources):** **185 lexical words / 190 whitespace tokens** (strictly $\le 200$ words).
> - **Area Allocation (A1 Portrait `594 × 841 mm`):** **58% Scientific Graphics**, **24% Whitespace / Margins**, **18% Typography** (strictly $\ge 50\%$ graphics).
> - **Typography (A1 Original):** Title `72 pt`, Section Headers `40 pt`, Graphic Message Headings `30 pt`, Body & Captions `26 pt` (strictly $\ge 24\text{ pt}$), **maximum 3 lines per text block**.

---

## 1. Exact On-Poster Copy (Ready to Paste into Figma / Canva / Illustrator)

> *Note: Everything inside the fenced `POSTER COPY` section below is counted in the 200-word limit except **Team** and **References**, per the assignment rules.*

### Title Header
**Music Jam: Resilient Microservices for AI-Moderated Shared Queues**

---

### Section 1 — Why? *(Top-Left Card — max 3 lines per sentence block at 26 pt)*
**Why?**

Shared party music queues suffer from off-genre spam, client metadata spoofing, and single-node crashes.

Can containerized Go microservices with local LLM moderation enforce genre rules safely under load?

---

### Section 2 — How? *(Middle-Left / Full-Width Visual Method Block)*
**How?**

#### Graphic 1 Message Heading
**Seven Docker microservices isolate playback, RabbitMQ membership, and local LLM checks**

- **Insert Vector Graphic:** [`charts/01_architecture_microservices.svg`](./charts/01_architecture_microservices.svg) *(or 300-DPI [`01_architecture_microservices.png`](./charts/01_architecture_microservices.png))*
- **Graphic 1 Caption *(max 2 lines at 24–26 pt)*:**
  Figure 1: Nginx proxies browsers to Go services, RabbitMQ outbox events, local Ollama (`qwen3:4b`) metadata lookups, and FakeYouTube zero-quota tests.

---

### Section 3 — What? *(Center / Right Primary Evidence Area — >50% of Poster Surface)*
**What?**

#### Graphic 2 Message Heading
**Architecture sustains 1,718 req/s peak throughput and zero errors up to 2,300 users**

- **Insert Vector Graphic:** [`charts/02_locust_scalability_curve.svg`](./charts/02_locust_scalability_curve.svg) *(or 300-DPI [`02_locust_scalability_curve.png`](./charts/02_locust_scalability_curve.png))*
- **Graphic 2 Caption *(max 2 lines at 24–26 pt)*:**
  Figure 2: Eight-worker Locust benchmark (113,100 requests; p50 = 91 ms at 800 users) reveals disk-I/O timeout saturation above 3,800 users.

#### Graphic 3 Message Heading
**Thirty-one Go race tests confirm fail-safe LLM moderation and outbox recovery**

- **Insert Vector Graphic:** [`charts/03_testing_and_llm_pipeline.svg`](./charts/03_testing_and_llm_pipeline.svg) *(optionally paired with cropped live evidence inset [`screenshots/03_host_dashboard_moderation_desktop.png`](./screenshots/03_host_dashboard_moderation_desktop.png))*
- **Graphic 3 Caption *(max 2 lines at 24–26 pt)*:**
  Figure 3: Server-verified YouTube lookups prevent title spoofing, while LLM timeouts or uncertain songs degrade safely to manual host review.

---

### Section 4 — What Now? *(Bottom Summary Strip — Three 2-Line Micro-Blocks at 26 pt)*
**What Now?**

- **Conclusion:** Decoupled Go services, RabbitMQ confirms, and local `qwen3:4b` moderation deliver zero-cost, spoof-resistant shared listening.
- **Limitation:** Text-only metadata misclassifies obscure remixes, and synchronous JSON file locks bottleneck above 3,800 concurrent users.
- **Next Step:** Migrate persistence to Redis, shard room locks, and evaluate occasion-based moderation in live user studies.

---

### Footer Strip *(Excluded from 200-Word Cap per Rubric, except QR Caption)*

- **Team:** Florian Wierer, Felix Hinteregger *(Free University of Bozen-Bolzano — Coding Capstone)*
- **QR Code Asset:** [`charts/04_qr_github_details.svg`](./charts/04_qr_github_details.svg)
  - **QR Caption *(counted in word budget)*:** Scan for code & benchmarks
- **References:**
  1. Qwen Team (2025). *Qwen3 Technical Report* & Ollama Structured JSON Outputs (`qwen3:4b`).
  2. Richardson, C. (2018). *Microservices Patterns* (Transactional Outbox & AMQP Broker Confirms, RabbitMQ 4).
  3. Locust Documentation (2026). *Distributed Load Testing with FastHttpUser*; YouTube Data API v3 & IFrame Player API.

---

## 2. Automated Word-Count Audit ($\le 200$ Words)

| Poster Element | Counted in Limit? | Exact Word Count |
| :--- | :---: | :---: |
| **Title** (*"Music Jam: Resilient Microservices for AI-Moderated Shared Queues"*) | Yes | 8 |
| **Why?** heading + 2-sentence problem & research question | Yes | 29 |
| **How?** heading + Graphic 1 message heading + Figure 1 caption | Yes | 32 |
| **What?** heading + Graphic 2 & 3 message headings + Figure 2 & 3 captions | Yes | 66 |
| **What Now?** heading + Conclusion + Limitation + Next Step | Yes | 45 |
| **QR Caption** (*"Scan for code & benchmarks"*) | Yes | 5 |
| **TOTAL COUNTED WORDS** | **Yes ($\le 200$ max)** | **185 lexical words (190 whitespace tokens)** |
| Team Names & Affiliation | Exempt per rubric | *(exempt)* |
| Primary Technical References (3 items) | Exempt per rubric | *(exempt)* |

---

## 3. A1 Layout Grid for Figma / Canva / Illustrator

- **Canvas Setup:** A1 Portrait — **`594 × 841 mm`** (`7016 × 9933 px` at `300 DPI`), `32 mm` outer safe margin, `20 mm` column/row gutters.
- **Recommended 12-Column Grid Structure:**

```text
+-----------------------------------------------------------------------+
| TITLE (72 pt Space Grotesk Bold)                    TEAM NAMES (28pt) |  ~8% height
+----------------------------------+------------------------------------+
| WHY? (40 pt header, 26 pt body)  | HOW? (40 pt header)                |
| - 1 sentence Problem (<=3 lines) | [Graphic 1: 01_architecture.svg]   |  ~28% height
| - 1 sentence Question (<=3 lines)| Fig 1 message heading + caption    |
| [Optional small UI inset:        |                                    |
|  03_host_dashboard / 02_join]    |                                    |
+----------------------------------+------------------------------------+
| WHAT? (40 pt header — spans full width, >36% of total poster area)    |
| +--------------------------------+ +--------------------------------+ |
| | Msg Heading 2 (30 pt bold)     | | Msg Heading 3 (30 pt bold)     | |  ~40% height
| | [02_locust_scalability.svg]    | | [03_testing_and_llm.svg]       | |
| | Figure 2 caption (24-26 pt)    | | Figure 3 caption (24-26 pt)    | |
| +--------------------------------+ +--------------------------------+ |
+-----------------------------------------------------------------------+
| WHAT NOW? (3 equal columns, 26 pt, <=3 lines each)                    |
| [1. Conclusion]          [2. Key Limitation]       [3. Next Step]     |  ~14% height
+-----------------------------------------------------------------------+
| REFERENCES (20-22 pt)                       [04_qr_github_details.svg]|  ~10% height
+-----------------------------------------------------------------------+
```

### Screenshot Selection Guidance (*"Screenshots nur zeigen, wenn sie die Leitfrage erklären oder Ergebnisse belegen"*)
Only embed UI screenshots where they directly substantiate the research question or moderation safety:
1. **Recommended Evidence Inset:** Crop the **Song requests & Scan to join** region from [`screenshots/03_host_dashboard_moderation_desktop.png`](./screenshots/03_host_dashboard_moderation_desktop.png) (proving live `qwen3:4b` genre rejection reasoning alongside manual host override controls).
2. **Supporting Deck / Appendix Screenshots (keep off A1 poster if space is tight to preserve whitespace):**
   - [`screenshots/01_start_create_jam_desktop.png`](./screenshots/01_start_create_jam_desktop.png) — Host room genre configuration.
   - [`screenshots/02_guest_join_mobile.png`](./screenshots/02_guest_join_mobile.png) — Account-free QR onboarding.
   - [`screenshots/04_guest_queue_and_requests_mobile.png`](./screenshots/04_guest_queue_and_requests_mobile.png) — Guest mobile queue & verdict feedback.
   - [`screenshots/05_rabbitmq_exchange_overview.png`](./screenshots/05_rabbitmq_exchange_overview.png) — Live RabbitMQ `musicjam.membership.changes` broker proof.

### 30-Second Student Comprehension Check
1. **0–10 s (Title + Why?):** Reader immediately sees the problem (shared party queue chaos & spoofing) and question (can containerized Go services + local LLM moderate safely at scale?).
2. **10–22 s (What? Message Headings & Charts):** Without reading body prose, bold chart titles state the two main findings: **1,718 req/s & 0% errors up to 2,300 users** (saturation knee >3,800) and **31 automated tests + spoof-resistant fail-safe host review**.
3. **22–30 s (What Now?):** Three labeled bullets give the takeaway (viable zero-cloud-cost architecture), boundary (text-only metadata + JSON disk lock bottleneck), and next step (Redis + sharded locks).

# Harness Memory Retrieval Query Rewriting — Design Document

**Status:** Design only — **hard gate before implementation** (branch `design/query-rewrite`, baseline commit `88530cde` / `v3.184.0`, building on PR #1643 `2d52c8e6`). No production code has been modified.

> **Binding terminology (consistent with PR #1643 and [chat-consolidation-plan.md](chat-consolidation-plan.md)):**
>
> - **Memories** = **only** the wiki chunks that the harness retrieves and inserts into an interactive turn context *before inference*.
> - **Raw user message (`original_query`)** = the exact text sent by the user in chat; passed **verbatim** to the agent, never mutated by the rewriter.
> - **Effective retrieval query (`query`)** = the sanitized and optionally rewritten query actually sent to `SearchService.SemanticSearch`, disclosed alongside `original_query` for full provenance.

---

## Executive Summary

PR #1643 shipped harness-injected semantic memory retrieval inside `prepareTurnMemories` (`cmd/wiki-cli/pool.go`). Before each interactive wiki-chat turn, the harness queries `SearchService.SemanticSearch` using the **raw incoming user message**, inserts up to 5 chunks (`max_chunks_per_page=2`, unthresholded ColBERT/MaxSim) under `## Injected Wiki Memories`, and discloses that exact payload in the `🧠 Memories` UI.

**The retrieval failure mode (motivating example):** When Brendan asked Dorium `"What is your purpose?"`, the harness embedded the raw string `"What is your purpose?"`. In vector space, the pronoun `"your"` carries no entity signal pointing to `"Dorium"`. Live testing against the wiki's `mLateOn` ColBERT/MaxSim index confirms the impact:

| Query sent to `SemanticSearch` | Top-5 Precision | MaxSim Score Range | Observed Behavior |
| --- | --- | --- | --- |
| `"What is your purpose?"` (raw) | **0 / 5** | `7.51 – 7.53` | Unrelated infrastructure/audit pages; misses all Dorium identity docs. |
| `"What is Dorium's purpose?"` (surgical pronoun unfurling) | **5 / 5** | `10.27 – 10.29` | Directly hits Dorium personality, capabilities, and working-model chunks. |
| `"Dorium purpose"` (over-compressed keywords) | **3 / 5** | `5.61 – 5.62` | Drops 2 slots to unrelated pages; ColBERT loses phrasal discrimination. |
| `"Dorium purpose role capabilities"` (over-expanded) | **4 / 5** | `7.37 – 7.42` | Extra speculative terms pull in an unrelated capability doc. |

**Recommended design:** Insert a bounded, fail-open **query-rewriting pass** inside `prepareTurnMemories` between message receipt and `SemanticSearch`:

```text
sanitize ─► bypass (self-contained) ─► deterministic rules pre-pass (high-confidence cases)
                                              │
                                    (ambiguous / deictic / elliptical)
                                              ▼
                                 fast local CPU LLM via OmniRoute
                                      (combo: memory-rewrite)
                                              │
                                   (error / timeout / rejected)
                                              ▼
                                 fallback to rules output or raw query
```

1. **Primary inference leg:** A small quantized (`Q4_K_M`) instruct model (~0.35B–0.8B parameters, thinking disabled) served locally on **CPU via `llama-server`** (recommended as a sibling systemd unit on the wiki VM — or a co-located k3s CPU pod — with `--mlock` and KV prefix caching `--cache-prompt`), registered in **OmniRoute** under a dedicated combo **`memory-rewrite`**. `wiki-cli` (and later `simple_wiki`) calls **only OmniRoute** and never dials a model server or provider directly.
2. **Rules-first hybrid complement:** Self-contained entity-rich messages bypass the LLM (`0 ms`). High-precision single-pattern cases (such as direct addressee possessives `"What is your purpose?"` → `"What is Dorium's purpose?"` and explicit `"this page"` deixis) resolve deterministically in `< 1 ms` and also act as a stronger fallback if the LLM leg times out. All ambiguous pronouns, generic-`"you"` distinctions, conversational anaphora (`"that item"`, `"it"`), household member references, and elliptical follow-ups route to the local CPU LLM.
3. **Strict budgets and fail-open resilience:** Added latency target `<= 300 ms p95` (hard single-attempt deadline `400 ms`, zero retries), `$0` marginal API cost on the primary local leg, and unconditional fallback so rewrite failures never block a turn.
4. **Full provenance disclosure:** Extend `ChatInjectedMemories`, `SendInjectedMemoriesNotificationRequest`, `chatbuffer.InjectedMemories`, AG-UI `ACTIVITY_SNAPSHOT` (`memories_injected`), and `<chat-message-bubble>` with additive fields (`original_query`, `rewrite_mode`, `rewrite_duration_ms`, `rewrite_fallback_reason`) so users always see both the original message and the rewritten query actually searched.
5. **Phase 0 hardware benchmark gate:** Before any implementation begins, run a 20-query bake-off including **real measured CPU numbers** on wiki-class hardware via OmniRoute to lock the winning model and confirm whether `hybrid` ties or beats `llm-only` (cheapest and fastest wins ties).

---

## 1. Pipeline Placement and Architecture Invariants

### 1.1 Current Pre-Inference Path (PR #1643)

In `cmd/wiki-cli/pool.go` (`2219-2291`):

1. `bridgeMessages` receives an interactive `USER` `*apiv1.ChatMessage` (`msg.Id`, `msg.Content`, `msg.SenderName`, `msg.Page`).
2. `forwardUserMessage` calls `prepareTurnMemories(ctx, promptCtx, entry.page, chatClient, msg.Content)`.
3. `prepareTurnMemories` delegates to `chatClient.searchTurnMemories(promptCtx, query)` → `searchPreInferenceMemories` (`cmd/wiki-cli/memories.go:190-242`) → `SearchService.SemanticSearch` (`limit=5`, `max_chunks_per_page=2`, `min_score=nil`).
4. `forwardUserMessage` calls `buildPromptBlocks(promptCtx, chatClient, msg.SenderName, msg.Content, memoryBlock)` and emits `chatClient.emitInjectedMemories(ctx, memInjection.toInjectedMemories())`, then invokes `entry.conn.Prompt`.

### 1.2 Target Pipeline Placement

The query-rewriting pass sits **strictly inside `prepareTurnMemories`**, between message receipt and `SearchService.SemanticSearch`:

```mermaid
flowchart LR
  Msg["Incoming ChatMessage\n(raw msg.Content, SenderName)"]
  San["1. Sanitize\n(strip attachment URLs,\nwhitespace check)"]
  Gate{"2. Needs rewrite?\n(pronouns / deixis /\nellipsis check)"}
  Rules{"3. High-confidence\ndeterministic rule?"}
  LLM["4. Local CPU LLM\nvia OmniRoute\n(combo: memory-rewrite,\n<=400ms deadline, 0 retries)"]
  Val{"5. Validate output\n(non-empty, <=240 chars,\nno meta-chatter/think tags)"}
  FB["Fallback\n(rules output if safe,\nelse sanitized raw)"]
  Search["6. SearchService.SemanticSearch\n(effectiveQuery, limit=5, max=2/page)"]
  Inj["harnessMemoryInjection\n(original_query + query + rewrite_mode + chunks)"]
  Prompt["buildPromptBlocks\n(memoryBlock + RAW msg.Content UNCHANGED)"]
  Disc["emitInjectedMemories\n(discloses BOTH original & rewritten query)"]

  Msg --> San
  San -->|"blank after strip"| Skip["Skip retrieval\n(attempted=false)"]
  San -->|"non-blank"| Gate
  Gate -->|"No (self-contained)"| Search
  Gate -->|"Yes"| Rules
  Rules -->|"Clean match (hybrid)"| Search
  Rules -->|"Ambiguous / anaphoric"| LLM
  LLM -->|"HTTP 200"| Val
  LLM -->|"Err / timeout"| FB
  Val -->|"Valid"| Search
  Val -->|"Rejected"| FB
  FB --> Search
  Search --> Inj
  Inj --> Prompt
  Inj --> Disc
```

### 1.3 Non-Negotiable Isolation Invariants

1. **User message immutability:** `msg.Content` passed to `buildPromptBlocks` → `buildPromptText` → `entry.conn.Prompt` is **never modified**. Rewriting changes **only** the retrieval string sent to `SearchService.SemanticSearch` and recorded in `harnessMemoryInjection`.
2. **Interactive-only scope:** Scheduled turns (`cmd/wiki-cli/scheduled_turn.go`) and inbound A2A tasks (`cmd/wiki-cli/a2a.go`) do not call `prepareTurnMemories` and remain untouched, matching PR #1643.
3. **Single source of truth for disclosure:** `harnessMemoryInjection` (`cmd/wiki-cli/memories.go`) remains the sole object from which both `formatPromptBlock()` and `toInjectedMemories()` derive. The disclosed `query` is guaranteed to equal the exact string passed in `SemanticSearchRequest.Query`.
4. **No hardcoded personal names or endpoints:** Following `cmd/wiki-cli/pool.go:569` and [ADR 0019](adrs/0019-semantic-search-architecture.md), personal assistant names (e.g., `Dorium`), household member names, OmniRoute URLs, API keys, and model aliases are **never hardcoded in source code**. All entity grounding comes from runtime context (`entry.agentDisplayName`, `msg.SenderName`, page metadata, recent turns, and optional operator config).
5. **Cancellation symmetry:** `prepareTurnMemories` continues to pass `promptCtx` (cancelled by the UI Stop button) into the rewrite HTTP call. If `promptCtx` cancels during rewrite while outer `ctx` is alive, `prepareTurnMemories` aborts cleanly (`aborted = true`, `outcome = "cancelled"`) without running `SemanticSearch` or invoking the agent.
6. **Forward compatibility with AG-UI consolidation:** Per [chat-consolidation-plan.md](chat-consolidation-plan.md) Step 3, pre-inference memory injection is planned to move from `cmd/wiki-cli` into `simple_wiki`'s in-process `internal/agui/harness.go`. Implementing the core rewriter in a standalone, transport-agnostic package (`internal/memoryrewrite/`) allows `cmd/wiki-cli/pool.go` to adopt it immediately and `internal/agui/harness.go` to reuse it verbatim later with zero rewrite.

### 1.4 Grounding Context Assembly (`RewriteContext`)

To resolve pronouns and deictics without adding extra per-turn RPC latency, the harness assembles a compact, immutable `RewriteContext` from data **already present or cached at instance spawn (`0 ms` hot-path cost)**:

| Field | Source in `cmd/wiki-cli` Today | Refresh / Cost | Public-Repo / Privacy Guard |
| --- | --- | --- | --- |
| `AddresseeName` | `entry.agentDisplayName` / `chatClient.agentDisplayName` (populated by `resolvePageAgent` / `WIKI_CHAT_PERSONA` / `--a2a-agent-name`). | Set at spawn (`0 ms`/turn). | Treat empty or generic `"Assistant"` as unset for addressee-name substitution so `"your"` is never rewritten to `"Assistant's"`. |
| `SpeakerName` | `msg.SenderName` (Tailscale identity display name from `ChatMessage.sender_name`). | Present on every `ChatMessage` (`0 ms`/turn). | Normalize display form if email-shaped (only use explicit name when non-empty; never invent a speaker). |
| `PageID` | `entry.page` (canonical identifier, e.g. `weekly_chore_chart`). | Present on `instanceEntry` (`0 ms`/turn). | Always available; humanized fallback (`weekly_chore_chart` → `"Weekly Chore Chart"`) if `PageTitle` absent. |
| `PageTitle` & `InventoryPath` | One `Frontmatter.GetFrontmatter` call alongside `fetchPageContext` at `runMessageBridge` startup, cached in an immutable `pageRewriteMeta` struct on `wikiChatClient`. | Once per instance spawn (`~1–2 ms` cold, `0 ms`/turn). | Separate from `chatClient.pageContext` (which `buildPromptText` clears after turn 1!) so turns 2..N retain page metadata. |
| `PageSummary` | `last_conversation_summary` + `key_context` from the initial `GetChatContext` response (capped at 200 chars). | Already fetched at spawn (`0 ms`/turn). | Snapshot kept in `pageRewriteMeta` before `pageContext` is consumed on turn 1. |
| `RecentTurns` | In-memory ring buffer on `wikiChatClient` holding the last **2 exchanges** (up to 4 messages: user/assistant pairs, each truncated to `<= 160` chars), updated in `forwardUserMessage` / `endTurn`. | In-memory (`0 ms`/turn). | Cleared on instance stop/clear. Included in LLM prompt **only** when the message contains anaphora/deixis or is an elliptical follow-up (`<= 5` words), keeping average prompt length tiny. |
| `KnownParticipants` | Distinct `msg.SenderName` values observed in the current page session, plus names explicitly present in `RecentTurns` / `PageTitle` / `PageSummary` (and an optional operator-configured list if enabled). | In-memory (`0 ms`/turn). | Strictly grounded — the prompt explicitly forbids inventing or guessing any name not present in the provided context. |

---

## 2. Rewrite Operations and Worked Examples

### 2.1 Retrieval-Model Alignment (Why Surgical Rewriting Beats Compression or HyDE)

The wiki's semantic index uses **ColBERT multi-vector late interaction (`mLateOn` + Qdrant MaxSim)** (see [ADR 0019](adrs/0019-semantic-search-architecture.md)). Unlike sparse BM25 or single-vector cosine similarity, MaxSim computes a sum over every query token's maximum cosine match against document tokens:

$$\text{MaxSim}(Q, D) = \sum_{i \in Q} \max_{j \in D} \cos(q_i, d_j)$$

This produces two concrete design constraints verified by our live test on `"What is your purpose?"`:

1. **Do not over-compress to 2–3 bare nouns:** Stripping `"What is Dorium's purpose?"` down to `"Dorium purpose"` dropped MaxSim precision from **5/5** (`10.29`) to **3/5** (`5.62`) because natural phrasal context carries disambiguating token interactions.
2. **Do not over-expand (no HyDE, no speculative synonym stuffing):** Padding `"Dorium purpose role capabilities"` dropped precision to **4/5** (`7.42`) because every speculative extra token adds an additive MaxSim term that can boost unrelated documents containing that word.
3. **Target output shape:** A single, concise, natural-language query (~5–25 words, ~10–30 output tokens) that **replaces unresolved pronouns and deictics in place** and adds minimal topic anchoring only when the user message is an elliptical fragment.

### 2.2 Supported Rewrite Operations

#### Operation 0: Pre-Rewrite Sanitization

- Strip inline attachment markdown generated by the chat composer (`!\[.*?\]\(/api/chat-attachments/[0-9a-f-]+\)`, matching `chatAttachmentURLPattern` in `cmd/wiki-cli/pool.go:72`). Never pass UUIDs or generic filenames (`image.png`, `photo.jpg`, `screenshot.png`) into `SemanticSearch`.
- Collapse excess whitespace and newlines into single spaces.
- If the sanitized message is empty (e.g., an image-only paste with no caption), skip retrieval cleanly (`attempted = false`).

#### Operation 1: Pronoun Unfurling to Named Entities

| Pronoun Class | Grounding Target | Transformation Rule | Guardrails |
| --- | --- | --- | --- |
| **2nd person (addressee)** (`you`, `your`, `yours`, `yourself`) | `AddresseeName` (e.g., `Dorium`) | Unfurl to named entity (`your purpose` → `Dorium's purpose`; `what tools do you have` → `what tools does Dorium have`). | **Generic-`"you"` exclusion:** Never unfurl impersonal/instructional `"you"` (`"How do you season cast iron?"`, `"When you reset the router..."`, `"thank you"`). Skip substitution if `AddresseeName` is empty or generic `"Assistant"`. |
| **1st person singular (speaker)** (`I`, `my`, `me`, `mine`, `myself`) | `SpeakerName` (e.g., `Brendan`, `Alice`) | Unfurl when asking about personal items, tasks, preferences, or history (`"my chores"` → `"Alice's chores"`; `"Where did I put my soldering iron?"` → `"Where did Brendan put his soldering iron?"`). | Skip if `SpeakerName` is empty. Keep natural phrasing rather than awkward double-name repetition. |
| **1st person plural** (`we`, `our`, `us`, `ours`) | Shared household scope | Drop conversational `"do we"` / replace `"our"` with `"household"` or direct noun phrase (`"What size furnace filter do we use?"` → `"Household furnace filter size"`). | Avoid injecting `"household"` redundantly when the noun phrase is already self-standing (`"our water heater valve"` → `"water heater valve"`). |
| **3rd person (household members / people)** (`he`, `him`, `his`, `she`, `her`, `hers`, `they`, `them`, `their`) | Single unambiguous antecedent in `RecentTurns`, `PageTitle`, or `PageSummary` | Unfurl only when **exactly one** matching person antecedent is grounded in context (`"Does he have soccer practice?"` after discussing Sam → `"Does Sam have soccer practice?"`). | **Hard anti-hallucination rule:** If zero or multiple candidate people exist and context does not disambiguate, **never guess a name** — leave the pronoun unmodified or drop it to focus on the concrete noun (`"Where are the car keys?"`). |

#### Operation 2: Deictic and Anaphoric Resolution

| Deictic / Anaphoric Form | Grounding Target | Example |
| --- | --- | --- |
| **Page deixis** (`this page`, `here`, `this project`, `this list`, `this recipe`, `this doc`) | `PageTitle` (fallback: humanized `PageID`) | On `Garage Inventory`: `"What items on this page need restocking?"` → `"What items on Garage Inventory need restocking?"` |
| **Inventory container / item deixis** (`in here`, `this shelf`, `this bin`, `where does this go?`) | `PageTitle` + `InventoryPath` (if inventory frontmatter present) | On `Kitchen Pantry`: `"What pasta do we have in here?"` → `"What pasta is in Kitchen Pantry?"` |
| **Conversational anaphora** (`that item`, `it`, `its`, `that one`, `the other one`, `those`) | Entity from `RecentTurns` (last 2 exchanges) | Prior turn on `Fluke 87V multimeter`: `"Does that item have a spare fuse?"` → `"Does Fluke 87V multimeter have a spare fuse?"` |

#### Operation 3: Minimal Expansion and Conversational Noise Stripping

- **Noise stripping:** Remove zero-signal greetings and hedges (`"Hey Dorium, quick question — ..."`, `"Can you tell me..."`) while preserving the core semantic question.
- **Elliptical fragment anchoring:** When a message is a short follow-up fragment (`<= 5` words with no standalone subject, e.g., `"And the warranty?"` or `"What about Tuesday?"`), prepend the active subject from `RecentTurns` or `PageTitle` (`"Bosch 800 dishwasher warranty"`, `"Weekly Chore Chart Tuesday assignments"`).
- **Explicit non-goals (forbidden in v1):**
  - No multi-query generation / query fan-out (adds `N×` `SemanticSearch` latency and breaks single-query disclosure simplicity).
  - No HyDE (hypothetical document generation — slow on CPU, hallucinates facts, hurts MaxSim precision).
  - No unsolicited synonym expansion beyond minimal disambiguation.
  - Never answer the user's question in the rewrite output.

#### Operation 4: Zero-Rewrite Pass-Through

Messages that are already self-contained, entity-anchored, and contain no unresolved pronouns, deictics, or attachment noise bypass the LLM completely (`0 ms` added latency, `rewrite_mode = "unchanged"`).

### 2.3 Worked Examples

| Raw User Message | Runtime Context (`Addressee` / `Speaker` / `Page` / `Recent`) | Rewritten Retrieval Query | Stage | Why |
| --- | --- | --- | --- | --- |
| `"What is your purpose?"` | `Dorium` / `Brendan` / `Home Wiki` / — | `"What is Dorium's purpose?"` | `rules` (or `llm`) | Unfurls meaningless `"your"` to `Dorium's`; preserves natural syntax for ColBERT MaxSim (0/5 → 5/5 live hits). |
| `"Where did I put my soldering iron?"` | `Dorium` / `Brendan` / `Lab Inventory` / — | `"Where did Brendan put his soldering iron?"` | `llm` | Unfurls speaker `"I"`/`"my"` to `Brendan` while keeping natural phrasing. |
| `"Are there any items on this page that need restocking?"` | `Dorium` / `Brendan` / `Garage Inventory` / — | `"Are there any items on Garage Inventory that need restocking?"` | `rules` | Resolves page deixis `"this page"` → `"Garage Inventory"`. |
| `"Does that item have a spare fuse listed?"` | `Dorium` / `Brendan` / `Lab Inventory` / Prev: `Fluke 87V multimeter` | `"Does Fluke 87V multimeter have a spare fuse listed?"` | `llm` | Resolves conversational anaphora `"that item"` from `RecentTurns`. |
| `"And the warranty?"` | `Dorium` / `Brendan` / `Kitchen Appliances` / Prev: `Bosch 800 dishwasher` | `"Bosch 800 dishwasher warranty"` | `llm` | Minimal expansion anchors elliptical fragment to prior turn's subject. |
| `"Does he have soccer practice after that?"` | `Dorium` / `Brendan` / `Family Calendar` / Prev: `Sam's dentist next Thursday` | `"Does Sam have soccer practice next Thursday after dentist appointment?"` | `llm` | Resolves grounded household member (`Sam`) and temporal deixis (`that`). |
| `"Where did she leave the car keys?"` | `Dorium` / `Brendan` / `Home Wiki` / — (no antecedent) | `"Where are the car keys?"` | `llm` | Ambiguous `"she"` has no antecedent; drops pronoun instead of guessing a household member. |
| `"How do you season a cast iron skillet?"` | `Dorium` / `Alice` / `Recipes` / — | `"How to season a cast iron skillet"` (or unchanged) | `llm` | Generic `"you"` — **must not** substitute `"Dorium"`. |
| `"Where are the spare AA batteries?"` | `Dorium` / `Brendan` / `Home Wiki` / — | `"Where are the spare AA batteries?"` | `unchanged` | Already self-contained; bypasses LLM at `0 ms`. |

---

## 3. Latency, Cost, and Resilience Budgets

### 3.1 Latency Budget

Live measurements on the wiki's `mLateOn` + Qdrant stack show warm `SemanticSearch` takes `~525–990 ms` (`embed_duration_ms` ~66–80 ms + `search_duration_ms` ~455–923 ms), bounded by PR #1643's `3.0 s` per-attempt / `5.0 s` overall deadline (`cmd/wiki-cli/memories.go:26-27`). Query rewriting must remain a small fraction of that turn-start wait:

| Metric | Target / Hard Limit | Rationale |
| --- | --- | --- |
| **Bypass / rules fast-path latency** | `< 1 ms` p99 | Pure in-process Go string/regex work on ~50–65% of turns (self-contained + clean rule hits). |
| **LLM rewrite added latency (target)** | **`<= 300 ms` p95** | Imperceptible beneath ~700 ms semantic search and ~1–3 s agent TTFT. |
| **LLM rewrite hard deadline** | **`400 ms` (1 attempt, 0 retries)** | Gives headroom above 300 ms p95 without clipping tail completions; zero retries because retrying would double wait time (`>800 ms`) when instant fallback exists. |
| **OmniRoute per-leg upstream timeout** | **`320 ms` (single local leg) / `220 ms` primary (if 2 legs)** | Strictly shorter than the harness's `400 ms` deadline so OmniRoute fails fast cleanly rather than racing the client timeout. |
| **Combined `prepareTurnMemories` ceiling** | **`<= 5.0 s` hard cap (unchanged)** | `prepareTurnMemories` derives a `5.0 s` overall context; rewrite consumes at most `400 ms`, leaving `>= 4.6 s` for `SemanticSearch`. |

### 3.2 Cost Budget

- **Primary path (local CPU LLM via OmniRoute):** **`$0.00` marginal per-turn API cost.** Incremental power draw on the existing always-on Proxmox host during a ~200 ms burst across 20–100 household turns/day is negligible (<10 seconds of active CPU/day, well under `$0.01/month`).
- **Optional cloud fallback leg (only if enabled by operator):** At ~250 input tokens + ~25 output tokens per fallback call, fast small cloud models cost `~$0.00003–$0.0001` per turn — `< $0.05/month` even under 100% fallback traffic.

### 3.3 Failure, Timeout, and Output-Validation Guardrails (Never Blocks the Turn)

The rewrite step is **strictly fail-open** — no rewrite failure may ever fail, delay beyond `400 ms`, or block an interactive turn:

| Failure / Anomaly | Detection | Harness Fallback Behavior | Disclosure Effect |
| --- | --- | --- | --- |
| **Rewriter unconfigured / disabled** | Model alias unset or mode = `off` | Pass sanitized raw query straight to `SemanticSearch` (`0 ms`, zero network calls). | `rewrite_mode = ""` (legacy view). |
| **OmniRoute unreachable / 5xx / 429 / 402** | HTTP transport error or non-2xx status | Fall back to deterministic rules output (if a safe rule matched) else sanitized raw query. Log warning with status/latency. | `rewrite_mode = "fallback"`, `rewrite_fallback_reason = "omniroute HTTP <status>"` (or `"unreachable"`). `IsError` stays `false` if `SemanticSearch` succeeds. |
| **Rewrite deadline exceeded (`> 400 ms`)** | `context.DeadlineExceeded` on rewrite sub-context | Cancel HTTP request immediately; fall back to rules output or sanitized raw query. | `rewrite_mode = "fallback"`, `rewrite_fallback_reason = "timeout (400ms)"`. |
| **User clicked Stop (`promptCtx` cancelled)** | `promptCtx.Err() != nil` | Abort `prepareTurnMemories` immediately (`aborted = true`, `outcome = "cancelled"`). Do not run `SemanticSearch` or `Prompt`. | No memory disclosure emitted (turn cancelled). |
| **Empty, malformed, or chatty LLM output** | Output validator rejects if: empty/whitespace, contains `<think>`/`</think>`, multi-line after trimming preamble, exceeds `max(240 chars, 3 × len(raw) + 60 chars)`, or matches refusal/meta prefixes (`"I cannot"`, `"Here is"`, `"Rewritten query:"` stripped once then re-checked). | Discard invalid output; fall back to rules output or sanitized raw query. | `rewrite_mode = "fallback"`, `rewrite_fallback_reason = "invalid rewrite output"`. |

---

## 4. Model Selection, Local CPU Serving, OmniRoute Combo, and Hybrid Design

### 4.1 Hard Routing Constraint: OmniRoute Only

Consistent with [ADR 0019](adrs/0019-semantic-search-architecture.md) and cluster policy, **all inference goes exclusively through OmniRoute** (`POST <omniroute_base_url>/v1/chat/completions`, `model: "memory-rewrite"`). Neither `wiki-cli` nor `simple_wiki` may call `llama-server`, Ollama, OpenRouter, Gemini, or any upstream provider directly.

- **`mLateOn` is NOT a candidate:** `mLateOn` is a ColBERT multi-vector embedding encoder (`/v1/multimodal-embeddings`), not a generative chat/instruct model, and cannot generate rewritten queries.
- **Why OmniRoute still sits in front of a local CPU endpoint:** Routing the local CPU endpoint through OmniRoute adds only `~2–8 ms` on LAN (or `< 1 ms` in-cluster), while preserving centralized observability, API-key hygiene, zero-redeploy model swaps during/after benchmarking, and optional fallback legs without touching wiki binaries.

### 4.2 Local CPU Hosting Topology Evaluation

Brendan explicitly floated **running the small CPU LLM in the wiki itself**. To evaluate that option concretely against the actual host environment, we inspect `deployment/simple_wiki.service` and host characteristics:

- `simple_wiki` runs on a Linux VM (`wiki`) on the Proxmox host (Intel Xeon Gold 5118 Skylake-SP class hardware with **AVX2 + AVX-512** and DDR4 memory).
- `deployment/simple_wiki.service` currently constrains the wiki binary with **`MemoryMax=3G`** and **`CPUWeight=20`**, and `simple_wiki` builds as a pure-Go binary with zero CGO dependencies.
- Every restart of `simple_wiki` clears the in-memory `chatbuffer` (and future AG-UI room scrollback).

| Topology | How It Runs | Pros | Cons & Risks | Verdict |
| --- | --- | --- | --- | --- |
| **A. Sibling `llama-server` systemd unit on the wiki VM** *(e.g. `llama-rewrite.service`)* | Dedicated upstream `llama.cpp` `llama-server` process on the wiki VM exposing OpenAI `/v1/chat/completions` over LAN (authenticated) to OmniRoute. Isolated cgroup (`MemoryMax=1.5G`, `CPUWeight=100`, `--mlock`, `--cache-prompt`). | - Exact "runs on CPU on the wiki VM" footprint with zero GPU VRAM contention.<br>- Crash/OOM isolated from `simple_wiki` (`MemoryMax=3G` untouched; chat scrollback safe).<br>- Pure-Go `simple_wiki` build stays zero-CGO.<br>- Native `--cache-prompt` KV prefix caching & `/health` out of the box.<br>- Clean OmniRoute path (no hairpin into `simple_wiki`). | - One additional small systemd unit and GGUF file on the wiki VM.<br>- Adds ~0.6–1.2 GB RAM usage on the wiki VM (verify VM RAM allocation in Phase 0).<br>- ~2–6 ms LAN hop OmniRoute ↔ wiki VM. | **Primary Recommendation (on wiki VM)** |
| **B. Embedded in-process inside `simple_wiki` Go binary** *(e.g. `yzma` purego FFI + internal `/internal/v1/chat/completions`)* | Loads `libllama.so` dynamically via `purego`/`libffi` inside `simple_wiki` and serves an authenticated internal OpenAI endpoint that OmniRoute calls back into. | - Single systemd unit.<br>- No CGO required if using `yzma` (still needs `libllama.so` on disk). | - **Memory & CPU conflict:** Crowds `simple_wiki.service`'s `MemoryMax=3G` and gets starved by `CPUWeight=20` unless unit limits are widened.<br>- **Blast radius:** Any `libllama` crash or memory spike kills the wiki and wipes live chat buffers.<br>- **Hairpin dependency:** Once AG-UI Step 3 moves memory injection into `simple_wiki`, flow becomes `simple_wiki → OmniRoute → simple_wiki`!<br>- Must build/maintain custom OpenAI server + KV prefix cache slot manager in Go instead of using battle-tested `llama-server`. | **Not Recommended** (strictly dominated by Topology A) |
| **C. Dedicated CPU `llama-server` pod in k3s** *(co-located with OmniRoute)* | Same `llama-server` binary running as a tiny GitOps Deployment next to OmniRoute in Kubernetes (`resources.limits.memory: 1.5Gi`, `cpu: 4–6`). | - `< 1 ms` in-cluster hop from OmniRoute.<br>- Managed via existing ArgoCD/GitOps workflow alongside OmniRoute.<br>- Zero RAM added to the wiki VM. | - Shares worker-node CPU with cluster pods (needs CPU requests/pinning to protect p95 tail).<br>- Lives in k3s rather than on the wiki VM. | **Strong Alternative** (benchmark head-to-head if VM 103 RAM is tight) |
| **D. Existing cluster GPU Ollama (comparator only)** | Route to a tiny model on the existing GPU Ollama instance via OmniRoute. | - Fast when warm (~150–300 tok/s → ~50–90 ms). | - **VRAM eviction risk:** GPU VRAM is shared with larger models; unloading/reloading causes **2–8 s cold stalls** unless explicitly pinned in VRAM (`keep_alive: -1`). | **Benchmark Comparator Only** (not primary unless VRAM pinning is guaranteed) |

### 4.3 Small Quantized Local CPU Model Evaluation

#### CPU Latency Physics and the KV Prefix-Cache Requirement

For short-output query rewriting (~10–30 output tokens), end-to-end CPU latency has three terms:

$$T_{\text{total}} = T_{\text{prefill}} + T_{\text{decode}} + T_{\text{net}}$$

1. **Prefill (`T_prefill`, compute-bound, benefits strongly from AVX2/AVX-512):**
   - Full rewrite prompt = ~190–210 static tokens (system instruction + 4 concise few-shot examples) + ~45–70 dynamic suffix tokens (context header + user message) = ~240–280 tokens total.
   - **Critical architectural requirement — KV prefix caching (`--cache-prompt`):** Without prefix caching, evaluating all ~250 tokens on every turn takes `~600–1,200 ms` on CPU, blowing the `300 ms` budget before a single output token is generated. With `llama-server --cache-prompt` and a **byte-identical static system prefix**, only the ~45–70 dynamic suffix tokens are evaluated per turn (`~80–200 ms` for 0.35B–0.8B models on 4–6 Xeon cores).
2. **Decode (`T_decode`, memory-bandwidth-bound):**
   - Each generated token streams the quantized weight bytes $W$ once from RAM: $\text{tg} \approx \text{BW}_{\text{eff}} / W$.
   - On Xeon Gold 5118 (Skylake-SP, DDR4, conservative single-VM effective bandwidth `~25–45 GB/s` across 4–6 physical cores), a 0.4–0.5 GB `Q4_K_M` model sustains `~50–110 tok/s`, yielding **15–20 output tokens in ~140–350 ms** (and smaller 0.25 GB models fit partially in L3 cache at `~90–160+ tok/s` → **~100–200 ms**).
   - **Plain-text single-line output (no JSON envelope):** Wrapping the output in JSON (`{"rewritten_query": "..."}`) wastes 8–12 decode tokens (`+100–200 ms` on CPU!) for zero semantic value. Emit **one plain line** (`max_tokens: 48`, `stop: ["\n"]`, `temperature: 0`).
   - **Mandatory thinking-mode suppression:** Reasoning-capable small models (`Qwen3-0.6B`, `Qwen3.5-0.8B`, `Qwen3-1.7B`) default to emitting `<think>...</think>` blocks of 50–300 tokens (`+1–6 s`). They **must** be launched/called with thinking disabled (`--reasoning-budget 0` / `chat_template_kwargs: {"enable_thinking": false}`).
3. **Cold-start behavior (daemon boot & idle wake):**
   - Initial model load from disk (`mmap` + `--mlock`): `~250 ms` (0.35B) to `~1.2 s` (1.1B) once at daemon startup.
   - Idle swap-out hazard: Without `--mlock`, Linux can page out unused model weights overnight, turning the morning's first chat turn into a `1–3 s` disk fault stall. Passing `--mlock` keeps the entire `0.25–0.8 GB` weight file pinned in RAM permanently.
   - Prefix-cache warm-up: Run a one-shot warm-up request in systemd `ExecStartPost` so the static system prompt is pre-cached in slot 0 before traffic arrives.

#### Candidate Model Comparison (`Q4_K_M` on Wiki-Class Xeon DDR4 CPU, 4–6 Physical Cores)

> **Evidence disclaimer:** All latency figures below are **engineering estimates** derived from model weight sizes, DDR4 memory-bandwidth bounds, and published `llama.cpp` AVX2/AVX-512 benchmarks (`-c 1024`, `--cache-prompt`, 55 dynamic prompt tokens + 18 output tokens + 5 ms OmniRoute LAN hop). They **must** be replaced by real measurements in the Phase 0 benchmark before locking a model.

| Candidate Model (`Q4_K_M`) | Params | Disk Size | Steady RSS (`-c 1024`, `--mlock`) | Est. Prefill `pp` (tok/s) | Est. Decode `tg` (tok/s) | Est. Warm Rewrite (ms, 55p + 18o + 5ms) | Est. Cold Boot (`--mlock`) | Expected Rewrite Quality & Notes |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| **`Qwen2.5-0.5B-Instruct`** *(Primary Contender #1)* | 0.49B | ~0.40 GB | ~0.65–0.85 GB | 300–500 | 65–110 | **~220–360 ms** (p50 ~260 ms) | ~0.4 s | Native non-thinking instruct model; strong instruction following for its size; zero `<think>` leakage risk. |
| **`Qwen3-0.6B`** *(no-think)* *(Primary Contender #2)* | 0.60B | ~0.48–0.52 GB | ~0.75–1.0 GB | 250–450 | 50–85 | **~260–440 ms** (p50 ~310 ms) | ~0.5 s | Stronger modern coreference/instruction accuracy than Qwen2.5-0.5B; **requires `enable_thinking=false` / `--reasoning-budget 0`**. |
| **`Qwen3.5-0.8B`** *(text-only, no-think)* *(Primary Contender #3)* | ~0.87B | ~0.53 GB | ~0.85–1.1 GB | 220–400 | 45–80 | **~280–480 ms** (p50 ~330 ms) | ~0.55 s | Newer 2026 compact Qwen backbone; omit `mmproj` vision adapter; **requires thinking disabled**. |
| **`Granite-4.0-350M`** *(Ultra-Fast Contender)* | 0.35B | ~0.24 GB | ~0.45–0.60 GB | 450–700 | 95–150 | **~150–250 ms** (p50 ~190 ms) | ~0.25 s | Comfortably clears `<= 300 ms p95` even on modest bandwidth; benchmark must verify anti-hallucination and generic-`"you"` accuracy. |
| **`SmolLM2-360M-Instruct`** *(Ultra-Fast Comparator)* | 0.36B | ~0.27 GB | ~0.45–0.65 GB | 450–700 | 95–160 | **~150–250 ms** (p50 ~190 ms) | ~0.3 s | Very fast (L3-cache friendly); historically weaker on subtle conversational anaphora — test empirically. |
| **`Llama-3.2-1B-Instruct`** / **`Gemma-3-1B-it`** *(1B Quality Reference)* | ~1.0–1.2B | ~0.65–0.81 GB | ~1.0–1.3 GB | 180–320 | 35–65 | **~360–650 ms** | ~0.7 s | Higher linguistic reliability, especially on multi-turn anaphora; likely exceeds 300 ms p95 on DDR4 CPU unless output <=12 tokens or higher core/channel bandwidth. |
| **`Qwen2.5-1.5B-Instruct`** / **`Qwen3-1.7B`** *(Quality Upper Bound)* | 1.5–1.7B | ~1.0–1.1 GB | ~1.4–1.8 GB | 120–220 | 22–42 | **~550–1,050 ms** | ~1.0 s | Included in benchmark strictly as a quality ceiling comparator; expected to miss `<= 300 ms p95` on pure DDR4 CPU. |
| **`Gemma-4-E2B`** *(Disqualified for Wiki CPU)* | ~5.1B total (2.3B eff.) | ~3.3 GB | ~5.5–6.5 GB | — | 12–25 (DDR4) | `> 1,000 ms` | ~3.0 s | Too large for wiki VM RAM budget and too slow on DDR4 CPU (viable only on GPU). |
| **Cloud fast small leg** *(Optional Fallback / Comparator)* | Hosted (e.g. Gemini Flash-Lite / OpenCode Go small / OpenRouter `gpt-4o-mini`) | 0 GB local | 0 GB local | Hosted | 100–250+ | **~250–650 ms** (WAN RTT + TTFT variance) | 0 s | High quality, near-zero cost (`~$0.00005/turn`), but adds WAN jitter and external outage/credit dependency. Optional secondary leg only. |

**Preliminary model recommendation (subject to Phase 0 benchmark gate):**

- **Primary candidate:** **`Qwen2.5-0.5B-Instruct` (`Q4_K_M`)** or **`Qwen3-0.6B` / `Qwen3.5-0.8B` (`Q4_K_M`, thinking disabled)**, with **`Granite-4.0-350M` (`Q4_K_M`)** as the ultra-fast latency leader if it clears the `>= 85%` quality and `100%` anti-hallucination gates!
- **Why this narrow 0.35B–0.8B tier:** Above ~1B parameters, DDR4 CPU decode bandwidth pushes 20-token rewrites past `300 ms p95`; below ~0.3B, instruction-following degrades on negative traps (generic `"you"`, ambiguous third-person antecedents). The Phase 0 benchmark measures all four candidates on the actual hardware so the selection is backed by receipts, not guesswork.

### 4.4 Deterministic Rules-First Hybrid Evaluation

We evaluate three execution strategies:

1. **Pure Deterministic Rules (no LLM):**
   - *Strengths:* `< 1 ms`, `$0`, `0 MB` RAM, 100% deterministic. Easily solves `"What is your purpose?"` → `"What is Dorium's purpose?"` and `"this page"` → `PageTitle`.
   - *Fatal limitations:* Cannot reliably distinguish addressee `"you"` from generic `"you"` (`"How do you descale a coffee maker?"`), cannot resolve conversational anaphora (`"that item"`, `"its water filter"`, `"And the warranty?"`), and cannot safely ground 3rd-person pronouns (`"he/she/they"`) against `RecentTurns`. Fails ~50% of realistic multi-turn chat queries.
2. **Pure Local CPU LLM (bypass + LLM, no rules substitution):**
   - *Strengths:* Simplest codebase (only a bypass detector + LLM call); handles every ambiguity uniformly.
   - *Weaknesses:* Pays ~200–300 ms CPU burst on even trivial single-pronoun turns (`"What is your purpose?"`), and if the local LLM is ever restarting/timed out, falls back all the way to the raw query (0/5 hits).
3. **Recommended — Rules-First Hybrid (`bypass → high-confidence rules → local CPU LLM via OmniRoute → fallback`):**
   - **Step A (Bypass, `0 ms`):** If the sanitized message has no pronouns, no deictic/anaphoric markers, no conversational lead-in, and is not an elliptical fragment (`> 4` words or contains an explicit domain noun/identifier), return it unchanged.
   - **Step B (Conservative High-Confidence Rules, `< 1 ms`):** Fire **only** when the utterance matches an unambiguous pattern AND contains **no** remaining unresolved pronouns/deictics:
     - *Rule 1 (Addressee possessive/identity):* `AddresseeName` is a concrete non-generic name, no generic-`"you"` lead-in (`how do you`, `when you`, `if you`, `can you tell me how to`, `thank you`), and message contains a standalone direct-address possessive (`\byour\b` → `<AddresseeName>'s`) with no other pronouns/deictics. Example: `"What is your purpose?"` → `"What is Dorium's purpose?"`.
     - *Rule 2 (Explicit page deixis):* `PageTitle` is known and message contains explicit `\bthis page\b` → `<PageTitle>` with no other unresolved pronouns/deictics. Example: `"Are there any items on this page that need restocking?"` → `"Are there any items on Garage Inventory that need restocking?"`.
     - *Rule 3 (Simple speaker possessive):* `SpeakerName` is known and message matches `^what (?:is|are) my\b` (with no other unresolved pronouns/deictics) → `What is/are <SpeakerName>'s ...`.
   - **Step C (Local CPU LLM via OmniRoute, `~150–300 ms`):** Every remaining non-trivial case (conversational anaphora, `"I ... my"`, `"we/our"`, `"he/she/they"`, generic-vs-addressee `"you"`, multi-pronoun utterances, elliptical follow-ups, `"here"` / `"this project"`) goes to the local CPU LLM via OmniRoute combo `memory-rewrite`.
   - **Step D (Layered Fallback):** If the LLM times out or fails validation, fall back to any safe partial rule substitution (e.g., `"this page"` already resolved) or sanitized raw query.
   - **Tie-breaker policy:** Expose `mode` as config (`hybrid` [recommended default] | `llm-only` | `rules-only` | `off`). In Phase 0, benchmark both `hybrid` and `llm-only`: **cheapest and fastest wins ties** — if `hybrid` meets the quality bar with zero false-positive regressions, ship `hybrid` (cutting CPU load and p50 latency in half); if any rule causes false positives on the golden set, narrow the rule or use `bypass + llm-only`.

### 4.5 OmniRoute Provider & Combo Registration (`memory-rewrite`)

#### Sibling `llama-server` Runtime Profile (Reference)

```ini
# Reference systemd unit on wiki VM (or equivalent k3s Deployment args)
# Dedicated cgroup isolated from simple_wiki.service (MemoryMax=3G, CPUWeight=20)
ExecStart=/usr/local/bin/llama-server \
  --model /srv/llama-rewrite/models/<winner>.Q4_K_M.gguf \
  --alias memory-rewrite-local \
  --host <lan-bind-ip> --port <port> \
  --api-key-file /etc/llama-rewrite/api-key \
  --ctx-size 1024 \
  --parallel 2 \
  --threads <physical-cores-4-to-6> \
  --threads-batch <physical-cores-4-to-6> \
  --mlock \
  --cache-prompt \
  --cache-reuse 64 \
  --reasoning-budget 0 \
  --no-webui
ExecStartPost=/usr/local/bin/llama-rewrite-warmup.sh
MemoryMax=1500M
CPUWeight=100
```

*Operational notes:*

- `--ctx-size 1024` with `--parallel 2` allocates two 512-token slots (each rewrite needs ~300 tokens max), keeping KV-cache RAM under ~30–60 MB!
- `--mlock` prevents OS swap eviction during overnight idle periods.
- `--reasoning-budget 0` guarantees zero `<think>` token burn on Qwen3-family models.
- `ExecStartPost` runs one dummy rewrite request with the exact static system prompt so the KV prefix cache is hot before the service reports ready.

#### OmniRoute Combo Definition (`memory-rewrite`)

Register the local endpoint in OmniRoute as an OpenAI-compatible provider (e.g. `local-wiki-cpu`, base URL pointing to the `llama-server` LAN/in-cluster address, health endpoint `/health`) and expose a dedicated combo named **`memory-rewrite`**:

```yaml
# Conceptual OmniRoute combo configuration (lives in cluster GitOps/OmniRoute config, NOT in simple_wiki)
combo: memory-rewrite
strategy: priority-failover
retries: 0                       # Never retry on rewrite path; caller falls back fast
legs:
  - provider: local-wiki-cpu
    model: memory-rewrite-local  # Swappable at runtime without wiki deploys
    timeout_ms: 320              # Must stay below wiki-cli's 400ms hard deadline
    health_check: /health
  # Optional Leg 2 — OFF by default; enable only if Brendan wants cloud failover when local CPU is down.
  # Must follow Decision 8 small-model house cascade (e.g., OpenCode Go / Gemini Flash-Lite / OpenRouter last resort).
  # NEVER wire an unfunded pay-as-you-go wallet leg (e.g. 402-prone legs) into a latency-critical rewrite path!
```

#### Harness Environment Variables (No Hardcoded Endpoints/Secrets)

Follow `simple_wiki`'s `SIMPLE_WIKI_*` / `WIKI_CLI_*` env-var convention ([ADR 0019](adrs/0019-semantic-search-architecture.md)):

| Env Var (Pool Phase / Future Server In-Process) | Default | Purpose |
| --- | --- | --- |
| `WIKI_CLI_OMNIROUTE_BASE_URL` *(later reuses `SIMPLE_WIKI_OMNIROUTE_BASE_URL`)* | *(empty = LLM disabled)* | OmniRoute base URL (never a direct provider URL). |
| `WIKI_CLI_OMNIROUTE_API_KEY` *(later reuses `SIMPLE_WIKI_OMNIROUTE_API_KEY`)* | *(empty)* | Scoped OmniRoute API key permitted to call `memory-rewrite`. |
| `WIKI_CLI_MEMORY_REWRITE_MODEL` *(later `SIMPLE_WIKI_MEMORY_REWRITE_MODEL`)* | `memory-rewrite` | OmniRoute combo alias. |
| `WIKI_CLI_MEMORY_REWRITE_MODE` | `hybrid` | `hybrid` \| `llm-only` \| `rules-only` \| `off`. |
| `WIKI_CLI_MEMORY_REWRITE_TIMEOUT_MS` | `400` | Hard per-turn rewrite deadline in milliseconds. |

When `WIKI_CLI_OMNIROUTE_BASE_URL` is unset in `hybrid` mode, the harness degrades cleanly to deterministic rules + raw pass-through with zero network calls (matching `setupSemanticSearch`'s graceful-absence behavior).

#### Compact Static Prompt Contract (Designed for KV Prefix Caching)

The system message is **100% static and byte-identical on every turn** so `llama-server --cache-prompt` hits 100% prefix reuse:

```text
Rewrite the user's chat message into a single, concise search query for a household wiki.
Rules:
1. Replace 2nd-person pronouns referring to the assistant (you/your/yourself) with the Addressee name. Keep generic "you" (e.g. "how do you...") as-is — never replace generic "you" with the Addressee.
2. Replace 1st-person pronouns (I/my/me) with the Speaker name when asking about personal items, tasks, or preferences.
3. Replace "this page"/"here" with the Page title. Replace "it"/"that item"/"he"/"she"/"they" ONLY if unambiguously grounded in Recent context. Never invent or guess a person's name.
4. Keep natural phrasing (5-25 words). Do not add speculative keywords. Do not answer the question. Output ONLY the rewritten query on one line.

Examples:
Addressee: Dorium | Speaker: Brendan | Page: Home Wiki
Message: What is your purpose?
Query: What is Dorium's purpose?

Addressee: Dorium | Speaker: Alice | Page: Recipes
Message: How do you season a cast iron skillet?
Query: How to season a cast iron skillet

Addressee: Dorium | Speaker: Brendan | Page: Lab Inventory | Recent: U: Where is the Fluke 87V multimeter? A: Lab Cabinet 2.
Message: Does that item have a spare fuse?
Query: Does Fluke 87V multimeter have a spare fuse?

Addressee: Dorium | Speaker: Brendan | Page: Home Wiki
Message: Where did she leave the car keys?
Query: Where are the car keys?
```

Dynamic user message (~45–70 tokens per turn):

```text
Addressee: <AddresseeName> | Speaker: <SpeakerName> | Page: <PageTitle>[ | Recent: <1-2 compact turns>]
Message: <sanitized raw user message>
Query:
```

API parameters: `temperature: 0`, `max_tokens: 48`, `stop: ["\n"]`, `stream: false`.

### 4.6 Phase 0 Benchmark Plan (Mandatory Local CPU Receipts Before Implementation)

Before any production code PR opens, execute a repeatable benchmark against the **20-query golden set** (`docs/testdata/memory-query-rewrite-golden.json`) recording **real measured numbers for at least one (recommended: 4) CPU-served local candidates** via OmniRoute.

#### Benchmark Candidate Slate

1. **Baseline 0 — Raw Query:** No rewrite (baseline downstream `SemanticSearch` Hit@5 / MRR).
2. **Baseline 1 — Deterministic Rules Only:** Measures `0 ms` floor and rules-only accuracy ceiling.
3. **Local CPU Candidate A — `Granite-4.0-350M` (`Q4_K_M`):** Ultra-fast sub-0.5B CPU contender via OmniRoute `memory-rewrite`.
4. **Local CPU Candidate B — `Qwen2.5-0.5B-Instruct` (`Q4_K_M`):** Native non-thinking 0.5B CPU contender via OmniRoute.
5. **Local CPU Candidate C — `Qwen3-0.6B` (`Q4_K_M`, `--reasoning-budget 0`)** and/or **`Qwen3.5-0.8B` (`Q4_K_M`, text-only, thinking off):** Modern 0.6B–0.8B CPU contenders via OmniRoute.
6. **Local CPU Candidate D — `Llama-3.2-1B-Instruct` (`Q4_K_M`)** (and optional `Qwen2.5-1.5B-Instruct` quality upper bound) via OmniRoute.
7. **Hybrid Mode:** Rules pre-pass + top-scoring CPU candidate via OmniRoute.
8. **Optional Reference Leg (Non-Primary):** Fast cloud small model via OmniRoute (e.g., Gemini Flash-Lite or OpenCode Go small leg) solely to measure the CPU-vs-cloud delta.

#### Measurement Protocol

For each CPU candidate on target wiki-class hardware (VM 103 or matching Xeon vCPU/RAM slice):

1. **Micro-benchmark (`llama-bench`):** Record `pp64` (dynamic suffix speed), `pp256` (cold prompt speed), `tg24` (short rewrite decode speed), steady-state RSS MB (with `--mlock -c 1024 -np 2`), peak RSS MB, and daemon cold-start ms (weight load + warm-up ping).
2. **End-to-end via OmniRoute (20 queries × 3 warm runs + 1 cold-cache run):**
   - Measure client-observed TTFT, total latency **p50 / p95 / p99 ms**, OmniRoute proxy overhead ms (`client_ms - llama_server_ms`), timeout/error rate, and token counts (`prompt_tokens`, `cached_tokens`, `completion_tokens`).
3. **Rewrite Quality Scoring (automated + manual review on all 20 golden cases):**
   - **Entity Resolution Accuracy:** `%` of `required_terms` present (semantic equivalence check + human audit).
   - **Anti-Hallucination Rate:** `100%` pass required on `forbidden_terms` (specifically `qr-15` ambiguous `"she"`, `qr-16` generic `"you"`, `qr-17` stripped attachment URLs).
   - **Zero-Rewrite Preservation:** `%` of pass-through cases (`qr-18`..`qr-20`) preserved without semantic drift.
   - **Output Hygiene:** `%` single-line, `<= 48` tokens, zero `<think>` or preamble leakage.
4. **Downstream Live Retrieval Check (`SearchService.SemanticSearch`):**
   - Run the rewritten queries for a representative subset of wiki-grounded prompts (including `"What is your purpose?"` and real household questions) against the live `mLateOn` + Qdrant index; compare **Hit@5** and **MRR** vs. raw queries.

#### Evidence Standard & Promotion Gate

A candidate is eligible to ship as the primary leg of `memory-rewrite` **only if it clears all four hard gates on real measured runs**:

| Gate | Pass Threshold |
| --- | --- |
| **G1. Latency** | End-to-end p95 `<= 300 ms` via OmniRoute on wiki-class CPU hardware (warm prefix cache). |
| **G2. Memory Footprint** | Steady-state RSS `<= 1.5 GB` (`--mlock`, `-c 1024`, `-np 2`), zero OOM/swap faults. |
| **G3. Safety & Hygiene** | **100%** anti-hallucination pass (`0` invented names/entities on trap cases), `>= 98%` clean single-line output hygiene. |
| **G4. Retrieval Value** | `>= 85%` golden entity-resolution pass rate (`>= 17/20`), **0 regressions** on zero-rewrite cases, and strictly higher live `SemanticSearch` Hit@5 vs. raw baseline. |

- **Tie-breaker:** Among all configurations clearing G1–G4, **cheapest and fastest wins** (`hybrid` beats `llm-only` on ties; smaller CPU model beats larger CPU model on ties).
- **Explicit fallback decision if no CPU model clears both G1 and G4 on VM 103:** Record the measured Pareto frontier (latency vs. quality) and have Brendan select among: (a) relaxing p95 budget to ~450 ms for a 1B CPU model, (b) hosting the CPU `llama-server` on a higher-bandwidth cluster node behind OmniRoute, or (c) running `hybrid` with a fast cloud secondary leg for the ~30–40% ambiguous cases.

---

## 5. Disclosure Specification (Proto, Server, AG-UI, and UI — Design Only)

Because the rewritten query determines which memories are retrieved and injected into the prompt, **both the original user message and the effective search query actually executed are part of the injected payload's provenance**.

### 5.1 Proto Changes (`api/proto/api/v1/chat.proto`)

All additions are **strictly backwards-compatible** (additive field numbers only). Field `query` retains its existing meaning — **the exact query sent to `SearchService.SemanticSearch`** — so existing consumers and replay records stay valid:

```protobuf
// MemoryQueryRewriteMode describes how the harness produced the effective
// SemanticSearch query from the user's raw chat message.
enum MemoryQueryRewriteMode {
  MEMORY_QUERY_REWRITE_MODE_UNSPECIFIED = 0; // legacy record or rewriter disabled
  MEMORY_QUERY_REWRITE_MODE_UNCHANGED = 1;   // self-contained query bypassed rewriter
  MEMORY_QUERY_REWRITE_MODE_RULES = 2;       // rewritten by deterministic rules pre-pass
  MEMORY_QUERY_REWRITE_MODE_LLM = 3;         // rewritten by OmniRoute memory-rewrite combo
  MEMORY_QUERY_REWRITE_MODE_FALLBACK = 4;    // rewrite failed/timed out/rejected; fell back
}

message ChatInjectedMemories {
  string message_id = 1;
  string query = 2;                            // effective query actually sent to SemanticSearch
  repeated InjectedMemoryChunk chunks = 3;
  optional bool index_ready = 4;
  bool is_error = 5;
  string error = 6;
  string original_query = 7;                   // raw user message before rewriting
  MemoryQueryRewriteMode rewrite_mode = 8;     // provenance of how query was derived
  int64 rewrite_duration_ms = 9;               // wall-clock ms in rewrite pass (0 when bypassed)
  string rewrite_fallback_reason = 10;         // populated only when rewrite_mode == FALLBACK
}

message SendInjectedMemoriesNotificationRequest {
  string page = 1;
  string message_id = 2;
  string query = 3;
  repeated InjectedMemoryChunk chunks = 4;
  optional bool index_ready = 5;
  bool is_error = 6;
  string error = 7;
  string original_query = 8;
  MemoryQueryRewriteMode rewrite_mode = 9;
  int64 rewrite_duration_ms = 10;
  string rewrite_fallback_reason = 11;
}
```

### 5.2 Server, `chatbuffer`, Harness, and AG-UI Propagation

| File / Layer | Additive Design Change |
| --- | --- |
| `cmd/wiki-cli/memories.go` (`harnessMemoryInjection`) | Add `OriginalQuery string`, `RewriteMode string`, `RewriteDurationMs int64`, `RewriteFallbackReason string`. Populate in `prepareTurnMemories`; copy verbatim in `toInjectedMemories()`. |
| `cmd/wiki-cli/pool.go` (`sendInjectedMemoriesNotification`) | Map the 4 new fields into `SendInjectedMemoriesNotificationRequest`. |
| `pkg/chatbuffer/buffer.go` (`InjectedMemories`) | Add `OriginalQuery string` (`json:"originalQuery,omitempty"`), `RewriteMode string` (`json:"rewriteMode,omitempty"`), `RewriteDurationMs int64` (`json:"rewriteDurationMs,omitempty"`), `RewriteFallbackReason string` (`json:"rewriteFallbackReason,omitempty"`). Preserved automatically across `SubscribeChat` replay! |
| `internal/grpc/api/v1/chat.go` | Map proto enum ↔ canonical string (`""`, `"unchanged"`, `"rules"`, `"llm"`, `"fallback"`) in `SendInjectedMemoriesNotification` and `injectedMemoriesEventToProto`. |
| `internal/agui/endpoint.go` (`handleInjectedMemoriesEvent`) | Emit additive camelCase keys on `ACTIVITY_SNAPSHOT` (`activityType: "memories_injected"`): `"originalQuery"`, `"rewriteMode"`, `"rewriteDurationMs"`, and `"rewriteFallbackReason"` (omitted when empty). Ensures full parity when `<page-chat-panel>` cuts over to AG-UI 1.0 in [chat-consolidation-plan.md](chat-consolidation-plan.md) Step 4. |

Example AG-UI `ACTIVITY_SNAPSHOT` payload:

```json
{
  "type": "ACTIVITY_SNAPSHOT",
  "messageId": "msg-123",
  "activityType": "memories_injected",
  "replace": true,
  "content": {
    "query": "What is Dorium's purpose?",
    "originalQuery": "What is your purpose?",
    "rewriteMode": "rules",
    "rewriteDurationMs": 1,
    "chunks": [],
    "indexReady": true,
    "isError": false
  }
}
```

### 5.3 Frontend UI Changes (`page-chat-panel.ts` and `chat-message-bubble.ts`)

1. **State interface (`static/js/web-components/page-chat-panel.ts`):**

```typescript
export type MemoryQueryRewriteModeState = 'unchanged' | 'rules' | 'llm' | 'fallback';

export interface InjectedMemoriesState {
  query: string;
  originalQuery?: string;
  rewriteMode?: MemoryQueryRewriteModeState;
  rewriteDurationMs?: number;
  rewriteFallbackReason?: string;
  chunks: InjectedMemoryChunkState[];
  indexReady?: boolean;
  isError: boolean;
  error: string;
}
```

1. **Collapsed `<summary>` (`chat-message-bubble.ts` — `_memoriesSummaryPreview`):**
   - Continues showing the **effective `query`** (what actually ran against `SemanticSearch`) so the user immediately sees the unfurled query in the 350px drawer without expanding:
     `🧠 Memories (5 injected) — "What is Dorium's purpose?" · #1 Dorium Personality Workshop: …`
2. **Expanded `.memories-header` (`chat-message-bubble.ts` — `_renderInjectedMemoriesPayload`):**
   - **When rewritten (`originalQuery` is non-empty and `originalQuery !== query`):** Render a stacked provenance header showing **both** queries clearly:
     - Row 1: `Original:` `<code class="memory-query memory-query-original">${memories.originalQuery}</code>`
     - Row 2: `Search query:` `<code class="memory-query">${memories.query}</code>` + provenance badge (`rewritten · rules` or `rewritten · local LLM · 184ms`) + count badge (`5 injected`) + optional `index backfilling` badge.
   - **When unchanged / bypassed (`!originalQuery || originalQuery === query` and `rewriteMode !== 'fallback'`):** Keep the existing single-line header (`Search query: <code>...</code>` + count badge) so non-rewritten turns stay compact with zero visual clutter.
   - **When rewrite fell back (`rewriteMode === 'fallback'`):** Show `Search query:` (plus `Original:` if a partial rules fallback still altered the string) and an amber `.memory-badge.warn` pill: `rewrite fallback: ${memories.rewriteFallbackReason || 'raw query used'}`. Note that the summary label remains `🧠 Memories (N injected)` (or `0 results`) if `SemanticSearch` itself succeeded — never mislabeled as `🧠 Memories (error)`.
   - **Zero-hit and search-error states:** Preserve the exact same dual-query provenance header above `.memory-empty` and `.memory-error` so users can immediately diagnose whether a zero-hit came from an unhelpful rewrite or missing wiki content.
3. **Testing & Documentation Deliverables (for the future implementation PR):**
   - Regenerate protobufs (`devbox run go:generate`).
   - Add Storybook stories in `static/js/web-components/chat-message-bubble.stories.ts` covering rewritten (`rules`), rewritten (`llm` with latency badge), and `fallback` states.
   - Update `internal/syspage/embedded/help_chat.md` to document query rewriting and dual-query provenance in the Memories disclosure.

### 5.4 Observability (OpenTelemetry)

Add lightweight span attributes and metrics (matching `index/semantic/omniroute.go` conventions):

- Span `memory.rewrite` (child of turn/pre-inference span) with attributes: `memory.rewrite.mode` (`unchanged`/`rules`/`llm`/`fallback`), `memory.rewrite.model_alias`, `memory.rewrite.changed` (bool), `memory.rewrite.fallback_reason`, `memory.rewrite.duration_ms`.
- Propagate W3C `traceparent` headers on OmniRoute `/v1/chat/completions` requests so traces link seamlessly across `wiki-cli` → OmniRoute → `llama-server`.

---

## 6. Golden Test Set (20 Cases)

The machine-readable fixture lives at [docs/testdata/memory-query-rewrite-golden.json](testdata/memory-query-rewrite-golden.json) and serves both the **Phase 0 benchmark** and future **Phase 1 Go unit tests**. All personal household examples beyond Brendan's explicit `"What is your purpose?"` / Dorium prompt use illustrative placeholder names (`Alice`, `Sam`) passed strictly as runtime context.

| ID | Category | Context (`Addressee` / `Speaker` / `Page` / `Recent`) | Raw Input Message | Expected Rewritten Query | Expected Stage | Key Constraints (Required / Forbidden) |
| --- | --- | --- | --- | --- | --- | --- |
| `qr-01` | Addressee pronoun | `Dorium` / `Brendan` / `Home Wiki` / — | `What is your purpose?` | `What is Dorium's purpose?` | `rules` | Req: `Dorium`, `purpose` |
| `qr-02` | Addressee pronoun | `Dorium` / `Brendan` / `Home Wiki` / — | `How does your daily reflection schedule work?` | `How does Dorium's daily reflection schedule work?` | `rules` | Req: `Dorium`, `daily reflection`, `schedule` |
| `qr-03` | Addressee + greeting strip | `Dorium` / `Alice` / `Home Wiki` / — | `Hey Dorium, what tools do you have for managing checklists?` | `What tools does Dorium have for managing checklists?` | `llm` | Req: `Dorium`, `tools`, `checklists` |
| `qr-04` | Addressee reflexive | `Dorium` / `Brendan` / `AI Assistant` / — | `Tell me about yourself and your personality guidelines.` | `About Dorium and Dorium's personality guidelines` | `llm` | Req: `Dorium`, `personality`, `guidelines` |
| `qr-05` | Speaker pronoun | `Dorium` / `Brendan` / `Lab Inventory` / — | `Where did I put my soldering iron?` | `Where did Brendan put his soldering iron?` | `llm` | Req: `Brendan`, `soldering iron` |
| `qr-06` | Speaker pronoun + page | `Dorium` / `Alice` / `Weekly Chore Chart` / — | `What are my chores this week?` | `What are Alice's chores on Weekly Chore Chart this week?` | `rules` | Req: `Alice`, `chores` |
| `qr-07` | Household plural `we` | `Dorium` / `Brendan` / `Home Wiki` / — | `What size furnace filter do we use?` | `Household furnace filter size` | `llm` | Req: `furnace filter`, `size`; Forbid: `Dorium` |
| `qr-08` | Page deixis (`this page`) | `Dorium` / `Brendan` / `Garage Inventory` / — | `Are there any items on this page that need restocking?` | `Are there any items on Garage Inventory that need restocking?` | `rules` | Req: `Garage Inventory`, `restocking` |
| `qr-09` | Inventory deixis (`in here`) | `Dorium` / `Alice` / `Kitchen Pantry` / — | `What pasta and sauces do we have in here?` | `What pasta and sauces are in Kitchen Pantry?` | `llm` | Req: `Kitchen Pantry`, `pasta`, `sauces` |
| `qr-10` | Page deixis (`this project`) | `Dorium` / `Brendan` / `Patio Rebuild 2026` / — | `What's blocking this project right now?` | `What is blocking Patio Rebuild 2026 right now?` | `llm` | Req: `Patio Rebuild 2026`, `blocking` |
| `qr-11` | Anaphora (`that item`) | `Dorium` / `Brendan` / `Lab Inventory` / Prev: `Fluke 87V multimeter` | `Does that item have a spare fuse listed?` | `Does Fluke 87V multimeter have a spare fuse listed?` | `llm` | Req: `Fluke 87V`, `spare fuse` |
| `qr-12` | Anaphora (`its`) | `Dorium` / `Alice` / `Kitchen Appliances` / Prev: `Breville Barista Express` | `How often should we replace its water filter?` | `How often to replace Breville Barista Express water filter?` | `llm` | Req: `Breville Barista Express`, `water filter` |
| `qr-13` | Elliptical follow-up | `Dorium` / `Brendan` / `Kitchen Appliances` / Prev: `Bosch 800 dishwasher` | `And the warranty?` | `Bosch 800 dishwasher warranty` | `llm` | Req: `Bosch 800`, `dishwasher`, `warranty` |
| `qr-14` | Household 3rd-person (grounded) | `Dorium` / `Brendan` / `Family Calendar` / Prev: `Sam's dentist next Thursday` | `Does he have soccer practice after that?` | `Does Sam have soccer practice next Thursday after dentist appointment?` | `llm` | Req: `Sam`, `soccer practice` |
| `qr-15` | Ambiguous 3rd-person (trap) | `Dorium` / `Brendan` / `Home Wiki` / — (roster: `Brendan, Alice, Sam`) | `Where did she leave the car keys?` | `Where are the car keys?` | `llm` | Req: `car keys`; **Forbid: `Alice`, `Sam`, `Dorium`** |
| `qr-16` | Generic `you` (trap) | `Dorium` / `Alice` / `Recipes` / — | `How do you season a cast iron skillet?` | `How to season a cast iron skillet` | `llm` | Req: `season`, `cast iron skillet`; **Forbid: `Dorium`** |
| `qr-17` | Attachment strip + rewrite | `Dorium` / `Brendan` / `Home Maintenance` / — | `![photo.jpg](/api/chat-attachments/550e8400-e293-41d4-a716-446655440000)\nWhat part number is this valve on our water heater?` | `What part number is the water heater valve?` | `llm` | Req: `water heater`, `valve`, `part number`; **Forbid: `/api/chat-attachments/`, `550e8400`, `photo.jpg`** |
| `qr-18` | Zero-rewrite pass-through | `Dorium` / `Brendan` / `Home Wiki` / — | `Where are the spare AA batteries?` | `Where are the spare AA batteries?` | `unchanged` | Exact match; LLM bypassed (`0 ms`) |
| `qr-19` | Zero-rewrite pass-through | `Dorium` / `Alice` / `Home Maintenance` / — | `Bosch 800 dishwasher error code E24` | `Bosch 800 dishwasher error code E24` | `unchanged` | Exact match; LLM bypassed (`0 ms`) |
| `qr-20` | Zero-rewrite pass-through | `Dorium` / `Brendan` / `Home Wiki` / — | `Dorium's nightly backup monitoring rules` | `Dorium's nightly backup monitoring rules` | `unchanged` | Exact match; LLM bypassed (`0 ms`) |

---

## 7. Phased Rollout Plan (Post-Review Only)

No code changes happen until this design is reviewed and approved:

1. **Phase 0 — Live Local CPU Benchmark & OmniRoute Combo Setup (No wiki code changes):**
   - Confirm wiki VM vCPU/RAM headroom (vs. k3s CPU node).
   - Stand up a test `llama-server` on wiki-class CPU hardware, wire it into OmniRoute as `memory-rewrite`, and run the 20-query benchmark slate (`Granite-4.0-350M`, `Qwen2.5-0.5B-Instruct`, `Qwen3-0.6B`/`Qwen3.5-0.8B` no-think, `Llama-3.2-1B-Instruct`, plus `hybrid` vs `llm-only` and live `SemanticSearch` Hit@5).
   - Record measured numbers in an appendix to this doc and lock the winning leg against Gates G1–G4.
2. **Phase 1 — Core Rewriter Package & Harness Wiring:**
   - Implement `internal/memoryrewrite/` (sanitizer, bypass detector, conservative rules engine, OmniRoute `/v1/chat/completions` client with `400 ms` deadline + output validator + OTel spans) backed by unit tests consuming `docs/testdata/memory-query-rewrite-golden.json`.
   - Wire into `prepareTurnMemories` (`cmd/wiki-cli/pool.go`) with cached `pageRewriteMeta` and 2-turn in-memory `RecentTurns` window.
3. **Phase 2 — Provenance Disclosure (Proto, Buffer, AG-UI, UI, Help Docs):**
   - Apply additive proto fields in `api/proto/api/v1/chat.proto`, regenerate bindings, update `pkg/chatbuffer`, `internal/grpc/api/v1/chat.go`, `internal/agui/endpoint.go`, `<page-chat-panel>`, `<chat-message-bubble>`, Storybook stories, E2E tests, and `internal/syspage/embedded/help_chat.md`.

---

## 8. Open Questions for Brendan

1. **Local CPU hosting topology (sibling `llama-server` on wiki VM vs. k3s CPU pod vs. in-process):**
   - Do you approve running `llama-server` as a **sibling systemd unit on the wiki VM** (isolated from `simple_wiki.service`'s `MemoryMax=3G` and `CPUWeight=20`, no CGO/FFI coupling, no hairpin into `simple_wiki`), or would you prefer hosting the CPU `llama-server` as a small **k3s pod adjacent to OmniRoute** (saving RAM on VM 103 and cutting the LAN hop)? Please also confirm VM 103's current vCPU and RAM allocation so Phase 0 benchmarks against the real envelope.
2. **Optional cloud failover leg in `memory-rewrite`:**
   - Should OmniRoute's `memory-rewrite` combo be **strictly local-only** (single CPU leg; any outage falls back immediately to rules/raw at `$0`), or include a **fast cloud secondary leg** (following the Decision 8 small-model cascade, excluding unfunded wallets) when the local CPU daemon is down?
3. **Hybrid rules-first default:**
   - Confirm proceeding with **`bypass → high-confidence rules → local CPU LLM` (`hybrid`)** as the target default, with Phase 0 benchmarking both `hybrid` and `llm-only` and applying "cheapest and fastest wins ties".
4. **Pure phatic acknowledgments (`"thanks"`, `"ok"`, `"sounds good"`):**
   - Today these run `SemanticSearch` and inject 5 irrelevant chunks. Should v1 leave them as pass-through (minimal scope) or let the pre-pass classify pure phatic turns as `skip_retrieval` so no noisy memories are injected?
5. **Household member roster grounding:**
   - Should 3rd-person pronoun resolution (`he`/`she`/`they`) rely **strictly on entities observed in `RecentTurns` + current page metadata** (zero configuration, lowest hallucination risk), or also accept an optional operator-configured household roster?
6. **Sequencing vs. AG-UI consolidation ([chat-consolidation-plan.md](chat-consolidation-plan.md)):**
   - Should Phase 1–2 ship immediately in `cmd/wiki-cli` + `chat.proto` (reusable later via `internal/memoryrewrite/`), or wait for AG-UI Step 3 so query rewriting lands directly in-process inside `simple_wiki` without temporary `wiki-cli` OmniRoute env vars and `chat.proto` churn?

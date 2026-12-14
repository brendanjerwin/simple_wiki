# Chat Interface Inventory & Consolidation Plan (AG-UI Lingua Franca)

**Status:** Analysis and plan only (baseline commit `ff8f9145` on branch `feat/harness-injected-chat-memories`, 4 commits ahead of `main` `b8d33c69` / `v3.183.2`). No code has been modified or deleted.

**Binding architectural decision (AG-UI as lingua franca):** Consolidation is **not** keeping bespoke internal dialects hidden behind one chosen UI — it is converging **every** chat surface and transport end to end on **AG-UI 1.0**. One shared event vocabulary (messages, reasoning, tool calls, state/activity snapshots, interrupts/resumes) serves every client and every agent backend:

- **Canonical user-facing surface:** The wiki page chat drawer (`<page-chat-panel>` on `/<page>/view`, paired with `<agent-details-dialog>` for page-level Schedules and Background Activity).
- **Canonical protocol:** **AG-UI 1.0** end to end across the wiki server, browser chat UI, and agent backends.
- **Consequence — not a separate integration:** Native compatibility with **`agent-host-ag-ui`**, **Dojo** (AG-UI workbench/client), CopilotKit, or any other AG-UI-native agent or frontend falls out directly from sharing the AG-UI protocol, with **ACP** (`pi-acp` / `github.com/coder/acp-go-sdk`) isolated behind a single thin **ACP → AG-UI adapter** at the edge.

> **Binding terminology (used throughout this document):**
>
> - **Memories** = **only** the search results that the **harness** inserts into a turn context *before inference*.
> - **Semantic search (tool call)** = a query the model chooses to run via `SearchService.SemanticSearch`. **A semantic search is not memories, and tool call results are never memories.**
> - **PR #1639 defect (separate from surface consolidation):** As shipped on `main` (`b8d33c69` / `v3.183.2`, PR #1639 / `119f6efd`), the `🧠 Memories` disclosure is **misnamed and built at the wrong layer** — it intercepts model-invoked `SemanticSearch` tool calls and renders **tool call results** under a `Memories` label. Correcting that naming/design defect (already implemented on branch `feat/harness-injected-chat-memories` through `54de42f0` → `cec95c04` → `ff8f9145`, pending merge) is orthogonal to consolidating chat surfaces and protocols.
> - **Page continuity notes (`agent.chat_context`):** Durable page-scoped frontmatter notes (`last_conversation_summary`, `user_goals`, `pending_items`, `key_context`). Existing code/UI strings currently label these `"Chat memory"` (`agent-details-dialog.ts`) or `## Your Restored Memory` (`pool.go`); they are page continuity notes, **not** harness-injected **memories**.
> - **Protocol note:** This plan interprets "A to C to AG-UI" as **ACP → AG-UI** (`pi-acp` is the local agent protocol below the wiki today). Inbound **A2A** (`cmd/wiki-cli/a2a.go`) is tracked separately in Sections 1, 4, and 5 in case you also want it unified or retired.

**Executive summary:** Today the wiki has **4 distinct user-facing browser surfaces** tied to page chat and agent state, **5 non-browser / protocol / headless surfaces**, and **2 Storybook dev harnesses** (0 standalone `/chat` pages, 0 admin/debug chat UIs, 0 browser-extension chat UIs). Beneath them, the backend suffers from a **triple-translation stack**: local ACP agents and AG-UI-native agents (`agent-host-ag-ui`) are both forced through a bespoke 20-RPC `ChatService` gRPC reverse-tunnel into a bespoke `pkg/chatbuffer` dialect, which is then translated *twice* on the way out — once into bespoke Connect/gRPC-Web `ChatEvent` protos for `<page-chat-panel>` and once back into AG-UI SSE on `POST /api/agui/run`. Converging the wiki chat path onto AG-UI end to end retires the bespoke dialects (`chatbuffer`, 20-RPC `ChatService`, ACP-specific UI/transport leaks), keeps ACP solely behind an edge adapter, makes `agent-host-ag-ui` and Dojo work out of the box via the shared protocol, fixes reasoning HTML-smuggling and the `pi-a2a-adaptor` startup leak structurally, and moves pre-inference harness **memories** injection directly in-process inside `simple_wiki`.

---

## 1. Inventory of Chat & Conversation Surfaces

### 1.1 User-Facing Browser Surfaces (4)

| # | Surface | Route / Entry Point | Main Components & Files | Current Backend Path | Status & Target Fate |
| --- | --- | --- | --- | --- | --- |
| 1 | **Page Chat Drawer** (`<page-chat-panel>`) | Every `/<page>/view` (`static/templates/index.tmpl:183-186`). Opened via floating robot button (`.fab`), `Ctrl+Space` (`page-chat-panel.ts:1750-1755`), or `localStorage['chat-panel-open']`. Absent on `/edit`, `/read`, `/bare`, `/trash`. | `static/js/web-components/page-chat-panel.ts`, `chat-message-bubble.ts`, `chat-markdown-renderer.ts`, `agent-selector.ts`, `static/js/services/chat-attachment-service.ts` | Connect/gRPC-Web `ChatService` (`GetChatStatus`, `SubscribeChat`, `SendMessage`, `ClearChat`, `CancelAgentPrompt`, `RespondToPermission`), `AgentInventoryService` (`ListAgents`, `GetPageAgent`, `SetPageAgent`), `AgentMetadataService.GetChatContext`, `PageManagementService.RenderMarkdown`; HTTP `POST/GET /api/chat-attachments` | **LIVE — canonical chat UI.** Cut over to speak **AG-UI 1.0 directly** (delete Connect `ChatService` stream). |
| 2 | **In-Chat `State` Pill & Drawer** (`.context-toggle-button` / `.agent-state-drawer`) | Inside `<page-chat-panel>` header (`page-chat-panel.ts:989-1000,1015,1353-1439`). Visible on `/<page>/view` whenever `agent.chat_context` is non-empty. | Embedded inside `static/js/web-components/page-chat-panel.ts` (added in PR #1603 / `cd42b1b5`) | Connect/gRPC-Web `AgentMetadataService.GetChatContext` (does **not** consume AG-UI `STATE_SNAPSHOT`) | **LIVE — redundant duplicate** of `#3`. Remove (or pick ONE home for `agent.chat_context` — see Section 5, Question 3). |
| 3 | **Agent Details Modal** (`<agent-details-dialog>`) | Tools hamburger menu → **Agent Details** (`#agentDetails`, `static/templates/index.tmpl:79,188`; wired in `static/js/index.ts:78-84`). Present on non-edit, non-system pages. | `static/js/web-components/agent-details-dialog.ts` | Connect/gRPC-Web `AgentMetadataService` (`ListSchedules`, `GetChatContext`, `DeleteSchedule`). Renders **Schedules** (with 2-click delete), **`"Chat memory"`** (page continuity notes from `agent.chat_context` — duplicates `#2` + `last_updated`), and **Background activity** (50-entry rolling log). | **LIVE — keep as page metadata view** (owns Schedules + Background Activity; deduplicate `agent.chat_context` notes against `#2` and consider renaming `"Chat memory"` so it does not collide with harness **memories**). |
| 4 | **Page-App `@ToAssistant` Action** (`<wiki-page-app-host>`) | Any page with a `wiki-page-app` / `openui` fence on `/<page>/view`, `/<page>/read`, `/<page>/bare` (`static/templates/index.tmpl:122-132`, `static/templates/bare.tmpl:44`). | `static/js/web-components/wiki-page-app-host.ts:32,313,403,1102-1111,1162-1166`, `static/js/openui-lang/library.ts` | Connect/gRPC-Web `ChatService.SendMessage` into `chatbuffer`. No transcript UI; does **not** auto-open `<page-chat-panel>`. Absent drawer on `/read` and `/bare`. | **LIVE — write-only trigger.** Cut over to send via the same AG-UI path and auto-open `<page-chat-panel>` on `/<page>/view`. |

### 1.2 Non-Browser, Protocol & Headless Surfaces (5)

| # | Surface | Route / Entry Point | Main Files | Current Backend Path | Status & Target Fate |
| --- | --- | --- | --- | --- | --- |
| 5 | **AG-UI 1.0 HTTP+SSE Server Endpoint** | `POST /api/agui/run` (`internal/bootstrap/server.go:443,476`, behind Tailscale identity middleware). | `internal/agui/endpoint.go`, `pkg/agui/events.go`, `pkg/agui/sse.go` | Currently a thin side-car adapter wrapping `chatbuffer.Manager` (`SubscribeToPage` with **no** history replay, drops `Reaction`/`Cleared`/`AgentChanged`, leaks `<details>` thinking HTML inside `TEXT_MESSAGE_CONTENT`). Zero frontend callers today. | **LIVE — promote to THE canonical wiki chat API**, upgraded with multiplayer thread event stream + snapshot replay (`needs-runtime-check` for any existing external tailnet clients). |
| 6 | **Pool Remote AG-UI Consumer** | Server `--agent-config` / `WIKI_AGENT_CONFIG` (`server/agent_config.go`) + pool `--agui-agents-config` (`cmd/wiki-cli/pool.go`). Surfaced in `<agent-selector>`. | `cmd/wiki-cli/agui_agent.go`, `server/agent_config.go`, `server/agent_registry.go` | `agUIAgent` implements `acpAgent` inside `wiki-cli pool`: POSTs AG-UI `RunAgentInput`, then converts AG-UI SSE events into **fake ACP callbacks** on `wikiChatClient` → custom `ChatService` gRPC → `chatbuffer`! Drops `acp.ImageBlock`s (`agui_agent.go:176-182`) and ignores `STATE_SNAPSHOT`/`PLAN`. | **LIVE code / `needs-runtime-check` — DELETE reverse shim.** `simple_wiki` dials remote AG-UI agents directly via ONE server-side AG-UI client. |
| 7 | **Pool Inbound A2A JSON-RPC Server** | `GET /.well-known/agent-card.json`, `POST /` (`message/send`, `tasks/get`, `tasks/cancel`, `tasks/list`, `$/cancel_request`), enabled by `wiki-cli pool --a2a-port`. | `cmd/wiki-cli/a2a.go` | Isolated from `chatbuffer`/`ChatService`. Spawns its own ephemeral ACP agents (`a2aTaskClient`), maintains its own `sessions` map (30m idle / 50 turns / 64 max) and `--a2a-state-path` JSON persistence. | **LIVE code / `needs-runtime-check`.** Separate agent-to-agent gateway; can stay standalone or optionally call the `ACP → AG-UI` adapter in Step 6 so only ONE ACP spawner exists. |
| 8 | **Scheduled Agents (Headless Cron Turns)** | Server cron scheduler (`server/agent_scheduler.go`) + pool worker (`cmd/wiki-cli/scheduled_turn.go`). | `server/agent_scheduler.go`, `server/agent_turn_job.go`, `server/scheduled_turn_dispatcher.go`, `internal/grpc/api/v1/scheduled_turn.go`, `cmd/wiki-cli/scheduled_turn.go` | Separate `ScheduledTurnService` gRPC stream; spawns ephemeral `wiki-scheduled-*` ACP agent (`scheduledTurnClient`); appends audit entry to `agent.chat_context.background_activity`. Never touches `chatbuffer`. | **LIVE.** Keep untouched during interactive chat cutover; optionally migrate to direct AG-UI `POST /run` in Step 6 to retire `ScheduledTurnService`. |
| 9 | **MCP & CLI Chat Tools** | `POST /mcp` (`internal/mcp/server.go:64`), stdio `wiki-cli mcp` (`cmd/wiki-cli/mcp.go:175`), `wiki-cli call` (`cmd/wiki-cli/main.go:365`). | `internal/mcp/server.go`, `pkg/mcpdocs/decorator.go`, `cmd/wiki-cli/mcp.go`, `api/proto/api/v1/chat.proto` | Exposes `SendMessage`, `ClearChat`, `GetChatStatus`, `CancelAgentPrompt`, and (accidentally) `RequestPermissionFromUser` (`chat.proto:94` omits `exclude_from_mcp = true`). Note: `AgentInventoryService` is **not** registered on MCP despite `help_chat.md:131`. | **LIVE.** Keep thin MCP tool shims backed by the AG-UI room coordinator if agents/scripts use them (`needs-runtime-check`); fix `RequestPermissionFromUser` exclusion and `help_chat.md`. |

### 1.3 Dev-Only Harnesses & Verified-Absent Surfaces

- **Storybook harnesses (2 files — do NOT duplicate live UI):** `static/js/web-components/page-chat-panel.stories.ts` (6 stories) and `static/js/web-components/chat-message-bubble.stories.ts` (20 stories, including Memories, ToolCalls, and Reasoning). Both import and render the real production custom elements with mocked clients and are excluded from `static/js/dist/web-components.js`.
- **Verified absent from this repository:**
  - No standalone `/chat` route (`server/handlers_web.go:252-296` only registers `/view`, `/edit`, `/read`, `/bare`, `/md`, `/trash`, `/raw`, `/attachments`).
  - No separate chat HTML template (`static/templates/` has only `index.tmpl` and `bare.tmpl`).
  - No admin/debug chat UI (`static/js/web-components/system-info.ts` has no chat controls).
  - No chat UI in `extensions/online-order-recorder/`.
  - Legacy `wiki-cli mcp --page` flag is already deleted (stale comments remain at `api/proto/api/v1/chat.proto:46`, `internal/grpc/api/v1/chat.go:307,327,348`, and `pkg/chatbuffer/buffer.go:916`).

### 1.4 Protocol & Wire-Format Inventory: Already AG-UI vs. Bespoke Dialects

Every layer of the current wiki chat path falls into one of two buckets: **already AG-UI** (reusable building blocks) or **bespoke dialect** (wiki-specific or ACP-specific shapes that must migrate onto AG-UI and be retired):

| Layer / File | Classification | What It Speaks Today | Migration Target (AG-UI Lingua Franca) |
| --- | --- | --- | --- |
| `pkg/agui/events.go`, `pkg/agui/sse.go` | **Already AG-UI** (partial wire structs) | Canonical AG-UI 1.0 event constants (`RUN_*`, `STEP_*`, `TEXT_MESSAGE_*`, `TOOL_CALL_*`, `REASONING_*`, `STATE_*`, `MESSAGES_SNAPSHOT`, `ACTIVITY_SNAPSHOT`, `CUSTOM`), `RunAgentInput`, SSE reader/writer. Missing Go structs for `REASONING_*`, `MESSAGES_SNAPSHOT`, `CUSTOM`, and multimodal image parts on `Message`. | **Keep & complete** in Step 2 as the single canonical event schema for server, adapter, and clients. |
| `internal/agui/endpoint.go` (`POST /api/agui/run`) | **Already AG-UI** (producer), **wrapping bespoke `chatbuffer`** | Streams AG-UI 1.0 SSE (`RUN_STARTED`, `STATE_SNAPSHOT`, `TEXT_MESSAGE_*`, `TOOL_CALL_*`, `ACTIVITY_SNAPSHOT` for `PLAN` and `memories_injected` `{query, chunks, isError, indexReady?, error?}`, `RUN_FINISHED` with `interrupt`). Currently lacks history replay and leaks `<details>` thinking HTML inside `TEXT_MESSAGE_CONTENT`. | **Promote to THE canonical upstream API** in Step 3, backed natively by the AG-UI room store (no `chatbuffer` middleman) plus `GET /api/agui/threads/{page}/events` for multiplayer fan-out & snapshot replay. |
| `server/agent_config.go` (`--agent-config` / `WIKI_AGENT_CONFIG`) | **Already AG-UI** (static endpoint config) | Loads `AG_UI_REMOTE` agent descriptors (`id`, `display_name`, `description`, `endpoint`). | **Keep & generalize** in Step 3 so `agent-host-ag-ui`, any remote AG-UI agent, and the local `ACP → AG-UI` adapter register through one AG-UI-only registry. |
| `cmd/wiki-cli/agui_agent.go` | **Mixed (AG-UI HTTP+SSE client wrapped in bespoke fake-ACP shim)** | Already implements AG-UI `RunAgentInput` POST, SSE stream consumption (`agui.SSEReader`), `TOOL_CALL_*` accumulation, `REASONING_*` decoding, and `interrupt`/`resume` cycles — but sits inside `wiki-cli pool` translating AG-UI *down* into fake `acpAgent` callbacks (`wikiChatClient`)! Drops `acp.ImageBlock`s. | **Move HTTP+SSE client logic into `simple_wiki` (`internal/agui/client.go`)** in Step 3; **delete** the fake-ACP wrapper in Step 5. |
| `pkg/chatbuffer/buffer.go` | **Bespoke dialect (`chatbuffer`)** | 11 custom `chatbuffer.EventType*` values and bespoke structs (`Message`, `EditEvent`, `ToolCallEvent`, `PlanEvent`, `InjectedMemoriesEvent`, `BackgroundTaskEvent`, `PermissionRequestEvent`, `TurnStatusEvent`, `ReactionEvent`) requiring two separate outbound translators (`chat.go` + `endpoint.go`). | **Replace** with native AG-UI room state (`internal/agui/room.go`) in Step 3; **delete** `pkg/chatbuffer/` in Step 5. |
| `api/proto/api/v1/chat.proto` & `internal/grpc/api/v1/chat.go` | **Bespoke dialect (20-RPC gRPC streaming & pool tunnel)** | Bespoke `ChatEvent` oneof (`SubscribeChat`) + 14 pool reverse-tunnel RPCs (`SubscribeInstanceRequests`, `SubscribePageChatMessages`, `SubscribePageCancellations`, `SendChatReply`, `EditChatMessage`, `ReactToMessage`, `SendToolCallNotification`, `SendPlanNotification`, `SendInjectedMemoriesNotification`, `SendTurnStatus`, `RequestPermissionFromUser`, `GetChatMessages`, `NotifyAgentAttached`, `GetChatAttachment`) + ephemeral server `ToolCallPromotion`/`ChatBackgroundTask`. | **Retire completely** in Step 5 once `<page-chat-panel>` and `@ToAssistant` cut over to AG-UI in Step 4 (keep thin MCP-only tool shims if Step 0 finds active MCP callers). |
| `cmd/wiki-cli/pool.go`, `cmd/wiki-cli/memories.go`, `server/agent_registry.go` | **Bespoke / ACP-specific shapes leaking above the edge** | ACP `AgentThoughtChunk` smuggled as `<details><summary>Thinking...</summary>` markdown (`pool.go:1574-1584`), `\u200B` empty-bubble placeholder (`pool.go:1309-1337`), unguarded `SessionUpdate` leaking `pi-a2a-adaptor` startup text (`pool.go:1093-1136`), pool-host RPC loopback for pre-inference `SemanticSearch` (`memories.go`), and `AgentProtocol_ACP_LOCAL` vs `AG_UI_REMOTE` registry split (`server/agent_registry.go:15-104`). | **Isolate ACP** into standalone `wiki-cli acp-adapter` (Step 2), move pre-inference **memories** in-process into `simple_wiki` (Step 3), and **delete** the bespoke pool tunnel & ACP-specific shapes (Step 5). |
| `static/js/web-components/page-chat-panel.ts`, `chat-message-bubble.ts`, `wiki-page-app-host.ts` | **Bespoke frontend transport & ACP workarounds** | Connect/gRPC-Web `ChatService` client (`SubscribeChat`, `SendMessage`, `CancelAgentPrompt`, `ClearChat`, `RespondToPermission`, `GetChatStatus`), `DOMParser` `<details>` reasoning scraper (`chat-message-bubble.ts:1105-1128`), `backgroundTask` slot, dead `reactions` UI, and `AgentMetadataService.GetChatContext` polling for the `State` pill instead of AG-UI `STATE_SNAPSHOT`. | **Cut over to ONE pure AG-UI client** (`agui-chat-client.ts`) in Step 4 consuming `GET /api/agui/threads/{page}/events` + `POST /api/agui/run` natively. |
| `cmd/wiki-cli/scheduled_turn.go` & `cmd/wiki-cli/a2a.go` | **Bespoke ACP clients (non-UI)** | Separate `scheduledTurnClient` (`ScheduledTurnService`) and `a2aTaskClient` (inbound A2A JSON-RPC) spawning their own ACP subprocesses. | Keep working through Steps 1–5; optionally route both through the shared AG-UI endpoint in Step 6 so only **one** ACP client exists repo-wide. |

---

## 2. Plumbing Map: Current Triple-Translation vs. Target AG-UI-Only Stack

### 2.1 Current Plumbing (Why There Are Parallel Implementations Today)

Today, `ChatService` (`api/proto/api/v1/chat.proto:13-121`) carries **20 custom RPCs** (14 of which are a pool-daemon reverse tunnel), forcing both ACP and AG-UI through a wiki-specific custom protocol in the middle:

```mermaid
flowchart LR
  subgraph CurrentAgents["Agent Backends (Current)"]
    PiACP["pi-acp (ACP stdio)"]
    RemoteAGUI["Remote AG-UI Agent\n(HTTP+SSE)"]
  end

  subgraph CurrentPool["cmd/wiki-cli pool (2,854 lines)"]
    AGUIShim["agui_agent.go\n(AG-UI → fake ACP!)"]
    PoolBridge["pool.go + memories.go\n(20-RPC gRPC loopback:\nSemanticSearch, GetChatContext,\nGetChatAttachment, SendChatReply,\nSendInjectedMemoriesNotification, ...)"]
  end

  subgraph CurrentServer["simple_wiki Server (Current)"]
    ChatRPC["20-RPC ChatService\ninternal/grpc/api/v1/chat.go"]
    Buf["pkg/chatbuffer\n(custom Event structs)"]
    AGUIOut["POST /api/agui/run\n(chatbuffer → AG-UI!)"]
  end

  subgraph CurrentUI["Browser (Current)"]
    PCP["<page-chat-panel>\n(Connect gRPC-Web ChatService\n+ AgentMetadataService State pill)"]
    Dlg["<agent-details-dialog>\n(AgentMetadataService)"]
    PageApp["<wiki-page-app-host>\n(@ToAssistant SendMessage)"]
  end

  PiACP <-->|"ACP"| PoolBridge
  RemoteAGUI <-->|"AG-UI"| AGUIShim
  AGUIShim -->|"fake ACP callbacks"| PoolBridge
  PoolBridge <-->|"14 pool gRPC RPCs\n+ SemanticSearch/Context loopbacks"| ChatRPC
  ChatRPC <--> Buf
  Buf -->|"gRPC-Web ChatEvent"| PCP
  Buf -->|"AG-UI SSE (no replay)"| AGUIOut
  PageApp -->|"gRPC-Web SendMessage"| ChatRPC
```

### 2.2 Target Plumbing: Edge `ACP → AG-UI` Adapter + Pure AG-UI Everywhere Above

In the target architecture, **ACP exists in exactly one place** (the thin edge adapter). Every layer above it — agent registration, `simple_wiki`'s multiplayer room hub, in-process memory injection, external API, and `<page-chat-panel>` — speaks **AG-UI 1.0 only**:

```mermaid
flowchart LR
  subgraph Edge["Edge Adapter (ONLY ACP code in repo)"]
    PiACP["pi-acp\n(ACP stdio)"]
    Adapter["ACP → AG-UI Adapter\n(wiki-cli acp-adapter)\n- Per-threadId pi-acp lifecycle\n- POST /run (AG-UI 1.0 SSE)\n- ACP SessionUpdate → AG-UI\n- RequestPermission → interrupt\n- Out-of-turn chunks impossible"]
    PiACP <-->|"ACP (stdio)"| Adapter
  end

  RemoteAGUI["AG-UI-Native Agent Backends\n(agent-host-ag-ui, AgentOS, etc.)\nPOST /run (AG-UI 1.0 SSE)"]

  subgraph WikiHub["simple_wiki Server — AG-UI-Native Hub (ONE implementation)"]
    Registry["Unified AG-UI Agent Registry\n(every agent = AG-UI endpoint URL)"]
    Harness["In-Process Wiki Context & Memory Harness\n- SemanticSearch (in-process, user identity!)\n- agent.chat_context + transcript handoff\n- Image attachments → AG-UI binary parts\n- Emits ACTIVITY_SNAPSHOT (memories_injected)"]
    Room["AG-UI Page Room & Replay Store\n(canonical AG-UI events per page threadId;\nmultiplayer fan-out + first-answer-wins resume)"]
    AGUIClient["Single Outbound AG-UI HTTP+SSE Client"]
    API["Single Upstream AG-UI Surface\n- POST /api/agui/run (run / resume)\n- GET  /api/agui/threads/:page/events\n  (multiplayer SSE + MESSAGES/ACTIVITY/STATE replay)\n- POST .../cancel, DELETE ... (clear)"]
  end

  subgraph Browser["ONE Browser Chat UI + Metadata Modal"]
    PCP["<page-chat-panel>\n(pure AG-UI client;\nnative REASONING_*, TOOL_CALL_*,\nACTIVITY_SNAPSHOT memories/plan,\ninterrupt approval, Stop)"]
    PageApp["<wiki-page-app-host>\n(@ToAssistant → AG-UI + opens panel)"]
    Dlg["<agent-details-dialog>\n(Tools menu: Schedules,\nBackground activity, page notes)"]
  end

  ExtClient["Any AG-UI Client\n(Dojo, CopilotKit, etc.\n— free via shared protocol)"]

  Adapter <-->|"AG-UI 1.0 HTTP+SSE"| AGUIClient
  RemoteAGUI <-->|"AG-UI 1.0 HTTP+SSE"| AGUIClient
  Registry --> AGUIClient
  Harness --> AGUIClient
  Harness --> Room
  AGUIClient <--> Room
  Room <--> API
  API <-->|"AG-UI 1.0 HTTP+SSE"| PCP
  API <-->|"AG-UI 1.0 HTTP+SSE"| ExtClient
  PageApp -->|"AG-UI POST /run\n+ open panel event"| API
```

### 2.3 How Multiplayer, Replay, Attachments, and Permissions Map Cleanly to AG-UI 1.0

Pure 1-to-1 AG-UI `POST /run` is request-scoped, while Simple Wiki requires **multiplayer page rooms**, **reload replay**, **pasted images**, and **first-answer-wins approvals** (issue `#1275`). Every requirement fits cleanly inside standard AG-UI 1.0 primitives with zero custom gRPC protocol:

| Wiki Requirement | AG-UI 1.0 Representation (ONE Protocol) | Notes |
| --- | --- | --- |
| **Multiplayer room + reload replay** | `GET /api/agui/threads/{page}/events` (persistent SSE stream emitting pure AG-UI events). On connect, server immediately sends `MESSAGES_SNAPSHOT` (conversation history with `name`, reasoning, tool calls), `ACTIVITY_SNAPSHOT` (`memories_injected`, `PLAN`), `STATE_SNAPSHOT`, and any active `RUN_STARTED` / pending `interrupt`, then streams live AG-UI events from runs initiated by any user on the page. | External single-user AG-UI clients still call `POST /api/agui/run` with `Accept: text/event-stream` and get a spec-compliant single-run SSE stream; `<page-chat-panel>` sends `POST /api/agui/run` with `Accept: application/json` (`202 Accepted`) while receiving events over the shared room stream. |
| **Multiplayer sender identity** | `RunAgentInput.Messages[].Name` + `RunAgentInput.Context` multiplayer protocol instructions (already started in `agui_agent.go:221-229`). | Server sets `Name` from the authenticated Tailscale user on the HTTP request. |
| **Streaming text** | `TEXT_MESSAGE_START` → `TEXT_MESSAGE_CONTENT` (deltas) → `TEXT_MESSAGE_END`. | Eliminates `EditChatMessage` full-body overwrite spam on every token. |
| **Reasoning / thinking** | `REASONING_START` → `REASONING_MESSAGE_START` → `REASONING_MESSAGE_CONTENT` → `REASONING_MESSAGE_END` → `REASONING_END` (constants already defined at `pkg/agui/events.go:21-26`). | Feeds `<chat-message-bubble>.reasoning` (`chat-message-bubble.ts:675`) directly — **eliminates** `<details><summary>Thinking...</summary>` HTML smuggling (`pool.go:1574-1584`) and `DOMParser` scraping (`chat-message-bubble.ts:1105-1128`). |
| **Tool calls & >30s elapsed indicator** | `TOOL_CALL_START` (with `timestamp` ms, `pkg/agui/events.go:165`) → `TOOL_CALL_ARGS` → `TOOL_CALL_END` → `TOOL_CALL_RESULT`. | `<chat-message-bubble>` uses `timestamp` natively for its 30s long-running card — **eliminates** server-side ephemeral `ToolCallPromotion` / `ChatBackgroundTask` (`chat.go:25-128`). |
| **Harness-injected memories** | `ACTIVITY_SNAPSHOT` with `activityType: "memories_injected"` (already emitted by `internal/agui/endpoint.go:385-400`). | Emitted by `simple_wiki` server's in-process memory harness and stored in the room for replay. |
| **Execution plan checklist** | `ACTIVITY_SNAPSHOT` with `activityType: "PLAN"` (already emitted by `internal/agui/endpoint.go:372-383`). | Emitted by the `ACP → AG-UI` adapter from ACP `Plan` updates and stored in the room for replay. |
| **Approvals / permissions (first-answer-wins)** | Agent emits `RUN_FINISHED` with `status: "interrupt"` and `interrupts: [{id, reason, message, options}]`. Server broadcasts the interrupt to all browsers on the page. First browser to click Approve/Deny POSTs `POST /api/agui/run` with `resume: [{interruptId, response}]`; server atomically claims the interrupt, clears the prompt for all viewers, and starts the resumed outbound AG-UI `POST /run` against the agent. | In the `ACP → AG-UI` adapter, an ACP `RequestPermission` callback blocks on a per-interrupt channel while finishing the current HTTP SSE response with `status: "interrupt"`; the follow-up `POST /run` carrying `resume` resolves that channel and opens the continuation SSE stream for the rest of the ACP `Prompt()`! |
| **Pasted image attachments** | Upgrade `pkg/agui.Message` (`pkg/agui/events.go:62-67`) to support AG-UI multimodal content parts (text + binary/image blocks with MIME type and base64 data). | `simple_wiki` reads attachment bytes directly from its attachment store (eliminating `ChatService.GetChatAttachment`); `ACP → AG-UI` adapter converts image parts to `acp.ImageBlock`s; remote AG-UI agents receive standard multimodal AG-UI input. |
| **Cancel (Stop button) & Clear chat** | `POST /api/agui/threads/{page}/cancel` (cancels the outbound AG-UI HTTP request context, causing the `ACP → AG-UI` adapter to cancel its `promptCtx` and emit `RUN_FINISHED` `status: "cancelled"`); `DELETE /api/agui/threads/{page}` (clears room history and broadcasts AG-UI `CUSTOM` `chat_cleared`). | Replaces `CancelAgentPrompt`, `SubscribePageCancellations`, and `ClearChat` RPCs. |

### 2.4 Parallel / Redundant Implementations Eliminated

| Redundant Implementation Today | Where It Lives | Why It Disappears Under AG-UI-Only |
| --- | --- | --- |
| **20-RPC custom `ChatService` & pool reverse-tunnel** | `api/proto/api/v1/chat.proto`, `internal/grpc/api/v1/chat.go`, `cmd/wiki-cli/pool.go` | Replaced by outbound AG-UI `POST /run` (server → adapter/remote agent) and upstream AG-UI SSE (server → browser/external clients). |
| **AG-UI → fake ACP reverse shim** | `cmd/wiki-cli/agui_agent.go` | `simple_wiki` calls remote AG-UI endpoints directly with the exact same client it uses for the local `ACP → AG-UI` adapter. |
| **Custom `chatbuffer` → AG-UI re-encoder** | `pkg/chatbuffer/buffer.go` + `internal/agui/endpoint.go` | Room buffer stores canonical AG-UI state/events natively; no intermediate custom `chatbuffer.Event` representation. |
| **Two browser views for `agent.chat_context`** | `page-chat-panel.ts:989-1000,1353-1439` (`State` pill) vs. `agent-details-dialog.ts` | Consolidate to ONE place (see Section 5, Question 3). |
| **Two 30s long-running tool escalations** | Server `ToolCallPromotion` / `ChatBackgroundTask` (`chat.go:25-128`) vs. client timer (`chat-message-bubble.ts:704,907-936`) | Single client timer anchored to `TOOL_CALL_START.timestamp` (survives reload). |
| **Reasoning `<details>` HTML-smuggling round-trip** | `pool.go:1574-1584` + `DOMParser` scraper (`chat-message-bubble.ts:1105-1128`) | Native AG-UI `REASONING_*` events → `<chat-message-bubble>.reasoning`. |
| **Dead `ReactToMessage` RPC** | `chat.proto:35`, `chat.go:349`, `chatbuffer.AddReaction`, `page-chat-panel.ts:1998-2004,2309-2322`, `chat-message-bubble.ts:820-833`, `eval/pre_post.go:55` | Deleted with `ChatService`. |
| **Dual `ACP_LOCAL` vs `AG_UI_REMOTE` registry split** | `server/agent_registry.go:17-104` | Every agent in the registry is an AG-UI endpoint. |

### 2.5 Memories vs. Semantic Search Tool Calls — PR #1639 Defect & Target AG-UI Placement

#### A. Naming & Design Defect in PR #1639 on `main` (Separate from Surface Consolidation)

As shipped on `main` (`b8d33c69` / `v3.183.2`, introduced by PR #1639 / `119f6efd`), the `🧠 Memories` disclosure is **misnamed and built at the wrong layer**:

- On `main`, `cmd/wiki-cli/pool.go` never runs pre-inference retrieval; it only injects page continuity notes (`agent.chat_context` under `## Your Restored Memory`) on turn 1.
- Instead, PR #1639 (`cmd/wiki-cli/memories.go` on `main`) intercepts **model-invoked `SearchService.SemanticSearch` MCP tool calls** during inference, suppresses their tool-call pills in `<chat-message-bubble>`, and renders those **tool call results** under a `🧠 Memories` label.
- **Why this is a defect:** A semantic search is not memories, and **tool call results are never memories**. Labelling model-initiated `SemanticSearch` tool outputs as `Memories` conflates agent tool use with harness-inserted pre-inference context. Fixing this defect is **independent of chat surface consolidation** and must land regardless of protocol work.

#### B. Pool-Layer Fix on Current `HEAD` (`ff8f9145`, branch `feat/harness-injected-chat-memories`)

Branch `feat/harness-injected-chat-memories` (`54de42f0` → `33b8e7fc` → `cec95c04` → `ff8f9145`, not yet merged to `main`) corrects the PR #1639 naming and layer defect at the pool layer:

1. **Pre-inference harness memories (`54de42f0` + `cec95c04`):**
   - Inside `forwardUserMessage` (`cmd/wiki-cli/pool.go:2255-2273`), **before** `entry.conn.Prompt(...)`, `prepareTurnMemories` → `chatClient.searchTurnMemories` (`pool.go:1603-1627`) → `searchPreInferenceMemories` (`cmd/wiki-cli/memories.go`) runs `SearchService.SemanticSearch` (`limit=5`, `max_chunks_per_page=2`, 3s per-attempt / 5s overall deadline, max 2 attempts, no `MinScore`).
   - `harnessMemoryInjection.formatPromptBlock()` (`memories.go`) inserts the verbatim chunks into the turn prompt under `## Retrieved Wiki Memories (Automatically Injected)` via `buildPromptBlocks` → `buildPromptText` (`pool.go:2341-2386`).
   - `chatClient.emitInjectedMemories` (`pool.go`) sends that **exact harness-inserted payload** (`ChatInjectedMemories` with `InjectedMemoryChunk`s — no `tool_call_id` or `tool_name` fields!) via `SendInjectedMemoriesNotification` → `chatbuffer.NotifyInjectedMemories` (`pkg/chatbuffer/buffer.go`) → `SubscribeChat` + replay (`chat.go`) + `POST /api/agui/run` (`handleInjectedMemoriesEvent` emitting AG-UI `ACTIVITY_SNAPSHOT` `memories_injected` with `{query, chunks, isError, indexReady?, error?}`, `internal/agui/endpoint.go:385-411`).
2. **Tool call results are never memories:** PR #1639's ACP tool-call interceptor (`extractMemorySearchCallFromACP`) and tool-call-shaped `MemorySearchCall` proto are completely retired; model-initiated `SemanticSearch` MCP calls remain ordinary tool calls (`chat-message-bubble.ts:881-898` never suppresses them), and `agui_agent.go:381-389` ignores remote `ACTIVITY_SNAPSHOT` so remote agents cannot overwrite harness-inserted memories.
3. **Separate page continuity notes (`agent.chat_context`):** `runMessageBridge` (`cmd/wiki-cli/pool.go:2142-2154`) still calls `d.fetchPageContext(ctx, page)` once per spawned instance, injecting `chatPreamble`, `buildMemorySection` (currently titled `## Your Restored Memory`), and `buildBackgroundActivitySection` on turn 1 (`pool.go:2341-2373`). That frontmatter snapshot is page continuity state, not per-turn **memories**.

#### C. Target Placement Under the AG-UI-Only Architecture

Moving `harnessMemoryInjection` from `cmd/wiki-cli/memories.go` **into the `simple_wiki` server's AG-UI hub** preserves the exact binding semantics (Memories = only pre-inference harness-inserted results; tool calls = ordinary `TOOL_CALL_*` events) while improving four properties:

1. **Zero gRPC loopback hops:** `simple_wiki` queries `s.semanticSearcher` directly in-process before calling the agent, instead of `wiki-cli` making RPCs back to `simple_wiki` (`SemanticSearch` + `SendInjectedMemoriesNotification`).
2. **True per-user authorization:** `SearchService.SemanticSearch` (`internal/grpc/api/v1/semantic_search.go:53-63`) authorizes against `tailscale.IdentityFromContext(ctx)`. Today `wiki-cli pool` queries under the **pool host's** identity; inside `simple_wiki`, pre-inference retrieval runs with the **sending browser user's** Tailscale identity (so private `wiki.authorization` pages cannot leak across users).
3. **Single implementation for ALL agents:** Because `simple_wiki` inserts **memories** before POSTing `RunAgentInput` to the agent's AG-UI URL, both local `pi-acp` (via the `ACP → AG-UI` adapter) and native AG-UI backends (`agent-host-ag-ui`, AgentOS) receive the exact same harness-inserted memories, and the `ACP → AG-UI` adapter stays 100% wiki-agnostic (zero wiki RPC clients needed in the adapter). Any `SemanticSearch` tool call an agent chooses to run during inference stays a standard AG-UI `TOOL_CALL_*` event and is **never** displayed as memories.
4. **Surface coverage after consolidation:** `<page-chat-panel>` renders `ACTIVITY_SNAPSHOT` (`memories_injected`) live and on reload replay via `GET /api/agui/threads/{page}/events`; Dojo or any other AG-UI client on `POST /api/agui/run` receives the exact same `ACTIVITY_SNAPSHOT` event. No other browser surface duplicates or lacks it.

---

## 3. Stray-Artifact Findings

### 3.1 Message Bubble: `"A2A adaptor initialized. 2 agents restored from last session."`

- **Origin:** This string does **not** exist anywhere in `simple_wiki` (verified via full codebase search and `git log -S`). It comes from the external **`pi-a2a-adaptor`** Pi extension (named in `cmd/wiki-cli/a2a.go:53,581`) running inside the `pi-acp` subprocess spawned by `wiki-cli pool --agent-path` (`pool.go:2046-2137`). It is **not** produced by `cmd/wiki-cli/a2a.go` (which has no `ChatService` client and never writes to `chatbuffer`).
- **Leak mechanism today:** `wikiChatClient.SessionUpdate` (`cmd/wiki-cli/pool.go:1093-1136`) has **no active-turn guard**. Any unsolicited `AgentMessageChunk` emitted by `pi-acp` hits `handleAgentMessage` → `streamOrCreateReply` → `SendChatReply` → `chatbuffer.AddAssistantMessage`. When the user later sends a message, `beginTurn` (`pool.go:1586-1596`) resets `currentMsg = ""`, freezing the startup text as an orphaned assistant bubble replayed on reload.
- **Trigger timing (`needs-runtime-check`):** Static inspection cannot prove whether `pi-a2a-adaptor` emits the text during `NewSession` (before turn 1) or at the start of the first `Prompt`. Check with `WIKI_ACP_DEBUG=1` in Step 0.
- **How AG-UI-only fixes it structurally:** In the `ACP → AG-UI` adapter, ACP `SessionUpdate` events are written to the active HTTP `POST /run` SSE stream. Outside an active `POST /run`, there is **no SSE stream** to write to, so `NewSession` startup output cannot enter chat by construction (and should be logged to adapter stderr). If Step 0 reveals `pi-a2a-adaptor` emits the banner *inside* the first `Prompt`, the upstream extension must still be fixed to log to stderr instead of emitting an assistant text chunk.

### 3.2 Chat Header `State` Pill (`🧠 State`)

- **Origin:** Added to `<page-chat-panel>` in PR #1603 (`cd42b1b5`, AG-UI P4) at `page-chat-panel.ts:989-1000,1015,1353-1439`.
- **Why it is redundant / confusing:** It does **not** consume AG-UI `STATE_SNAPSHOT`; it polls `AgentMetadataService.GetChatContext` on mount and after every turn (`page-chat-panel.ts:2016`), duplicating `<agent-details-dialog>`'s `"Chat memory"` section (page continuity notes minus `last_updated`, Schedules, and Background Activity) while visually colliding (`🧠 State` vs `🧠 Memories`) in a 350px drawer. Even after moving to AG-UI-only, `agent.chat_context` page continuity notes should be rendered in **one** place, not two (and ideally labelled `"Page notes"` / `"Page state"` rather than `"Chat memory"` so `"Memories"` unambiguously means harness-inserted pre-inference retrieval results).

### 3.3 Secondary Header & Display Clutter

- **Doubled agent name in 350px header (`page-chat-panel.ts:982-987`):** Renders `<span class="panel-title">${this.persona}</span>` right next to `<agent-selector>`, which renders the active agent's `DisplayName`.
- **Ephemeral `ChatBackgroundTask` cards (`internal/grpc/api/v1/chat.go:25-128`):** Server-side >30s tool promotion is not persisted in `chatbuffer.Message`, causing visual shifts on reload while duplicating `<chat-message-bubble>`'s own 30s timer (`chat-message-bubble.ts:704`). Eliminated automatically by AG-UI `TOOL_CALL_START.timestamp`.

---

## 4. Consolidation Plan (Phased Cutover to AG-UI-Only)

### 4.1 Canonical Interface Recommendation & Stack Summary

**Recommendation:** **Wiki page chat (`<page-chat-panel>`) as the single user-facing surface, with AG-UI 1.0 as its end-to-end protocol** — so compatibility with **`agent-host-ag-ui`** (as an agent backend) and **Dojo** / CopilotKit (as AG-UI clients) is a direct consequence of the shared AG-UI protocol rather than a separate integration or translation layer.

- **ONE user-facing chat surface:** `<page-chat-panel>` on `/<page>/view`, speaking **AG-UI 1.0** (`GET /api/agui/threads/{page}/events` + `POST /api/agui/run`).
- **ONE page-agent metadata view:** `<agent-details-dialog>` (`Tools → Agent Details`) for Schedules, Background Activity, and (unless consolidated into AG-UI `STATE_SNAPSHOT`) durable page continuity notes (`agent.chat_context`).
- **ONE AG-UI wiki hub:** `internal/agui/` in `simple_wiki`, owning multiplayer rooms, AG-UI snapshot replay, in-process pre-inference **memories** injection, attachments, first-answer-wins interrupts/resumes, and a single outbound AG-UI HTTP+SSE client (migrating the existing AG-UI client mechanics out of `cmd/wiki-cli/agui_agent.go`).
- **ONE ACP edge adapter:** `ACP → AG-UI` adapter (`wiki-cli acp-adapter`), exposing the exact same AG-UI 1.0 `POST /run` contract in front of `pi-acp` as `agent-host-ag-ui` exposes natively — the **only** component in the interactive chat stack that imports `acp-go-sdk`.

### 4.2 Safe Execution Sequence

> **Daily-use interruption rule:** Today's `pkg/chatbuffer` (and the replacement in-memory AG-UI room store) clears live scrollback on any `simple_wiki` server restart (durable `agent.chat_context` in frontmatter survives). Restarting `wiki-cli pool` / `acp-agui-adapter` drops live ACP subprocesses (next message spawns a fresh session). Steps 2–4 are ordered so the new AG-UI stack is built and tested side-by-side before cutover, giving instant rollback at every step.

#### Step 0 — Read-Only Host Runtime & Connectivity Audit

- **Daily-use interruption:** **None** (read-only).
- **Actions:**
  1. **Verify network direction (critical prerequisite):** Confirm `simple_wiki` (home server) can directly HTTP-POST to the pool host over Tailscale/LAN (e.g., `http://<pool-host>:<port>/run`), just as it would for remote AgentOS AG-UI agents. If NAT/firewall blocks server → pool-host HTTP, plan a Tailscale address or single tunnel before Step 3.
  2. Inspect the pool host's systemd unit (`--agent-path`, `--agui-agents-config`, `--a2a-port`, `--a2a-state-path`) and server logs for any `POST /api/agui/run` or MCP `ChatService` tool callers (`SendMessage`, `ClearChat`, etc.).
  3. Capture one cold-start `WIKI_ACP_DEBUG=1` trace to verify whether `"A2A adaptor initialized..."` fires during `NewSession` or inside turn 1 `Prompt`.
  4. Check the wiki data directory for legacy `ai_agent_chat_context` frontmatter keys (`server/chat_context_migration_job.go`).
- **What could break:** Nothing.
- **Verification:** Written audit confirming server → adapter HTTP reachability, `pi-a2a-adaptor` emission point, and active MCP/A2A/AG-UI consumers.

#### Step 1 — Immediate Defect Fix & Daily-Use Hygiene (Separate from Protocol Migration)

- **Daily-use interruption:** Brief `wiki-cli pool` restart + one `simple_wiki` deploy (clears in-memory scrollback once; schedule between household chat turns).
- **Changes:**
  - **Fix PR #1639's misnamed tool-call-results-as-Memories defect (orthogonal to surface consolidation):** Merge `feat/harness-injected-chat-memories` (`ff8f9145`) to `main` so `🧠 Memories` discloses **only** harness-inserted pre-inference results (`ChatInjectedMemories`) and model-invoked `SemanticSearch` calls appear solely as ordinary tool calls (never labelled as memories).
  - Add an `inTurn` guard to `wikiChatClient.SessionUpdate` (`cmd/wiki-cli/pool.go:1093-1136`) to stop the `"A2A adaptor initialized..."` stray bubble immediately (plus fix upstream `pi-a2a-adaptor` if Step 0 shows it emits inside turn 1).
  - Clean up `<page-chat-panel>` header (`page-chat-panel.ts:982-1000`): remove the doubled `.panel-title` + `<agent-selector>` label and resolve the `State` pill vs. `<agent-details-dialog>` duplication (per Question 3; also consider renaming `<agent-details-dialog>`'s `"Chat memory"` heading to `"Page continuity notes"` / `"Agent state"` so it never collides with **memories**).
  - Fix `RequestPermissionFromUser` missing `option (api.v1.exclude_from_mcp) = true;` (`chat.proto:94`).
- **What could break:**
  - **Session history / replay:** One-time in-memory buffer reset on deploy; replay unchanged afterward.
  - **Scheduled turns & A2A:** Untouched.
- **Browser verification (real chat turn):**
  1. On a fresh page / after pool restart, open `<page-chat-panel>` and send a real question about a household fact on another page.
  2. Confirm: no `"A2A adaptor initialized..."` bubble, single clean agent name in header, no duplicate `State` pill, and `🧠 Memories (...)` displays the harness-inserted pre-inference chunks and survives a hard reload (`Ctrl+Shift+R`).
  3. Trigger a turn where the model explicitly invokes the `SemanticSearch` MCP tool; confirm its output renders as an ordinary tool-call pill and **never** under the `🧠 Memories` disclosure.
  4. Open **Tools → Agent Details** and verify Schedules, page continuity notes (`agent.chat_context`), and Background activity render intact.

#### Step 2 — Complete `pkg/agui` Wire Model & Build the Standalone `ACP → AG-UI` Edge Adapter

- **Daily-use interruption:** **None.** The new adapter runs alongside the existing pool on a new port; production `<page-chat-panel>` is untouched.
- **Changes:**
  - **Extend `pkg/agui/events.go`** so AG-UI 1.0 is 100% lossless for wiki chat:
    - Add concrete structs for `REASONING_START`, `REASONING_MESSAGE_START`, `REASONING_MESSAGE_CONTENT`, `REASONING_MESSAGE_END`, `REASONING_END` (constants already exist at `pkg/agui/events.go:21-26`).
    - Add `MESSAGES_SNAPSHOT` event struct carrying full replayable messages (ID, role, `name`, text content, reasoning, tool calls with `startedAtMs`/args/result/status).
    - Extend `Message` content encoding to support AG-UI multimodal content parts (text + binary image blocks with MIME type and base64 data) while staying backwards-compatible with plain string `content`.
    - Add `CUSTOM` event struct (used sparingly for room-level notifications like `chat_cleared` and `agent_changed`).
  - **Build `cmd/wiki-cli/acp_agui_adapter.go` (exposed as `wiki-cli acp-adapter`):**
    - Extract the local ACP subprocess & per-`threadId` session lifecycle + idle reaper from `pool.go` (zero wiki gRPC clients!).
    - Serve `POST /run` (standard AG-UI 1.0 HTTP+SSE) and `GET /healthz` (plus optional bearer token auth):
      - Maps `RunAgentInput` (text + multimodal image parts + `Context` items) → `acp.PromptRequest` (`acp.TextBlock` + `acp.ImageBlock`).
      - Maps ACP `SessionUpdate` → AG-UI SSE (`RUN_STARTED`, `TEXT_MESSAGE_*`, `REASONING_*`, `TOOL_CALL_*` with millisecond `timestamp`, `ACTIVITY_SNAPSHOT` for `PLAN`, `RUN_FINISHED`).
      - Maps ACP `RequestPermission` → pauses the ACP callback on a per-`interruptId` channel and closes the current SSE response with `RUN_FINISHED` (`status: "interrupt"`); a follow-up `POST /run` with matching `Resume` unblocks the ACP callback and streams the remainder of the turn!
      - Context cancellation on the HTTP request cancels the active ACP `promptCtx` cleanly.
      - Any ACP notification arriving outside an active `POST /run` is dropped and logged to stderr (structurally blocking startup leaks).
- **What could break:** Nothing in production (purely additive).
  - **Key design edge case to unit-test thoroughly:** Interrupt/resume across two HTTP requests while a single ACP `conn.Prompt()` goroutine remains suspended inside `RequestPermission` (including timeout/cleanup if the user never responds or clicks Cancel while suspended!).
- **Verification:**
  1. Start `wiki-cli acp-adapter --agent-path <pi-acp> --listen :9090` on a dev/staging host.
  2. Run a real turn via `curl -N -X POST http://.../run` with a `RunAgentInput` JSON payload (and a second turn with a base64 image part + a tool-approval trigger).
  3. Confirm standard AG-UI SSE stream (`RUN_STARTED` → `REASONING_*` → `TOOL_CALL_*` → `TEXT_MESSAGE_*` → `RUN_FINISHED`), interrupt/resume round-trip, and zero startup banner leaks.

#### Step 3 — Upgrade `simple_wiki` Server into the AG-UI-Native Multiplayer Room Hub

- **Daily-use interruption:** One `simple_wiki` server deploy (clears in-memory `chatbuffer`). Old `ChatService` can remain mounted in parallel during Step 3 until Step 4 switches the frontend, so daily chat is unaffected while verifying the new endpoints.
- **Changes:**
  - **Unified AG-UI Agent Registry (`server/agent_registry.go`, `server/agent_config.go`):**
    - Allow configuring ALL agents — including the local `acp-agui-adapter` and AG-UI-native hosts like **`agent-host-ag-ui`** / AgentOS — as AG-UI endpoints (`id`, `display_name`, `description`, `endpoint`, `token_env`, health probe). Keep `local-acp` (or an explicit ID alias) mapped to the local adapter so existing `agent.chat_agent` frontmatter bindings on wiki pages keep working seamlessly.
  - **Single Outbound AG-UI Client (`internal/agui/client.go`):**
    - Promote and clean up the AG-UI HTTP+SSE client mechanics already proven in `cmd/wiki-cli/agui_agent.go` (`buildRunInput`, `executeRun`, `consumeSSEStream`, `agui.SSEReader`, interrupt/resume) directly inside `simple_wiki`, calling any agent's `POST /run` (`acp-agui-adapter` or `agent-host-ag-ui`) identically.
  - **In-Process Wiki Context & Memory Harness (`internal/agui/harness.go`):**
    - Port `harnessMemoryInjection` (`cmd/wiki-cli/memories.go`) into `simple_wiki`, calling `s.semanticSearcher` directly in-process with the sending user's Tailscale identity (`tailscale.IdentityFromContext(ctx)`).
    - Read `agent.chat_context` (`AgentChatContextStore`), transcript handoff on agent switch, and image attachments (`ChatAttachmentStore`) directly in-process.
    - Assemble `RunAgentInput` (`threadId: page`, `messages` with `name` + multimodal image parts, `context` containing multiplayer instructions, turn-1 page continuity, and per-turn `## Retrieved Wiki Memories`).
    - Record and broadcast `ACTIVITY_SNAPSHOT` (`activityType: "memories_injected"`) directly into the room's AG-UI stream before starting the outbound agent run.
  - **AG-UI Page Room Store & Upstream Endpoints (`internal/agui/room.go`, `internal/agui/endpoint.go`):**
    - Replace the `chatbuffer`-wrapping `AgentRunEndpoint` with a native AG-UI room store (200 messages / 24h TTL per page, concurrent pages, multiple subscribers per page, atomic first-answer-wins interrupt resolution).
    - Expose:
      - `GET /api/agui/threads/{page}/events` — persistent multiplayer AG-UI SSE stream with full snapshot replay on connect (`MESSAGES_SNAPSHOT`, `ACTIVITY_SNAPSHOT` for `memories_injected` and `PLAN`, `STATE_SNAPSHOT`, active run & pending interrupts).
      - `POST /api/agui/run` — standard AG-UI 1.0 endpoint (`Accept: text/event-stream` for external single-run AG-UI clients; `Accept: application/json` → `202 Accepted` for multiplayer browsers already listening on the room stream).
      - `POST /api/agui/threads/{page}/cancel`, `DELETE /api/agui/threads/{page}`, `GET /api/agui/threads/{page}/status`.
- **What could break:**
  - **Existing `agent.chat_agent` page bindings:** Preserve stable agent IDs in the new unified AG-UI registry so pages pinned to the default agent don't fail lookup.
  - **Tailscale identity & private pages:** Verify `SemanticSearch` under the sending user's identity behaves as expected on shared household pages (see Section 5, Question 4).
  - **Scheduled turns & A2A:** Completely unaffected (still on `ScheduledTurnService` and `cmd/wiki-cli/a2a.go`).
- **Verification:**
  1. Connect two terminals to `GET /api/agui/threads/test_page/events` (simulating two multiplayer browsers).
  2. POST a real turn to `POST /api/agui/run` against the `acp-agui-adapter`.
  3. Confirm both listeners receive identical AG-UI events (`ACTIVITY_SNAPSHOT` `memories_injected`, `RUN_STARTED`, `REASONING_*`, `TOOL_CALL_*`, `TEXT_MESSAGE_*`, `RUN_FINISHED`), and a third late-joining subscriber immediately replays the complete turn via `MESSAGES_SNAPSHOT` + `ACTIVITY_SNAPSHOT`.

#### Step 4 — Cut Over `<page-chat-panel>` & `@ToAssistant` to Pure AG-UI

- **Daily-use interruption:** One `simple_wiki` server deploy (clears in-memory buffer once) + point live traffic at `acp-agui-adapter`. Keep old `ChatService` endpoints dormant for one release cycle as an instant rollback safety net.
- **Changes:**
  - Create one typed frontend AG-UI client (`static/js/services/agui-chat-client.ts`) managing `GET /api/agui/threads/{page}/events` (with exponential reconnect), `POST /api/agui/run` (send message + resume interrupt), cancel, clear, and status.
  - Update `static/js/web-components/page-chat-panel.ts` to use `agui-chat-client.ts` exclusively (removing `ChatService` Connect client imports and custom `ChatEvent` switch).
  - Update `static/js/web-components/chat-message-bubble.ts`:
    - Bind `.reasoning` directly from AG-UI `REASONING_*` events and delete `_splitReasoningFromRenderedHtml` (`DOMParser` `<details>` hack, lines `1105-1128`).
    - Delete `backgroundTask` (`lines 691,814,1276-1369`) and anchor the single 30s long-running tool card to `TOOL_CALL_START.timestamp` (survives reload!).
    - Delete dead `reactions` UI (`lines 685,820-833`).
  - Update `static/js/web-components/wiki-page-app-host.ts` (`@ToAssistant`) to send via the AG-UI endpoint and dispatch a `simple-wiki:open-chat-panel` event so `<page-chat-panel>` opens automatically on `/<page>/view` (and show a brief notice + link to `/<page>/view` on `/bare` and `/read`).
  - Update Storybook stories, frontend unit tests, Playwright E2E specs (`e2e/tests/page-chat-panel.spec.ts`, `chat-pool-permissions.spec.ts`, `page-app-lang-toassistant.spec.ts`), and `internal/syspage/embedded/help_chat.md`.
- **What could break:**
  - **Markdown rendering of streamed deltas:** `TEXT_MESSAGE_CONTENT` delivers incremental deltas; `<page-chat-panel>` accumulates markdown text and calls `PageManagementService.RenderMarkdown` (debounced, matching existing streaming cadence) or renders cleanly on chunk boundaries.
  - **Multiplayer & approvals:** Test two browser tabs on the same page simultaneously — verify both tabs see user messages, live streaming, `🧠 Memories`, tool calls, and that clicking Approve in Tab 1 immediately clears the approval prompt in Tab 2.
  - **Reload mid-turn:** Verify reloading while a turn is actively streaming replays `MESSAGES_SNAPSHOT` + `RUN_STARTED` (keeping the Stop button active) and continues streaming live tokens seamlessly.
- **Browser verification (real chat turn — end-to-end acceptance):**
  1. Open the home page in **two browser tabs** (Tab A & Tab B) with `<page-chat-panel>` open.
  2. In Tab A, send a question about a fact on another wiki page plus a pasted screenshot.
  3. Confirm in **both** tabs: `🧠 Memories` disclosure shows harness-injected chunks, `💭 Reasoning` streams cleanly without raw `<details>` markup, tool calls expand and persist elapsed time across a hard reload (`Ctrl+Shift+R`), pasted image is understood by the assistant, and Stop cancels cleanly mid-turn.
  4. Trigger a tool permission request, approve in Tab A, confirm Tab B's prompt clears immediately and the turn finishes.
  5. Click a `@ToAssistant` button on a page app with the chat drawer closed; confirm `<page-chat-panel>` opens and streams the reply.
  6. Switch agents in `<agent-selector>` to **`agent-host-ag-ui`** (or any other AG-UI-native agent) and confirm identical UX with zero protocol translation layers; optionally point **Dojo** (or `curl`) at `POST /api/agui/run` and confirm it speaks the exact same AG-UI event stream with zero wiki-specific glue.

#### Step 5 — Delete Legacy `ChatService`, `pkg/chatbuffer`, and Pool Reverse-Tunnel

- **Daily-use interruption:** One `simple_wiki` server deploy (clears in-memory room once) + retire the old `wiki-cli pool` systemd service (replaced by `wiki-cli acp-adapter`). Perform only after Step 4 has run cleanly in daily household use.
- **Changes:**
  - Delete `api/proto/api/v1/chat.proto` (20 legacy RPCs) and `internal/grpc/api/v1/chat.go` (1,017 lines). If Step 0 shows agents/scripts call MCP `SendMessage`/`ClearChat`/`GetChatStatus`/`CancelAgentPrompt`, keep thin MCP-only tool handlers backed directly by the AG-UI room coordinator.
  - Delete `pkg/chatbuffer/` (1,198 lines — superseded by `internal/agui/` room store).
  - Delete `cmd/wiki-cli/agui_agent.go` (645 lines — AG-UI→ACP shim), the legacy pool reverse-tunnel in `cmd/wiki-cli/pool.go` (~2,500 lines), and `cmd/wiki-cli/memories.go` (moved in-process to `simple_wiki` in Step 3).
  - Delete `eval/pre_post.go` `ReactToMessage` fixture, stale `wiki-cli mcp --page` comments, and (if Step 0 confirms zero `ai_agent_chat_context` legacy keys) `server/chat_context_migration_job.go`.
  - Run `devbox run go:generate` and update `help_chat.md` and `help_agent_inventory.md`.
- **What could break:**
  - Any external script calling `wiki-cli call ChatService.*` or an old `wiki-cli pool` binary left running on the pool host (mitigated by Step 0 audit and stopping the old systemd unit).
  - **Scheduled turns & A2A:** Keep `ScheduledTurnService` and `cmd/wiki-cli/a2a.go` working until Step 6 (ensure shared ACP spawn helpers are kept in a small package used by `acp-adapter`, `scheduled_turn.go`, and `a2a.go`).
- **Browser verification (real chat turn):**
  1. Repeat Step 4's real chat turn (text + pasted image + reload replay + Stop + approval) on the cleaned-up binary with only `simple_wiki` + `wiki-cli acp-adapter` running.
  2. Confirm **Tools → Agent Details** still displays Schedules, page continuity notes (`agent.chat_context`), and Background activity, and verify a scheduled cron turn still runs and logs to Background Activity.

#### Step 6 (Optional Follow-On) — Collapse Scheduled Agents & A2A Onto the Same `ACP → AG-UI` Adapter

- **Daily-use interruption:** Brief server deploy + pool host unit update.
- **Changes:**
  - **Scheduled Agents:** Change `server/agent_turn_job.go` to invoke the page agent's AG-UI `POST /run` endpoint (`threadId: "scheduled-<page>-<scheduleId>"`) via `internal/agui/client.go`, collecting the final assistant text and writing `agent.chat_context.background_activity`. Retire `ScheduledTurnService` and `cmd/wiki-cli/scheduled_turn.go` — eliminating the second ACP client (`scheduledTurnClient`) and enabling scheduled turns to run on remote AgentOS AG-UI agents too!
  - **Inbound A2A (`cmd/wiki-cli/a2a.go`):** If inbound A2A stays active, optionally route `a2a.go` tasks to the `ACP → AG-UI` adapter's `POST /run` instead of spawning its own `a2aTaskClient` ACP subprocesses — leaving **literally one ACP client** in the entire repository.
- **Verification:** Trigger a scheduled turn via **Tools → Agent Details** / cron, confirm it completes and appends a `background_activity` entry; send a test A2A `message/send` task if A2A is active.

---

## 5. Open Questions for the User

1. **Confirm `"A to C"` = ACP (and A2A scope):** Confirm that the edge adapter is **ACP → AG-UI** (`pi-acp` → AG-UI 1.0). For inbound **A2A** (`cmd/wiki-cli/a2a.go`), should it stay as a separate gateway, route through the `ACP → AG-UI` adapter in Step 6, or be retired?
2. **Network connectivity (`simple_wiki` → `ACP → AG-UI` adapter):** Can the `simple_wiki` server directly HTTP-POST to the host running `pi-acp` over Tailscale/LAN (e.g., `http://<pool-host>:<port>/run`), the same way it will reach remote AgentOS AG-UI endpoints? If the adapter lives behind NAT where the server cannot dial it, we need a reverse tunnel strategy in Step 2.
3. **Single home for `agent.chat_context` (`State` pill vs. `<agent-details-dialog>`):** Under AG-UI-only, `STATE_SNAPSHOT` is a first-class AG-UI event. Which single UX do you want?
   - **Option A:** Remove the `🧠 State` pill from `<page-chat-panel>` and keep **Tools → Agent Details** (`<agent-details-dialog>`) as the sole place for `agent.chat_context` + Schedules + Background Activity (with an optional compact header button in `<page-chat-panel>` to open it).
   - **Option B:** Drive a live `State` drawer in `<page-chat-panel>` from real AG-UI `STATE_SNAPSHOT` / `STATE_DELTA` events, and remove the duplicate `"Chat memory"` section from `<agent-details-dialog>` so `<agent-details-dialog>` owns only Schedules + Background Activity.
4. **Fate of page continuity notes (`agent.chat_context` / `## Your Restored Memory`) & per-user authorization for harness memories:**
   - Now that per-turn harness-inserted **memories** (`54de42f0`) are built, should `simple_wiki` keep injecting `agent.chat_context` (`## Your Restored Memory`) on turn 1 as page continuity notes (ideally retitled so it is not confused with **memories**), or simplify/drop it once harness memories are proven?
   - Moving pre-inference harness retrieval in-process inside `simple_wiki` lets us run `SemanticSearch` under the **sending user's** Tailscale identity (preventing private pages from leaking into a page chat). Is per-sender authorization what you want, or should a shared page chat use a shared household/page read scope?
5. **Scheduled Agents unification (Step 6):** Should migrating `ScheduledTurnService` onto the same AG-UI `POST /run` client be part of this consolidation roadmap, or deferred until interactive chat is fully cut over?
6. **MCP chat tools & `@ToAssistant` on `/bare` / `/read`:**
   - Do any agents, skills, or scripts currently call `ChatService.SendMessage` / `ClearChat` via MCP (meaning Step 5 should keep thin MCP tool shims over the AG-UI room hub), or can those MCP tools be retired too?
   - On `/bare` (kiosk/embed) and `/read`, when a user clicks a `@ToAssistant` page-app button, should it show a compact toast with a link to `/<page>/view`, or should `<page-chat-panel>` be mounted there too?

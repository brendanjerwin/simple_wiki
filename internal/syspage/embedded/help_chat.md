+++
identifier = "help_chat"

[wiki]
system = true
+++

#help #agents

# Chat & Live Activity

Every page has an AI assistant chat panel. The panel header shows an **agent
selector** — a compact control that displays the agent currently bound to the
page and lets any participant switch to a different one.

## Attaching files and images

You can hand the agent screenshots, photos, PDFs, or any other file directly
from the chat input:

- **"+" button** — opens a small menu with choices for *Upload file* (any
  type), *Photo library* (images), *Camera* (capture a photo on mobile), and
  *Paste from clipboard* (reads an image directly from the system clipboard
  when supported by the browser).
- **Paste** — paste an image or file directly from the clipboard via `Ctrl+V`/
  `Cmd+V`, right-click Paste, or mobile keyboard image paste (Gboard/Android
  and iOS/iPadOS) anywhere in the open chat panel.
- **Drag-and-drop** — drag a file onto the chat input area from your file
  manager or another browser tab (desktop).

After attaching, each item appears as a **chip** inside the draft input with a
**×** to remove it before sending. Images show a small thumbnail; other files
show a paper-clip icon. You can attach multiple items in one message.

On send, attachments are uploaded and embedded in the message as markdown
image links (`![filename](url)`) or file links (`[filename](url)`). Images are
also handed to the agent as native image content, so it sees them directly
rather than following a link — up to 5 images per message, 5 MiB each. Other
file types arrive only as links, which the agent reads itself.

The **"+"** opens the attach menu from the same composer. The **Send**
control appears only once your draft has text or pending attachments.

**Storage**: Attachments are transient — stored in memory for the duration of
the session (up to 24 hours) and never written to the wiki, exported, or
included in logs or backups. Nothing outlives the server process. The binding is durable:
it persists in page frontmatter under the `agent.chat_agent` subtree (managed
exclusively by `AgentInventoryService`), survives session close/reopen and pool
restarts, and applies to **all** participants viewing the page. A switch is a
visible chat event everyone shares; when it takes effect, the new agent is
introduced to the conversation with the recent transcript as context, so
continuity is preserved even though the underlying agent process is new. The
header shows who you are *talking to*; each assistant reply is additionally
labeled with the agent that produced it, so replies made while a switch is in
flight are never mislabeled.

Only agents registered in the server's inventory appear in the list; each entry
shows its availability (green dot = reachable, grey = not connected). The active
agent's availability indicator in the selector derives from the same live thread
status (`GET /api/agui/threads/{page}/status`) that drives the composer and
connection status banner, so the panel never shows conflicting availability
states. The local agent appears when the pool daemon has registered itself with
the server; remote agents (AG-UI endpoints, see [[help_agent_inventory]]) appear
as configured by the server operator, marked unavailable until their routing is
brought online. You can bind an agent that is currently unavailable — the
binding sticks, and routing starts when the agent becomes reachable.

While the assistant works a turn, the
panel shows **live activity** so you can see what it is actually doing instead of
staring at a blank "thinking" state — which matters most during long-running turns
like a daily reflection or a dinner plan.

A **Stop** button is shown for the whole active turn — while thinking, using
tools, and streaming — not just while waiting for the first token. It cancels
the active run via `POST /api/agui/threads/{page}/cancel`.

## Assistant turn sections and live tool-use progress

Sections inside each assistant turn render in the order they happen —
**🧠 Memories**, **💭 Thinking / Reasoning**, **🔧 Tools**, and finally the
**response text**. All three collapsible sections start **collapsed by default**
with their summary headers visible so long multi-tool turns stay compact on both
desktop and mobile:

- **🧠 Memories disclosure** — before each interactive chat turn is sent
  to the agent, the pool harness automatically runs a pre-inference
  `SearchService.SemanticSearch` against the wiki using the user's message (top
  5 chunks, max 2 per page, no score cutoff) and inserts any matching chunks
  into the prompt as a delimited `## Injected Wiki Memories` block. Those
  inserted chunks — and only those chunks — are the turn's **memories**. A
  collapsed-by-default **🧠 Memories** section appears first in the turn,
  showing the exact payload inserted into that turn — search query, injected
  chunk count, and every injected chunk's rank, page title/link, page
  identifier, heading path, similarity score, and full untruncated chunk text
  (never re-queried). When the pre-inference search returns zero results,
  nothing is injected and the header shows **Memories (0 results)** so you
  can tell a zero-hit search apart from a turn with no injection; when the
  search errors or times out, the turn still proceeds without a memory block and
  the header shows **Memories (error)**. Any `SemanticSearch` tool calls the
  agent chooses to invoke itself are ordinary searches rendered in the Tools
  section — never memories.
- **💭 Thinking / Reasoning channel** — when an agent streams thinking/reasoning
  blocks, they appear in a collapsed-by-default collapsible section right below
  Memories (**💭 Thinking…** while streaming before answer text arrives, then
  **💭 Reasoning**). Expand the header whenever you want to read the thought
  stream.
- **🔧 Tools section** — all tool calls for the turn are grouped into a single
  collapsed-by-default **🔧 Tools (N)** section placed directly above the
  response text. The summary header shows the total tool-call count at a glance
  along with live running or failed counts (`· 1 running`, `· 1 failed`) when
  applicable. Expanding the section reveals all tool entries in a compact
  wrapping chip flow showing each call's status (`•` pending, `⏳` running, `✅`
  completed, `❌` failed), kind glyph (when known), tool name, and duration
  (ticking live while running, final duration once finished). Tap any chip with
  inspectable payload (or press `Enter`/`Space` when focused) to open a
  dedicated per-call modal dialog (a near-full-screen sheet on mobile, centered
  panel on desktop) showing the tool name, kind glyph, status, start time and
  duration, and the full scrollable, selectable payload — pretty-printed JSON
  **Arguments** and **Result**, plain-text **Detail**, and distinct **Error**
  styling when a tool fails. If the call is still running, the open modal
  updates live as new state arrives. Close it via the close button, clicking the
  backdrop, or pressing `Escape`; focus returns to the originating chip.
- **Page continuity notes & schedules** — durable page-level `agent.chat_context`
  notes, schedules, and background activity live in one place: **Tools → Agent
  Details** (no duplicate `State` pill in the chat drawer header).
- **Honest run outcomes** — clicking **Stop** or hitting an agent turn error
  displays a dismissible **Run cancelled** or **Run ended with an error**
  status bar so interrupted turns are never mistaken for completed ones.

## Plan progress

When the assistant reports an execution plan, the panel renders it as a live
checklist that updates in place as the work proceeds: `☐` pending, `🔄` in
progress, `☑` completed. This is the at-a-glance "what is it doing right now"
indicator for multi-step turns.

## Agent Selector gRPC Tools

The agent selector is backed by gRPC methods on the `AgentInventoryService`:

| Method | Description |
|--------|-------------|
| `ListAgents` | Returns every agent registered in the inventory with availability status. |
| `GetPageAgent` | Returns the agent currently bound to a page (the *desired* agent), falling back to the default if none is set. A nonexistent page returns `NotFound` (not the default-agent fallback). |
| `SetPageAgent` | Binds an agent to a page. Persists immediately; affects all participants. Accepts currently-unavailable agents; only unknown agent IDs are rejected. |

The pool-only methods (`RegisterPoolAgent`, `RequestPermissionFromUser`, and the
ChatService helpers `GetChatMessages` / `NotifyAgentAttached`) are how the pool
daemon keeps the inventory, permission prompts, and the *effective* (currently
attached) agent honest; they are excluded from MCP and not exposed as agent
tools. `AgentInventoryService` powers the browser agent selector over gRPC-Web
and is not registered on MCP.

## Agent selector menu

The agent selector's menu always stays within the browser window. It opens
below the selector by default and flips above the trigger when there isn't
room; near the window's right edge it grows leftward. Long agent lists scroll
inside the menu rather than spilling past the window, and the menu repositions
itself while it is open as the page scrolls or the window resizes. The same
behavior backs the editor toolbar's upload menu and hashtag popovers.

## For Agents

These indicators are bound to the [Agent Client Protocol
(ACP)](https://agentclientprotocol.com) model — there is nothing to author on the
page. Any agent driven through the wiki pool surfaces them automatically:

- ACP `tool_call` / `tool_call_update` notifications carry `kind`, `status`
  (`pending` / `in_progress` / `completed` / `failed`), `rawInput`, `content`,
  `rawOutput`, and `locations`. The pool bridge forwards `kind` and a concise
  `detail` describing what the tool is doing — the affected `path:line`, else the
  tool input (for pi-acp MCP calls, the actual nested tool name + args), else the
  output. The agent's `title` is often a generic category (e.g. `mcp`), so the
  `detail` is where the specifics show up.
- ACP `plan` notifications are forwarded as a structured plan attached to the
  current assistant message — not flattened into the message text — so the UI can
  render the live checklist above.
- Before forwarding each interactive user message, the pool daemon runs a
  pre-inference `SearchService.SemanticSearch` with the user's message
  (`limit=5`, `max_chunks_per_page=2`, no score threshold, bounded by a 3s
  per-attempt / 5s overall deadline with at most 1 retry for transient errors),
  inserts any matching chunks into the prompt under `## Injected Wiki Memories`
  (separated from the session-start `## Your Restored Memory` frontmatter
  snapshot), and attaches the exact same inserted payload (or its zero-hit /
  error record) to the assistant message via `SendInjectedMemoriesNotification`
  for live streaming (`ChatInjectedMemories`) and chatbuffer replay. Scheduled
  turns and A2A tasks do not go through interactive chat injection, and
  model-initiated `SemanticSearch` tool calls remain ordinary tool calls (never
  memories).

ACP has no concept of sub-agents; an agent's own delegated work appears in the
stream as ordinary tool calls, rendered like any other.

The pool daemon self-updates: it periodically checks the wiki server's build
commit and, on a mismatch, drains in-flight work and exits so its bootstrapper
downloads the matching `wiki-cli` and restarts. A server deploy therefore
propagates to the pool within a few minutes without manual intervention. Set
`WIKI_ACP_DEBUG=1` on the pool to log the full ACP tool-call payloads for
debugging.

See also [[help-scheduled-agents]] for headless, cron-driven agent turns (which
record their activity to page history rather than the live chat panel).

## AG-UI HTTP+SSE Endpoints (`/api/agui/...`)

The wiki server exposes a standard [AG-UI](https://docs.ag-ui.com) 1.0
multiplayer room hub protected by the same Tailscale identity middleware as
`/mcp` and the gRPC API:

- **`POST /api/agui/run`**: Accepts AG-UI `RunAgentInput` JSON (`threadId` =
  wiki page identifier, optional `runId`, `messages`, optional `resume` entries
  to answer pending permission interrupts).
  - With `Accept: text/event-stream` (or default), streams the single run as
    standard AG-UI SSE (`RUN_STARTED`, `ACTIVITY_SNAPSHOT` `memories_injected`
    from in-process `SemanticSearch`, `REASONING_*`, `TOOL_CALL_*`,
    `TEXT_MESSAGE_*`, `ACTIVITY_SNAPSHOT` `PLAN`, `STATE_SNAPSHOT`, and terminal
    `RUN_FINISHED` or `RUN_ERROR`); closing the HTTP request cancels that run.
  - With `Accept: application/json`, starts or resumes the run asynchronously
    (`202 Accepted`, or `200 OK` if an interrupt was already resolved by another
    participant) while all connected tabs receive events on the persistent room
    stream.
- **`GET /api/agui/threads/{page}/events`**: Persistent multiplayer AG-UI SSE
  stream for `{page}` with full snapshot replay on connect
  (`MESSAGES_SNAPSHOT`, `ACTIVITY_SNAPSHOT` for `memories_injected` and `PLAN`,
  `STATE_SNAPSHOT`, active `RUN_STARTED`, and any pending `interrupt`s).
- **`POST /api/agui/threads/{page}/cancel`**: Cancels any active/queued run and
  releases any suspended permission interrupt on `{page}`.
- **`DELETE /api/agui/threads/{page}`**: Clears the in-memory room history for
  `{page}` and broadcasts a `CUSTOM` `chat_cleared` event.
- **`GET /api/agui/threads/{page}/status`**: Returns JSON status for `{page}`
  (`connected`, `running`, bound `agentId`, `messageCount`,
  `pendingInterruptCount`; append `?probe=1` to run a live `/healthz` check).
- **Agent-agnostic**: Works identically whether the page is bound to the wiki
  pool daemon, the local `wiki-cli acp-adapter`, or any native AG-UI host (such
  as `agent-host-ag-ui`).
- **Browser client**: The page chat panel (`<page-chat-panel>`) and page-app
  `@ToAssistant` actions speak AG-UI directly to these endpoints (no gRPC
  `ChatService` dependency). Pressing an `@ToAssistant` button opens the chat
  panel automatically on `/view` (or shows an **Open chat** toast link on
  `/bare` / `/read`), and streaming reasoning, tool calls, plans, permission
  interrupts, and harness-injected `memories_injected` disclosures render
  directly from AG-UI events.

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
shows its availability (green dot = reachable, grey = not connected). The local
agent appears when the pool daemon has registered itself with the server; remote
agents (AG-UI endpoints, see [[help_agent_inventory]]) appear as configured by
the server operator, marked unavailable until their routing is brought online.
You can bind an agent that is currently unavailable — the binding sticks, and
routing starts when the agent becomes reachable.

While the assistant works a turn, the
panel shows **live activity** so you can see what it is actually doing instead of
staring at a blank "thinking" state — which matters most during long-running turns
like a daily reflection or a dinner plan.

A **Stop** button is shown for the whole active turn — while thinking, using
tools, and streaming — not just while waiting for the first token. It cancels the
turn via the ACP `session/cancel` path.

## Live tool-use progress

As the assistant invokes tools, each one appears in the message it belongs to:

- **While a tool is running** (`pending` or `in_progress`) it shows an expanded
  row: a status indicator, a glyph for the tool kind (read, edit, execute,
  search, think, fetch, …), the tool title, the elapsed time, and a detail line
  (for example the file `path:line` it is touching). The detail area is
  height-bounded and scrolls, so a chatty tool can't blow out the layout.
- **When a tool finishes** (`completed` or `failed`) the row collapses to a
  compact pill. Click any tool pill (or press `Enter`/`Space`) to expand a
  structured inspector showing pretty-printed JSON **Arguments**, **Result**,
  and distinct **Error** styling when a tool fails.

## Collapsible reasoning, agent state, and run outcomes

- **Reasoning channel** — when an agent streams thinking/reasoning blocks, they
  are surfaced in a dedicated collapsible **💭 Reasoning** section above the
  final answer instead of cluttering the main message body.
- **Memories disclosure** — before each interactive chat turn is sent
  to the agent, the pool harness automatically runs a pre-inference
  `SearchService.SemanticSearch` against the wiki using the user's message (top
  5 chunks, max 2 per page, no score cutoff) and inserts any matching chunks
  into the prompt as a delimited `## Injected Wiki Memories` block. Those
  inserted chunks — and only those chunks — are the turn's **memories**. A
  collapsed-by-default **🧠 Memories** disclosure appears above the answer
  showing the exact payload inserted into that turn — search query, injected
  chunk count, and every injected chunk's rank, page title/link, page
  identifier, heading path, similarity score, and full untruncated chunk text
  (never re-queried). When the pre-inference search returns zero results,
  nothing is injected and the disclosure shows **Memories (0 results)** so you
  can tell a zero-hit search apart from a turn with no injection; when the
  search errors or times out, the turn still proceeds without a memory block and
  the disclosure shows **Memories (error)**. Any `SemanticSearch` tool calls the
  agent chooses to invoke itself are ordinary searches rendered in the tool-call
  row — never memories.
- **Live agent state drawer** — when the page has persisted memory in
  `agent.chat_context` (goals, pending items, conversation summary, or key
  context), a **State** pill appears in the chat panel header to inspect it on
  demand and refreshes automatically as turns finish.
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

The pool-only methods (`RegisterPoolAgent`, and the ChatService helpers
`GetChatMessages` / `NotifyAgentAttached`) are how the pool daemon keeps the
inventory and the *effective* (currently attached) agent honest; they are not
exposed as agent tools.

An agent can call `SetPageAgent` to hand off to a different agent. The next
message on that page routes to the newly bound agent, with the transcript
carried over.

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

## AG-UI HTTP+SSE Endpoint (`POST /api/agui/run`)

The wiki server also exposes a standard [AG-UI](https://docs.ag-ui.com) 1.0
HTTP+SSE producer at `POST /api/agui/run`, protected by the same Tailscale
identity middleware as `/mcp` and the gRPC API:

- **Request body**: AG-UI `RunAgentInput` JSON with `threadId` set to the wiki
  page identifier, optional `runId`, `messages` (the trailing `user` message is
  posted to the page's chat session), and optional `resume` entries to answer
  pending permission interrupts.
- **Response stream**: `text/event-stream` emitting `RUN_STARTED`, initial and
  final `STATE_SNAPSHOT` (reflecting the page's `agent.chat_context`),
  `STEP_STARTED`/`STEP_FINISHED`, `TEXT_MESSAGE_START`/`CONTENT`/`END`
  (incremental deltas), `TOOL_CALL_START`/`ARGS`/`END`/`RESULT`,
  `ACTIVITY_SNAPSHOT` (execution plans, background tasks, and
  `memories_injected` payloads), and terminal
  `RUN_FINISHED` (`success`, `interrupt`, or `cancelled`) or `RUN_ERROR`.
- **Cancellation**: Closing/aborting the HTTP request cancels the in-flight
  agent turn on that page.
- **Agent-agnostic**: Works identically whether the page is bound to a local
  ACP agent or a remote AG-UI backend.

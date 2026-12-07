+++
identifier = "help_scheduled_agents"

[wiki]
system = true
+++

#help #agents

# Scheduled Agents

Pages can declare cron-driven background AI agent tasks in their frontmatter. The wiki server fires them on schedule, runs them in headless one-shot agent instances on the pool, and records what they did so future interactive chats on the same page see the history.

> [!NOTE]
> The `agent.*` top-level frontmatter namespace is **reserved**. Generic frontmatter tools (`MergeFrontmatter`, `ReplaceFrontmatter`, `RemoveKeyAtPath`) reject writes touching it. All schedule and chat-context mutations go through `api_v1_AgentMetadataService_*`.
>
> Other reserved namespaces follow the same pattern documented in [[ADR-0009]]: `wiki.*` (wiki-managed metadata for checklists and future siblings — see [[ADR-0010]] and [[help-macro-checklist]]).

## Creating a schedule

Use the `api_v1_AgentMetadataService_UpsertSchedule` MCP tool:

```json
{
  "page": "my_project",
  "schedule": {
    "id": "friday_draft",
    "cron": "0 0 18 * * 5",
    "prompt": "Draft the weekend status update based on this week's notes.",
    "max_turns": 30,
    "enabled": true,
    "timezone": "America/New_York",
    "allowed_tools": ["Bash(mkdir:*)", "Bash(date:*)"]
  }
}
```

The wiki validates both the cron expression and (when set) the IANA timezone at write time and rejects bad input with `InvalidArgument`.

### Fields

| Field | Notes |
| ----- | ----- |
| `id` | Stable identifier, unique within the page. Required. |
| `cron` | 6-field expression `sec min hr dom mon dow` (5-field also accepted). |
| `prompt` | The user prompt the headless agent receives. |
| `max_turns` | Cancel the turn after this many agent message chunks. Default 20. |
| `enabled` | When `false`, the schedule is persisted but not registered with cron. |
| `timezone` | Optional IANA timezone name. Empty/unset means UTC. |
| `allowed_tools` | Optional per-schedule permission allowlist for tool calls that trigger `RequestPermission`. Empty/unset denies all permission requests. |

The wiki-managed status fields (`last_run`, `last_status`, `last_error_message`, `last_duration_seconds`) are silently stripped on write — only the wiki itself can mutate them.

### Cron examples

| Expression | Fires |
| ---------- | ----- |
| `*/10 * * * * *` | Every 10 seconds |
| `0 */15 * * * *` | Every 15 minutes |
| `0 0 9 * * 1` | 9:00 AM every Monday |
| `0 0 18 * * 5` | 6:00 PM every Friday |

### Timezones

Cron expressions are interpreted in the IANA timezone named by the schedule's `timezone` field. **If `timezone` is empty or unset, the cron expression is interpreted in `UTC`** — the default was chosen to remove timezone ambiguity from the contract; users who want local time set `timezone` explicitly.

Invalid IANA names are rejected at write time with `InvalidArgument`. The wiki prepends `CRON_TZ=<timezone>` to the cron expression when registering with `robfig/cron`, so a `timezone` change takes effect on the next page save (or pool restart).

## Status lifecycle

Each fire walks the schedule through these states:

```
UNSPECIFIED ──┐
              ├─→ RUNNING ─┬─→ OK ───────────┐
OK ───────────┤            ├─→ ERROR ─────────┤
ERROR ────────┤            ├─→ TIMEOUT ───────┼─→ RUNNING (next fire)
TIMEOUT ──────┤            ├─→ MAX_TURNS ─────┤
MAX_TURNS ────┤            ├─→ WARN ──────────┤
WARN ─────────┤            └─→ INTERRUPTED ───┘
INTERRUPTED ──┘
```

`RUNNING → RUNNING` is illegal — if a previous fire is still in flight, the next cron fire is **skipped** rather than dispatched. A stuck `RUNNING` (e.g. the pool process died before recording a terminal status) is reclaimed automatically: once the schedule has been in `RUNNING` longer than the reclaim threshold (twice the hard timeout, so 20 minutes by default), the next cron fire records `TIMEOUT` for the zombie run — closing its background-activity entry — and then dispatches a fresh turn as normal.

`WARN` is a terminal status for work that may have completed but did not produce the required audit record, usually because the scheduled agent finished without a background activity summary or the audit write failed.

`INTERRUPTED` is a terminal status for a turn that was in-flight when the wiki process shut down (e.g. a deploy or restart). It is **not** a genuine failure — the agent ran correctly up to the moment the process exited. `last_duration_seconds` reflects the actual observed run time. `last_error_message` is prefixed with `interrupted:`. On the next cron fire the schedule resumes normally. Hollow-run alerting should **not** treat `INTERRUPTED` as an error.

`TIMEOUT` vs `MAX_TURNS` — two distinct outcomes that both look like "the turn stopped early":

- **`TIMEOUT`** — the server-side hard timeout (default 10 min) elapsed before the pool reported a terminal status. The pool process may still be running; work often lands eventually. `last_duration_seconds` is capped at the hard timeout, not the real run time. Response: keep waiting — follow the workarounds in [[help-heartbeat]] and the SKILL notes.

- **`MAX_TURNS`** — the pool actively cancelled the turn because it hit the per-schedule `max_turns` budget. The agent is definitively stopped. `last_duration_seconds` reflects the actual observed run time. `last_error_message` contains the counted-unit total and duration. **The unit is streamed agent chunks, not conversational turns:** the pi ACP client does not populate `messageId` on `AgentMessageChunk`, so the `ToolCall` fallback stays active and every streamed text/thinking delta consumes one unit. Measured on the `ai_assistant` heartbeat: ~10.7 chunks per assistant message, so a budget of 750 is roughly 70 real assistant messages. Size budgets in chunks accordingly (see [#1493](https://github.com/brendanjerwin/simple_wiki/issues/1493)). Response: the run is dead; schedule a recovery run or raise the chunk budget.

## Background activity log

Every `RUNNING` transition appends an entry to `agent.chat_context.background_activity` — a 50-entry rolling log on the page. Interactive chat preambles include this log so users see what background agents have been doing.

> **ReadPage note:** `api_v1_PageManagementService_ReadPage` strips `agent.chat_context.background_activity` from its response by default to keep response sizes bounded (the log grows with every heartbeat and reflection cycle). Set `include_background_activity: true` in the request only when you need to inspect the raw log directly. Use `api_v1_AgentMetadataService_GetChatContext` to read the full log programmatically — it always returns all entries.

Scheduled agents are encouraged to call `api_v1_AgentMetadataService_AppendBackgroundActivitySummary` before they finish:

```json
{
  "page": "my_project",
  "schedule_id": "friday_draft",
  "summary": "Drafted weekend update covering 3 milestones and 2 blockers."
}
```

The summary attaches to the newest matching `RUNNING` entry in the log. If the scheduler has already transitioned the entry to a terminal status before the summary arrives (e.g. the 10-minute hard timeout fired mid-turn), the wiki falls back to the most recent entry for the same `schedule_id` whose timestamp is within the last 60 minutes — by construction the agent's own just-terminated entry — and attaches the summary there (or updates the summary if it already has one; **upsert semantics**). Calling `AppendBackgroundActivitySummary` a second time within the same run therefore replaces any early-receipt summary with the final close-out text. `NOT_FOUND` is returned when no entry for the `schedule_id` falls within the 60-minute recency window (before the schedule has fired, after the entry rolled out of the 50-entry ring, or when the most recent entry is too old). Entries older than 60 minutes are **never** overwritten, preventing a late close-out from corrupting historical records. When the turn reaches a terminal status (`OK`, `ERROR`, `TIMEOUT`, `MAX_TURNS`, or `WARN`), the wiki updates that same entry with the final status and completion timestamp. If the turn reports `OK` without a summary, the wiki records `WARN` instead so operators can see that the audit trail is incomplete; a late-attached summary does **not** rewrite a terminal status — `WARN` is left as recorded because it is also emitted for background-task drain timeouts and the entry does not record which cause applied.

### Systemd / one-shot tasks

Tasks that run **outside** a wiki-native schedule (e.g. systemd one-shot units) have no cron entry to seed a `RUNNING` record. Use the `systemd:` prefix on the `schedule_id` to bypass the existing-entry lookup and create a new activity entry directly:

```json
{
  "page": "my_project",
  "schedule_id": "systemd:my-task-light-monitor",
  "summary": "Processed 5 light readings; all within threshold."
}
```

When `schedule_id` starts with `systemd:`, the wiki creates a new `OK` entry with the summary attached in a single call — no prior `RUNNING` transition is required. The entry is appended to the same 50-entry ring buffer as wiki-native schedule entries and appears in the background activity log seen by interactive chat. The `schedule_id` value is stored verbatim (including the `systemd:` prefix) so it is distinguishable from wiki-native schedule entries in the log.

The response includes the updated entry so callers can verify the audit write landed:

```json
{
  "background_activity": {
    "schedule_id": "friday_draft",
    "status": "SCHEDULE_STATUS_RUNNING",
    "summary": "Drafted weekend update covering 3 milestones and 2 blockers."
  }
}
```

If the initial `RUNNING` entry could not be written, the terminal transition appends a new terminal entry rather than rewriting older history. Audit write failures are logged by the server.

## Listing & deleting schedules

```
api_v1_AgentMetadataService_ListSchedules     {"page":"my_project"}
api_v1_AgentMetadataService_DeleteSchedule    {"page":"my_project","schedule_id":"friday_draft"}
```

Delete is idempotent — removing an unknown id returns success. Deleting the entire page also unregisters all of its scheduled agents from cron.

## Post-deploy verification

After a scheduler migration or schedule-specific fix deploys, verify the schedule fired after the deployment instead of relying on the issue being closed. Use the deployment completion timestamp as `--since`:

```bash
wiki-cli verify-schedule-fired \
  --page my_project \
  --schedule friday_draft \
  --since 2026-06-11T14:00:00Z
```

The command reads `AgentMetadataService/ListSchedules` and fails when the schedule is missing, has never run, last ran before `--since`, is still `RUNNING`, or ended in `ERROR`/`TIMEOUT`. `OK` and `WARN` pass because both prove the cron fired after the deploy; investigate `WARN` separately if the audit summary is required for the migration. `MAX_TURNS` fails the check — the agent stopped without completing its task and needs a recovery run. `INTERRUPTED` also fails the check — the turn was cut short by a process restart; re-run or wait for the next scheduled fire.

## Operational notes

- Concurrency is shared across all schedules: by default 2 turns can run simultaneously across the whole wiki (`--agent-schedule-concurrency`). Backlog capacity is 256 (`--agent-schedule-queue-capacity`).
- Wall-clock hard timeout defaults to 10m and is configurable with `--agent-turn-hard-timeout`; when it elapses the wiki records `SCHEDULE_STATUS_TIMEOUT` for that run. If the pool later reports that the run was cancelled by `max_turns`, the wiki overrides the provisional `TIMEOUT` with `SCHEDULE_STATUS_MAX_TURNS` and the actual duration (within a 4× hard-timeout window). To give a specific schedule a longer (or shorter) budget, set `timeout_seconds` on the schedule via `UpsertSchedule`; `0` inherits the server default. The server enforces a ceiling (`--agent-turn-max-timeout`, default 60m) so long-timeout schedules cannot block the reclaim window indefinitely.
- Zombie reclaim threshold is twice the hard timeout (20m by default). A schedule stuck in `RUNNING` longer than this is automatically reclaimed on the next cron fire: the wiki records `TIMEOUT` for the zombie run and dispatches a fresh one.
- The pool spawns a new short-lived ACP agent per fire, in a unique systemd unit. Per-turn journal logs are available there.
- If the pool is not running when a cron fires, dispatch is retried with exponential backoff (1 s, 2 s, 4 s, then every 5 s) for up to 90 seconds — the same `request_id` is reused on every attempt, so a subscriber that connects mid-retry cannot create a duplicate turn. Only if no subscriber connects within that window does the schedule transition to `ERROR` with a "dispatch failed" message. Any other dispatch failure (for example a turn already in flight) is recorded immediately without retrying. Restart the pool and the next fire will proceed.

# ADR 0019: Multi-Vector Semantic Search Index and `SemanticSearch` RPC

## Status

Accepted

## Context

`simple_wiki` already provides keyword/tag full-text search (`SearchContent` via Bleve) and exact-match structured metadata queries (`ListPagesByFrontmatter` via the frontmatter index). Both require callers to guess exact keywords, identifiers, or frontmatter values.

As the wiki becomes the bidirectional long-term memory store for AI agents (writing memories through the wiki's existing page CRUD APIs and recalling them on every turn via MCP/gRPC), keyword-only search misses paraphrases, synonyms, and concept-level facts buried inside longer notes.

Key constraints shaping the architecture:

1. **Markdown files on disk remain the sole source of truth:** Any vector store is strictly a derived, rebuildable index (consistent with [ADR 0006](0006-parallel-indexing-architecture.md)).
2. **OmniRoute-only embedding path:** All embedding requests must flow exclusively through OmniRoute via a configured model alias (`SIMPLE_WIKI_EMBED_MODEL`). `simple_wiki` must never call Jina or any other embedding provider directly, so operators can swap or route models (e.g., local in-cluster multi-vector embeddings vs. hosted models) without redeploying wiki code.
3. **Live fail-closed authorization:** Vector chunks carry provenance (`page_id`) back to their source page, and `SemanticSearch` must evaluate the page's live `wiki.authorization` rules (`allow_agent_access`, `owners`) at query time, failing closed on missing or unreadable pages so neither chunk text nor page existence leaks.
4. **Deployment topology & public repository hygiene:** `simple_wiki` runs on its own Linux host under systemd, outside the Kubernetes cluster, and reaches Qdrant over the cluster's local-network (LAN) ingress (neither in-cluster DNS nor Tailscale/tailnet). Because this repository is public, operational endpoints, API keys, model aliases, and Qdrant addresses must never be hardcoded or committed; they follow the established `SIMPLE_WIKI_*` environment-variable and `envsubst` systemd deployment pattern.

## Decision

### 1. Third Index Operator in `IndexCoordinator`

Add `index/semantic.Index` implementing `index.IndexOperator` (`AddPageToIndex` / `RemovePageFromIndex`) as an optional third operator attached to `IndexCoordinator` via `SetSemanticIndex`:

- **Dedicated single-worker queue (`SemanticIndex`):** Pre-registered with concurrency `1` and capacity `2048` so slow embedding or Qdrant calls never block `FrontmatterIndex` or `BleveIndex` workers.
- **Full save fan-out coverage:** Every page mutation path (`ModifyFrontMatterAndMarkdown`, `ModifyMarkdown`, `WriteFrontMatter`, `WriteMarkdown`, `UpdatePageContent`, `DeletePageBy`, `RestorePage`, and `PageHistoryService.RestorePageVersion` via `WithPageRestoredIndexer`) fans out into `IndexCoordinator.EnqueueIndexJob`, keeping semantic memory current on both human and agent writes.
- **Hardened lifecycle ordering:** `DeletePageBy` enqueues `index.Remove` only after `SoftDeletePageBy` succeeds (or returns `os.IsNotExist`), and `pkg/jobs.JobQueueCoordinator` releases its mutex around `dispatcher.Dispatch` to prevent AB-BA deadlocks under queue saturation.
- **Startup reconciliation without blind re-embedding:** `BulkEnqueuePagesWithCompletion` continues to rebuild only local in-memory Bleve and Frontmatter indexes. Once frontmatter indexing completes (`Site.OnFrontmatterReady`), a background goroutine runs `PlanBackfill`, comparing each page's content hash and schema version against Qdrant metadata (`with_vector: false`), deleting orphaned points, and enqueuing only missing/stale pages via `IndexCoordinator.EnqueueSemanticBackfill`, setting `index_ready = true` on completion.
- **Opt-out for machine-churn pages:** Pages with `wiki.semantic.opt_out = true` (including `observability_metrics`, which rewrites every 60 seconds) are skipped and purged from Qdrant if previously indexed.

### 2. Section-Aware Markdown Chunking and Page-Local Template Execution

- **Shared heading parser (`pkg/markdown`):** Extracted fenced-code-block-aware ATX heading, collapsible `##^`, and Goldmark slug logic from `internal/grpc/api/v1/page_outline.go` so `SemanticSearch` `heading_slug` values match `ReadPageOutline` anchors byte-for-byte.
- **Page-local template expansion (`templating.ExecuteIndexTemplate`):** Renders page-local macros (`Checklist`, `Survey`, `.Title`, `.Description`, `.Map.*`) into clean text/markdown before chunking while stubbing cross-page aggregators (`Blog`, `ShowInventoryContentsOf`, `FindBy*`) and UI embeds so indexing never reads other pages or embeds raw HTML widgets.
- **Chunking & provenance:** Strips inline Page App fences, unwraps literal HTML outside fenced code blocks, splits on headings with UTF-8 rune-safe overlap splitting for oversized sections, prepends a contextual embedding header (`Title`, `Section`, `Tags`), computes a SHA-256 content hash for skip-if-unchanged short-circuiting, and assigns deterministic content-addressed UUIDv5 point IDs (`schema_version`, `page_id`, `heading_path`, chunk hash, duplicate index).

### 3. OmniRoute Client & Qdrant Derived Vector Store

- **OmniRoute client (`index/semantic/omniroute.go`):** Supports both multi-vector (`/v1/multimodal-embeddings`, ColBERT/MaxSim late interaction) and dense (`/v1/embeddings`, cosine) modes controlled by `SIMPLE_WIKI_EMBED_MODE`. Query embeddings fail fast (zero retries, 2s timeout) so callers can fall back to `SearchContent`; indexing embeddings retry transient errors with exponential backoff and jitter. Propagates W3C `traceparent` headers.
- **Qdrant store (`index/semantic/qdrant_store.go`):** Connects lazily over gRPC via `github.com/qdrant/go-client` (with `MaxCallSendMsgSize = 16 MB`, `MaxCallRecvMsgSize = 16 MB`, ~2 MB upsert sub-batching, exponential-backoff retries with full jitter, and `SkipCompatibilityCheck = true`). In multi-vector mode, collections use a **two-stage indexed layout**: `"tokens"` stores the per-token MaxSim matrix with HNSW disabled (`m = 0`, `payload_m = 0`) so Qdrant never spends hours building doc-to-doc MaxSim graphs, while `"tokens_mean"` stores the L2-normalized mean-pooled dense vector (computed locally in Go with zero extra OmniRoute calls) indexed by fast dense HNSW. `QueryGroups` runs a single Qdrant RPC with a Stage-1 `"tokens_mean"` dense prefetch (`limit = clamp(group_limit * group_size * 5, 150, 500)`) feeding Stage-2 exact MaxSim rescoring on `"tokens"`. Collections are created with explicit optimizer defaults (`default_segment_number = 2`, `indexing_threshold = 20000` KB for multivector / `1000` KB for dense) and `page_id` keyword + `chunk_ordinal` integer payload indexes. True mode or dimension mismatches fail loudly with `ErrSchemaMismatch` rather than silently dropping data; legacy single-vector-field v1 multivector collections lacking `"tokens_mean"` are upgraded automatically on startup via a count-verified, zero-reembed staging copy (`<name>_v2`) and Qdrant alias swap (`<name> -> <name>_v2`).

### 4. `SemanticSearch` RPC, Live Authorization, and `/mcp` Parity

- **`SearchService.SemanticSearch`:** Flat proto3 schema (Anthropic MCP-compatible — no `oneof`) returning ranked chunks with `identifier`, live `title`, `heading_path`, `heading_slug`, `chunk_text`, `chunk_ordinal`, `chunk_count`, `score`, requested `frontmatter`, `inventory_context`, `index_ready`, and timing telemetry (`embed_duration_ms`, `search_duration_ms`).
- **Fail-closed live authorization (`callerCanReadStrict`):** Checks `wikipage.Authorize(identity, fm)` against live disk frontmatter on every unique candidate page, failing closed on `os.IsNotExist` and read errors, with bounded overfetch and at most one refill query excluding already-checked pages.
- **HTTP `/mcp` agent header & trace parity:** `tailscale.IdentityHTTPMiddlewareWithMetrics` honors `X-Wiki-Is-Agent: true` (matching `ConnectIdentityInterceptor`) and extracts incoming W3C `traceparent` context; global W3C `TraceContext` + `Baggage` propagators are registered during OTel initialization.

### 5. Environment-Driven Configuration (`SIMPLE_WIKI_*`)

Follows the existing Google Tasks and trusted-proxy deployment pattern:

- Feature flag & required vars when enabled: `SIMPLE_WIKI_SEMANTIC_SEARCH_ENABLED`, `SIMPLE_WIKI_OMNIROUTE_BASE_URL`, `SIMPLE_WIKI_OMNIROUTE_API_KEY`, `SIMPLE_WIKI_EMBED_MODEL`, `SIMPLE_WIKI_QDRANT_ADDR`. When disabled or any required var is absent, semantic search stays off gracefully with zero network calls and `SemanticSearch` returns `FailedPrecondition`.
- Optional deployment/tuning vars: `SIMPLE_WIKI_QDRANT_API_KEY`, `SIMPLE_WIKI_QDRANT_USE_TLS`, `SIMPLE_WIKI_QDRANT_COLLECTION`, `SIMPLE_WIKI_EMBED_MODE`, `SIMPLE_WIKI_EMBED_SCORE_THRESHOLD`, `SIMPLE_WIKI_EMBED_CHUNK_TARGET_CHARS`, `SIMPLE_WIKI_EMBED_CHUNK_OVERLAP_CHARS`.
- `deployment/simple_wiki.service` contains only `Environment=NAME=${NAME}` placeholders; `deployment/render-service.sh` interpolates them from GitHub repo Secrets for both deployment workflows (`release.yml` on `release: created` and `deploy.yml` on `workflow_dispatch`) and fails on any leftover placeholder, `deployment/verify-deployment-package.sh` re-checks the uploaded package, and `deployment/deploy.sh` installs the unit at `chmod 600` only after that pre-flight passes.

## Consequences

### Positive

- Agents gain concept- and paraphrase-level memory recall over wiki pages without losing exact provenance or leaking restricted pages.
- Memory writes automatically stay indexed via the existing page CRUD APIs and `IndexCoordinator` fan-out.
- Routing exclusively through OmniRoute allows switching between local in-cluster models (e.g., `mLateOn`) and other embedding backends — and running local threshold bake-offs — purely through configuration.
- Zero operational secrets or LAN endpoints appear in the public repository; deployments without semantic secrets continue operating identically with semantic search off.

### Trade-offs & Operational Notes

- **LAN ingress provisioning:** Because `simple_wiki` runs on its own systemd host outside Kubernetes, `SIMPLE_WIKI_QDRANT_ADDR` must point to the cluster's LAN gRPC ingress (`host:port`, with `SIMPLE_WIKI_QDRANT_USE_TLS=true` if TLS-terminated), not in-cluster DNS or tailnet addresses.
- **Schema migrations:** Changing embedding mode or vector dimensionality requires pointing `SIMPLE_WIKI_QDRANT_COLLECTION` at a new collection name (or recreating the collection); `QdrantStore` intentionally refuses to auto-drop a mismatched collection. Legacy v1 multi-vector collections matching `(multivector, dim, MaxSim)` without `"tokens_mean"` are migrated automatically without re-embedding via a count-verified `<name>_v2` staging collection and Qdrant alias swap.
- **Eventual consistency during backfill:** Immediately after first enablement or model change, `SemanticSearch` remains available for already-indexed pages with `index_ready = false` until the single-worker backfill completes.

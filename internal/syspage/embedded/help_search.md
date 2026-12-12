+++
identifier = "help_search"

[wiki]
system = true
+++

#help #search

# Search

The wiki's search box (and the `api_v1_SearchService_SearchContent` MCP tool) accepts plain text **and** a small `#tag` query syntax. Tags are first-class citizens — they have their own indexed field, dedicated grammar, and contribute to ranking on plain-text queries too.

## Plain-Text Search

Type whatever you're looking for. The wiki searches page titles, rendered content, and other indexed frontmatter fields. Results come back ranked by Bleve's default scoring with title boosts.

## Identifier Search

Page **identifiers** (e.g. `daily_log_2026_10_04`) are indexed as a keyword field — no tokenization — so identifier lookups match directly:

| Query | Means |
|-------|-------|
| `daily_log_2026_10_04` | The page whose identifier is exactly that, ranked first. |
| `daily_log_2026` | Every page whose identifier starts with that prefix, boosted over plain-text matches. |

Draft detection and other identifier-based callers rely on this: searching by identifier (or its prefix) finds the page even when the text never mentions it.

## `#tag` Queries

Tokens that start with `#` are interpreted as **tag filters**. They never match free-text — they look up the page-level tag index directly.

| Query | Means |
|-------|-------|
| `#groceries` | Pages tagged `#groceries`. |
| `#groceries milk` | Pages tagged `#groceries` that also match the text `milk`. |
| `#groceries #urgent` | Pages tagged with **both** `#groceries` AND `#urgent`. |
| `groceries` (no `#`) | Plain full-text search. Pages tagged `#groceries` get a ranking boost (see below). |

Multiple `#tag` tokens combine with **AND** — every tag must be present. Mix freely with non-tag terms.

## Tag Boost on Plain Queries

When you search for plain text and one of your terms happens to match an indexed tag value, pages with that tag get bumped up the result list. This means a query like `home lab setup` ranks pages tagged `#home-lab` above pages that merely mention "home lab" in prose.

The boost is a `should`-clause against the tag field — not a hard filter. If no tagged page matches, you still get text-only results.

## Tag Click-Through

Anywhere a `#tag` is rendered as a pill (in page bodies, search results, checklist items), clicking the pill pops a small bubble anchored to the pill listing pages tagged that way — a quick peek, not a full search. Click the pill again, click outside, or press Escape to dismiss.

To run an explicit `#tag` search and see the full results view, type `#tag` into the search bar in the top menu. Press `Ctrl+K` (or `Cmd+K` on macOS) to focus it without leaving the keyboard. The `#tag` query is the canonical view of "everything tagged X" — there's no separate "tag index" page.

## Semantic Search (Concept & Paraphrase Recall)

When enabled by the operator, `SearchService.SemanticSearch` (`api_v1_SearchService_SemanticSearch` over MCP) searches wiki content by **meaning and paraphrase** rather than exact keywords. It is designed for agent memory recall and natural-language discovery where the exact page title or wording is unknown.

| Tool | Use when |
| --- | --- |
| `SearchContent` | You know specific keywords, page identifiers, or `#tag` filters. |
| `ListPagesByFrontmatter` | You want exact-match queries on structured frontmatter fields with sorting. |
| `SemanticSearch` | You want concept- or paraphrase-level recall across section-aware page chunks. |

### How Semantic Search Works

- **Section-aware chunks with provenance:** Pages are split along Markdown headings so each returned hit includes `identifier`, live `title`, `heading_path`, `heading_slug` (matching `ReadPageOutline`), `chunk_text`, `chunk_ordinal`, `chunk_count`, and `score`.
- **Live authorization filtering:** Every hit is checked live against the page's current `wiki.authorization` rules (`allow_agent_access`, `owners`, etc.) before returning. Restricted or deleted pages are omitted without leaking existence.
- **Filtering & tuning:** Requests support `limit`, `max_chunks_per_page`, optional `min_score`, `frontmatter_key_include_filters`, `frontmatter_key_exclude_filters`, `frontmatter_keys_to_return`, and `exclude_system_pages`.
- **Opting a page out:** Set `wiki.semantic.opt_out = true` in a page's frontmatter to exclude high-churn or machine-generated pages from semantic indexing.
- **Readiness and graceful fallback:** `index_ready` reports whether the startup reconciliation backfill has finished. If semantic search is disabled (`FailedPrecondition`) or an upstream embedding/vector service is unreachable (`Unavailable`, `DeadlineExceeded`, `ResourceExhausted`), fall back to `SearchContent`.

## See Also

- [[help-hashtags]] — full grammar, normalization, and authoring rules for tags.
- [[help-macro-checklist]] — checklist items use the same tag grammar inside item text.

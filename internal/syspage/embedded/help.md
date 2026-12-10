+++
identifier = "help"

[wiki]
system = true
+++

#help

# Editing

Click the `Edit` button to edit. The pages are in [Markdown](https://www.markdownguide.org/). Your changes are saved automatically.

## Links

Use normal Markdown links like `[Open route](https://maps.app.goo.gl/wo54t5YMTyhz6rqH7)`. Fully qualified external links open in a new browser tab with `noopener noreferrer` protections and are automatically decorated with a ↗ indicator so you can tell at a glance which links leave the wiki. Internal wiki links like `[[help-search]]`, relative links, and anchors also open in a new tab, but have no ↗ indicator (the indicator is reserved for links that leave the wiki).

## Frontmatter

If you see something like this at the top of the document:

```
+++
identifier = "Help"
+++
```

Just leave it. That is called "frontmatter" and it is special information for the computers to read.

## Saving

Your content is saved automagically. You'll see `Edit` turn into `saved` or `error`. If it says `error` then something is wrong and your content didn't save.

> [!TIP]
> If you messed with the frontmatter, it might have caused an error. Try putting it back.

## Files and Images

You can drag and drop files and images right into the page. You'll see a special block of text like this: `![Web+capture_13-7-2021_0429_www.pinclipart.com.jpeg](/uploads/sha256-CU7VONBJPNC6XSXU2I3QT2WDP2ASRMHSEKJZPQEV4DI2ML6IXJBA====?filename=Web+capture_13-7-2021_0429_www.pinclipart.com.jpeg)` and you can put it wherever you want in your document.

## Tags

Add `#tag` anywhere in a page body to organize content across pages. Clicking a tag opens the search popup with that tag pre-filled.

> [!TIP]
> If you want a literal `#` (e.g. mentioning `#5` or `#1234`), put a backslash in front of it: `\#5`. The wiki shows the `#` as plain text and skips the tag extraction. Same trick works inside checklist items.

See [[help-hashtags]] and [[help-search]] for the full grammar.

## Advanced Features

- [[help-alerts]] — Styled callout boxes (note, tip, warning, caution)
- [[help-browser-extension]] — Simple Wiki Companion extension for Chrome (MV3) and Firefox (unsigned)
- [[help-caldav]] — Bidirectional checklist sync with native task apps (Apple Reminders, DAVx5)
- [[help-chat]] — AI assistant chat panel with live tool-use and plan progress
- [[help_agent_inventory]] — The available-agents inventory and per-page "who am I talking to" binding
- [[help-connectors]] — Checklist connectors: Google Keep, Google Tasks, and CalDAV bridges
- [[help-file-storage]] — Upload, query, and delete attached files
- [[help-frontmatter]] — Structured page metadata and the `Frontmatter` MCP tools
- [[help-google-keep]] — Per-user Google Keep bridge (unofficial — read trust model)
- [[help-hashtags]] — Page-level hashtag tagging
- [[help-handling-large-pages]] — Strategies for trimming, splitting, and navigating large pages
- [[help-inventory-management]] — Track physical inventory items and containers
- [[help-macro-blog]] — Blog macro for publishing articles
- [[help-macro-checklist]] — Checklist macro for interactive task lists
- [[help-macro-map]] — First-class wiki maps backed by MapService
- [[help-macro-survey]] — Survey macro for collecting per-user responses
- [[help-page-apps]] — Agent-authored OpenUI Lang page apps, composed above page content, with persistent state
- [[help-mcp]] — MCP tool surface catalog: services, transports, and what is not exposed
- [[help-page-history]] — Version history for every page: list, read, restore, diff, and search past versions
- [[help-page-import]] — Bulk-import wiki pages from CSV
- [[help-profile]] — Per-user profile pages auto-resolved at `/profile`
- [[help-profile-features]] — Catalog of profile-page widgets and macros, with copy-paste snippets to upgrade existing profiles
- [[help-scheduled-agents]] — Cron-driven background AI agent tasks per page
- [[help-search]] — Search syntax including `#tag` queries
- [[help-system-info]] — Runtime info, build version, and background-job queue status
- [[help-system-pages]] — Pages that ship with the wiki binary
- [[help-templating]] — Template language reference (macros, variables, conditionals)

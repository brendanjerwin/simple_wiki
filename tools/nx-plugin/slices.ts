/**
 * Single source of truth for feature-sliced E2E suites, isolated server ports,
 * and file-to-suite ownership rules.
 *
 * Used by BOTH:
 * 1. The Nx plugin (`tools/nx-plugin/index.ts`) to register cached, parallelizable
 *    E2E targets with precise Nx `inputs`.
 * 2. The affected planner (`tools/nx-plugin/affected-planner.ts`) to compute the
 *    exact minimal set of E2E suites, frontend tests, and Go packages for any
 *    git diff (including cold-cache CI runs).
 *
 * Safety invariant: every `.spec.ts` file under `e2e/tests/` MUST appear in
 * exactly one slice (enforced by `tools/nx-plugin/slices.test.ts`), and any
 * unrecognized runtime file conservatively falls back to ALL E2E suites.
 */

export interface E2ESlice {
  readonly name: string;
  readonly port: number;
  readonly dataDir: string;
  readonly specs: readonly string[];
  readonly frontendPatterns: readonly string[];
  readonly goPatterns: readonly string[];
  readonly e2eHelperPatterns: readonly string[];
}

export const E2E_SLICES: readonly E2ESlice[] = [
  {
    name: 'e2e-page-app-core',
    port: 8101,
    dataDir: 'test-data-e2e-page-app-core',
    specs: [
      'page-app-bare-mode.spec.ts',
      'page-app-clear.spec.ts',
      'page-app-frontmatter-live-sync.spec.ts',
      'page-app-inline-fences.spec.ts',
      'page-app-lang-toassistant.spec.ts',
      'page-app-placement-guard.spec.ts',
      'page-app-render-lang.spec.ts',
      'page-app-state-persistence.spec.ts',
      'page-app-validation-funnel.spec.ts',
    ],
    frontendPatterns: [
      'static/js/openui-lang/**',
      'static/js/web-components/wiki-page-app-host.ts',
      'static/js/web-components/page-data-watch-bus.ts',
      'static/js/web-components/wiki-pwa-install.ts',
      'static/js/web-components/pwa-*.ts',
      'static/js/web-components/page-chat-panel.ts',
      'static/js/web-components/page-auto-refresh.ts',
      'static/templates/bare.tmpl',
    ],
    goPatterns: [
      'internal/grpc/api/v1/page_app.go',
      'internal/grpc/api/v1/frontmatter_patch.go',
    ],
    e2eHelperPatterns: [
      'e2e/tests/page-app-helpers.ts',
    ],
  },
  {
    name: 'e2e-page-app-components-a',
    port: 8102,
    dataDir: 'test-data-e2e-page-app-components-a',
    specs: [
      'page-app-components-action-bar.spec.ts',
      'page-app-components-avatar-skeleton-list.spec.ts',
      'page-app-components-badge-icon-css.spec.ts',
      'page-app-components-card-image.spec.ts',
      'page-app-components-checkbox-radio.spec.ts',
      'page-app-components-core7.spec.ts',
      'page-app-components-dialog-toast.spec.ts',
      'page-app-components-drawer.spec.ts',
      'page-app-components-flex-stack.spec.ts',
      'page-app-components-image.spec.ts',
    ],
    frontendPatterns: [
      'static/js/openui-lang/**',
      'static/js/web-components/wiki-page-app-host.ts',
      'static/js/web-components/page-data-watch-bus.ts',
    ],
    goPatterns: [
      'internal/grpc/api/v1/page_app.go',
    ],
    e2eHelperPatterns: [
      'e2e/tests/page-app-helpers.ts',
    ],
  },
  {
    name: 'e2e-page-app-components-b',
    port: 8103,
    dataDir: 'test-data-e2e-page-app-components-b',
    specs: [
      'page-app-components-list.spec.ts',
      'page-app-components-micbutton.spec.ts',
      'page-app-components-number-text-date.spec.ts',
      'page-app-components-skeleton.spec.ts',
      'page-app-components-slider.spec.ts',
      'page-app-components-switch-select.spec.ts',
      'page-app-components-tabs-accordion.spec.ts',
      'page-app-components-tooltip.spec.ts',
    ],
    frontendPatterns: [
      'static/js/openui-lang/**',
      'static/js/web-components/wiki-page-app-host.ts',
      'static/js/web-components/page-data-watch-bus.ts',
    ],
    goPatterns: [
      'internal/grpc/api/v1/page_app.go',
    ],
    e2eHelperPatterns: [
      'e2e/tests/page-app-helpers.ts',
    ],
  },
  {
    name: 'e2e-chat',
    port: 8104,
    dataDir: 'test-data-e2e-chat',
    specs: [
      'chat-attachments.spec.ts',
      'chat-pool-permissions.spec.ts',
      'fab-chat-a11y.spec.ts',
      'page-chat-panel-scroll.spec.ts',
      'page-chat-panel.spec.ts',
    ],
    frontendPatterns: [
      'static/js/web-components/page-chat-panel.ts',
      'static/js/web-components/chat-*.ts',
      'static/js/web-components/agent-*.ts',
      'static/js/services/chat-*.ts',
    ],
    goPatterns: [
      'internal/agui/**',
      'pkg/agui/**',
      'pkg/chatbuffer/**',
      'pkg/chatattachment/**',
      'internal/grpc/api/v1/chat.go',
      'internal/grpc/api/v1/agent_*.go',
      'internal/grpc/api/v1/scheduled_turn.go',
      'internal/grpc/api/v1/file_storage.go',
      'server/handlers_chat_attachment.go',
      'server/agent_*.go',
      'server/chat_*.go',
      'server/scheduled_turn_*.go',
      'server/schedule_state_machine.go',
    ],
    e2eHelperPatterns: [],
  },
  {
    name: 'e2e-checklist',
    port: 8105,
    dataDir: 'test-data-e2e-checklist',
    specs: [
      'checklist-a11y.spec.ts',
      'checklist-polling.spec.ts',
      'checklist.spec.ts',
    ],
    frontendPatterns: [
      'static/js/web-components/wiki-checklist*.ts',
      'static/js/web-components/checklist-*.ts',
      'static/js/web-components/connector-*.ts',
      'static/js/web-components/keep-connect.ts',
      'static/js/web-components/google-tasks-connect.ts',
      'static/js/web-components/profile-paused-banner.ts',
      'static/js/utils/tag-parser.ts',
    ],
    goPatterns: [
      'server/checklistmutator/**',
      'internal/grpc/api/v1/checklist.go',
      'internal/grpc/api/v1/connector_service.go',
      'internal/hashtags/**',
      'server/oauth_*.go',
      'server/profile_handler.go',
    ],
    e2eHelperPatterns: [],
  },
  {
    name: 'e2e-map',
    port: 8106,
    dataDir: 'test-data-e2e-map',
    specs: [
      'gps-tracks.spec.ts',
      'map-a11y.spec.ts',
      'map.spec.ts',
      'mcp-map.spec.ts',
    ],
    frontendPatterns: [
      'static/js/web-components/wiki-map.ts',
      'static/js/web-components/leaflet-accessor.ts',
      'static/js/web-components/chat-markdown-renderer.ts',
    ],
    goPatterns: [
      'server/mapmutator/**',
      'internal/trackgeom/**',
      'internal/grpc/api/v1/map.go',
      'internal/grpc/api/v1/file_storage.go',
      'internal/mcp/**',
      'pkg/mcpdocs/**',
    ],
    e2eHelperPatterns: [
      'e2e/tests/helpers/map-page.ts',
    ],
  },
  {
    name: 'e2e-table',
    port: 8107,
    dataDir: 'test-data-e2e-table',
    specs: [
      'table-filter-sort.spec.ts',
      'wiki-table-a11y.spec.ts',
      'wiki-table-keyboard-sort-a11y.spec.ts',
    ],
    frontendPatterns: [
      'static/js/web-components/wiki-table.ts',
      'static/js/web-components/table-*.ts',
      'static/js/web-components/column-type-detector.ts',
    ],
    goPatterns: [
      'utils/goldmarkrenderer/**',
    ],
    e2eHelperPatterns: [],
  },
  {
    name: 'e2e-survey',
    port: 8108,
    dataDir: 'test-data-e2e-survey',
    specs: [
      'survey-persistence.spec.ts',
      'wiki-survey-a11y.spec.ts',
      'wiki-survey.spec.ts',
    ],
    frontendPatterns: [
      'static/js/web-components/wiki-survey*.ts',
      'static/js/web-components/survey-*.ts',
    ],
    goPatterns: [
      'server/surveymutator/**',
      'internal/grpc/api/v1/survey.go',
    ],
    e2eHelperPatterns: [],
  },
  {
    name: 'e2e-inventory',
    port: 8109,
    dataDir: 'test-data-e2e-inventory',
    specs: [
      'inventory-dialog-accessibility.spec.ts',
      'inventory-management.spec.ts',
    ],
    frontendPatterns: [
      'static/js/web-components/inventory-*.ts',
      'static/js/web-components/qr-scanner.ts',
      'static/js/web-components/print-label.ts',
      'static/js/web-components/automagic-identifier-input.ts',
      'static/js/web-components/title-input.ts',
    ],
    goPatterns: [
      'inventory/**',
      'labels/**',
      'internal/grpc/api/v1/inventory.go',
      'internal/grpc/api/v1/agent_inventory.go',
      'server/inventory*.go',
      'server/page_inventory_*.go',
    ],
    e2eHelperPatterns: [],
  },
  {
    name: 'e2e-blog',
    port: 8110,
    dataDir: 'test-data-e2e-blog',
    specs: [
      'blog-features.spec.ts',
      'blog-new-post-dialog-accessibility.spec.ts',
    ],
    frontendPatterns: [
      'static/js/web-components/wiki-blog.ts',
      'static/js/web-components/blog-*.ts',
      'static/js/web-components/page-creator.ts',
      'static/js/web-components/title-input.ts',
      'static/js/web-components/system-templates.ts',
    ],
    goPatterns: [
      'templating/**',
    ],
    e2eHelperPatterns: [],
  },
  {
    name: 'e2e-frontmatter',
    port: 8111,
    dataDir: 'test-data-e2e-frontmatter',
    specs: [
      'frontmatter-dialog-accessibility.spec.ts',
      'frontmatter-editing.spec.ts',
    ],
    frontendPatterns: [
      'static/js/web-components/frontmatter-*.ts',
    ],
    goPatterns: [
      'internal/grpc/api/v1/frontmatter.go',
      'index/frontmatter/**',
    ],
    e2eHelperPatterns: [
      'e2e/tests/helpers/frontmatter.ts',
    ],
  },
  {
    name: 'e2e-collapsible',
    port: 8112,
    dataDir: 'test-data-e2e-collapsible',
    specs: [
      'collapsible-heading-a11y.spec.ts',
      'collapsible-headings.spec.ts',
    ],
    frontendPatterns: [
      'static/js/web-components/collapsible-heading.ts',
    ],
    goPatterns: [
      'utils/goldmarkrenderer/**',
    ],
    e2eHelperPatterns: [],
  },
  {
    name: 'e2e-confirmation',
    port: 8113,
    dataDir: 'test-data-e2e-confirmation',
    specs: [
      'confirmation-dialog-accessibility.spec.ts',
      'confirmation-dialog.spec.ts',
      'confirmation-interlock-button.spec.ts',
    ],
    frontendPatterns: [
      'static/js/web-components/confirmation-*.ts',
      'static/js/web-components/page-deletion-service.ts',
    ],
    goPatterns: [],
    e2eHelperPatterns: [],
  },
  {
    name: 'e2e-editor',
    port: 8114,
    dataDir: 'test-data-e2e-editor',
    specs: [
      'editor-toolbar-and-upload.spec.ts',
      'insert-new-page-dialog.spec.ts',
      'page-import-csv.spec.ts',
      'update-page-content.spec.ts',
      'wiki-image.spec.ts',
    ],
    frontendPatterns: [
      'static/js/web-components/wiki-editor.ts',
      'static/js/web-components/editor-*.ts',
      'static/js/web-components/file-drop-zone.ts',
      'static/js/web-components/wiki-image.ts',
      'static/js/web-components/insert-new-page-dialog.ts',
      'static/js/web-components/page-import-*.ts',
      'static/js/web-components/page-creator.ts',
      'static/js/web-components/automagic-identifier-input.ts',
      'static/js/web-components/title-input.ts',
      'static/js/web-components/system-templates.ts',
      'static/js/services/editor-*.ts',
      'static/js/services/text-formatting-service.ts',
      'static/js/services/page-content-reconstructor.ts',
      'static/js/page-import/**',
      'static/js/utils/wiki-url-parser.ts',
    ],
    goPatterns: [
      'filestore/**',
      'pageimport/**',
      'internal/grpc/api/v1/file_storage.go',
      'internal/grpc/api/v1/page_import.go',
      'server/page_import_*.go',
    ],
    e2eHelperPatterns: [],
  },
  {
    name: 'e2e-core-a',
    port: 8115,
    dataDir: 'test-data-e2e-core-a',
    specs: [
      'alerts.spec.ts',
      'critical-paths.spec.ts',
      'dark-mode.spec.ts',
      'external-links.spec.ts',
      'menu-functionality.spec.ts',
      'nutrition-label.spec.ts',
      'page-auto-refresh.spec.ts',
      'page-deletion.spec.ts',
      'page-erase-menu.spec.ts',
    ],
    frontendPatterns: [
      'static/js/web-components/menu-popover.ts',
      'static/js/web-components/page-auto-refresh.ts',
      'static/js/web-components/page-deletion-service.ts',
      'static/js/web-components/wiki-editor.ts',
      'static/js/web-components/wiki-search*.ts',
      'static/js/web-components/frontmatter-editor-dialog.ts',
      'static/js/web-components/inventory-menu.ts',
      'static/js/web-components/page-import-menu.ts',
    ],
    goPatterns: [
      'utils/goldmarkrenderer/**',
      'templating/**',
      'internal/syspage/*.go',
      'internal/syspage/embedded/profile_template.md',
    ],
    e2eHelperPatterns: [],
  },
  {
    name: 'e2e-core-b',
    port: 8116,
    dataDir: 'test-data-e2e-core-b',
    specs: [
      'page-list-error-surfacing.spec.ts',
      'page-trash.spec.ts',
      'search.spec.ts',
      'system-info.spec.ts',
      'toast-notifications.spec.ts',
      'view-toggle-a11y.spec.ts',
      'xss-sanitization.spec.ts',
      'z-index-token-system.spec.ts',
    ],
    frontendPatterns: [
      'static/js/web-components/page-trash.ts',
      'static/js/web-components/wiki-search*.ts',
      'static/js/web-components/wiki-hashtag.ts',
      'static/js/web-components/system-info*.ts',
      'static/js/web-components/toast-message.ts',
      'static/js/web-components/menu-popover.ts',
      'static/js/web-components/wiki-pwa-install.ts',
      'static/js/web-components/wiki-table.ts',
      'static/js/web-components/page-import-dialog.ts',
    ],
    goPatterns: [
      'index/**',
      'internal/grpc/api/v1/search*.go',
      'internal/grpc/api/v1/system_info.go',
      'migrations/**',
      'utils/goldmarkrenderer/**',
    ],
    e2eHelperPatterns: [],
  },
];

/**
 * Shared runtime/shell/harness patterns whose modification affects ALL E2E suites.
 */
export const GLOBAL_E2E_PATTERNS: readonly string[] = [
  'main.go',
  'go.mod',
  'go.sum',
  'api/proto/**',
  'gen/go/**',
  'static/embed.go',
  'static/manifest.json',
  'static/templates/index.tmpl',
  'static/css/**',
  'static/img/**',
  'static/vendor/**',
  'static/js/index.ts',
  'static/js/package.json',
  'static/js/tsconfig.json',
  'static/js/gen/**',
  'static/js/web-components/shared-styles.ts',
  'static/js/web-components/augment-error-service.ts',
  'static/js/web-components/grpc-transport.ts',
  'static/js/web-components/native-dialog-mixin.ts',
  'static/js/web-components/event-types.ts',
  'static/js/web-components/error-display.ts',
  'static/js/web-components/error-attribution.ts',
  'static/js/web-components/global-error-handler.ts',
  'static/js/web-components/kernel-panic.ts',
  'static/js/web-components/drawer-coordinator.ts',
  'static/js/web-components/drawer-mixin.ts',
  'static/js/web-components/drawer-styles.ts',
  'static/js/web-components/toast-message.ts',
  'server/site.go',
  'server/handlers_web.go',
  'server/api_handlers.go',
  'server/url_params.go',
  'server/pagestore/**',
  'wikipage/**',
  'wikiidentifiers/**',
  'tailscale/**',
  'internal/bootstrap/**',
  'internal/observability/**',
  'pkg/jobs/**',
  'pkg/logging/**',
  'pkg/ulid/**',
  'utils/base32tools/**',
  'utils/slicetools/**',
  'internal/grpc/api/v1/server.go',
  'internal/grpc/api/v1/page_management.go',
  'internal/grpc/api/v1/reserved.go',
  'internal/grpc/api/v1/system_page_guard.go',
  'internal/grpc/api/v1/history.go',
  'internal/grpc/api/v1/page_outline.go',
  'e2e/playwright.config.ts',
  'e2e/global-setup.ts',
  'e2e/global-teardown.ts',
  'e2e/build-runner.ts',
  'e2e/test-env.ts',
  'e2e/package.json',
  'e2e/tsconfig.json',
  'e2e/tests/constants.ts',
  'e2e/tests/helpers/frontmatter.ts',
  'scripts/build_e2e.sh',
  'scripts/pick_free_port.sh',
  'scripts/resolve_chromium.sh',
  'scripts/run_e2e_slice.sh',
  'scripts/run_e2e_test.sh',
  '.github/workflows/e2e.yml',
];

/**
 * Paths proven NOT to affect Playwright web E2E tests.
 * Note: `internal/syspage/*.go` and `internal/syspage/embedded/profile_template.md`
 * are intentionally NOT matched here because they affect server startup/profile
 * behavior (mapped to `e2e-core-a`). Embedded help prose (`help.md`, `help_*.md`)
 * is verified by `internal/syspage` unit tests and has no E2E assertions.
 */
export const NON_E2E_PATTERNS: readonly string[] = [
  '*.md',
  'docs/**',
  'goals/**',
  'deployment/**',
  'cmd/**',
  'eval/**',
  'extensions/**',
  'generate.go',
  'internal/caldav/**',
  'internal/connectors/**',
  'internal/design/**',
  'internal/syspage/embedded/help.md',
  'internal/syspage/embedded/help_*.md',
  'static/js/eslint-rules/**',
  'static/js/.storybook/**',
  'static/js/.eslintrc.js',
  'static/js/web-test-runner.config.mjs',
  'static/js/setup.js',
  'static/js/global.d.ts',
  'static/js/devbox.lock',
  'static/js/**/*.test.ts',
  'static/js/**/*.test.js',
  'static/js/**/*.stories.ts',
  'static/js/**/*.stories.js',
  '**/.gitkeep',
  'static/text/**',
  '**/*_test.go',
  'e2e/**/*.test.ts',
  'e2e/README.md',
  'e2e/.gitignore',
  'tools/**',
  '.agents/**',
  '.claude/**',
  '.codex/**',
  '.cursor/**',
  '.windsurf/**',
  '.semgrep/**',
  '.devcontainer/**',
  '.vscode/**',
  '.idea/**',
  '.ignore',
  '.gitignore',
  '.gitattributes',
  '.golangci.yml',
  '.markdownlint*',
  '.mutation-baseline.json',
  '.env.example',
  '.envrc',
  'revive.toml',
  'sonar-project.properties',
  'process-compose.yml',
  'buf.gen.yaml',
  'buf.work.yaml',
  'LICENSE',
  'devbox.json',
  'devbox.lock',
  'nx.json',
  'package.json',
  'bun.lock',
  '.github/dependabot.yml',
  '.github/FUNDING.yml',
  '.github/copilot-instructions.md',
  // .github/workflows/e2e.yml matches GLOBAL_E2E_PATTERNS first and still triggers all E2E slices.
  '.github/workflows/*.yml',
  'scripts/build.sh',
  'scripts/check_lint_suppressions.sh',
  'scripts/deploy.sh',
  'scripts/ensure_*.sh',
  'scripts/merge_go_coverage.sh',
  'scripts/nx_parallel.sh',
  'scripts/print_fast_hint.sh',
  'scripts/run_buf_generate.sh',
  'scripts/run_e2e_test_headed.sh',
  'scripts/run_eval.sh',
  'scripts/run_fe_*.sh',
  'scripts/run_go_*.sh',
  'scripts/run_lint_*.sh',
  'scripts/run_opengrep_lint.sh',
  'scripts/run_sonar_query.sh',
  'scripts/run_storybook_build.sh',
  'scripts/setup_agent_env.sh',
  'scripts/verify_before_push.sh',
];

/**
 * Frontend unit test domains — maps non-JS paths or shared configs cleanly,
 * while individual JS/TS edits use the live TypeScript import graph.
 */
export const E2E_SLICE_BY_NAME: ReadonlyMap<string, E2ESlice> = new Map(
  E2E_SLICES.map((slice) => [slice.name, slice]),
);

export function getE2ESliceByName(name: string): E2ESlice {
  const slice = E2E_SLICE_BY_NAME.get(name);
  if (!slice) {
    throw new Error(`Unknown E2E slice: ${name}`);
  }
  return slice;
}

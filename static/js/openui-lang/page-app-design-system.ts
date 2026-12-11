/**
 * Design-system styles for `wiki-core@3` page app components.
 *
 * Every rule consumes the wiki theme's CSS custom properties (from
 * `static/css/default.css`, light + dark) so apps inherit the user's
 * theme automatically. Layout is responsive by default: stacks wrap,
 * cards have a content-based max-width, and tables/charts scroll inside
 * the card instead of overflowing the page.
 *
 * These rules are included in `<wiki-page-app-host>`'s `static styles`, so they
 * apply inside the host's shadow root where the library's Lit templates
 * render (via `.wiki-page-app-body`).
 */
import { css } from 'lit';

export const wikiPageAppDesignSystem = css`
  .wiki-page-app-card {
    display: flex;
    flex-direction: column;
    gap: 12px;
    box-sizing: border-box;
    width: 100%;
    max-width: 720px;
    padding: 16px;
    background: var(--color-surface-elevated, #ffffff);
    color: var(--color-text-primary, #333333);
    border: 1px solid var(--color-border-subtle, #e0e0e0);
    border-radius: 12px;
    box-shadow: var(--shadow-subtle, 0 1px 3px rgba(0, 0, 0, 0.12));
    font-family: system-ui, -apple-system, 'Segoe UI', sans-serif;
  }

 .wiki-page-app-card-title {
   margin: 0;
   font-size: 1.05rem;
   font-weight: 650;
   color: var(--color-text-primary, #333333);
 }

 .wiki-page-app-card-body {
   display: flex;
   flex-direction: column;
   gap: 12px;
   min-width: 0;
 }

 .wiki-page-app-card[data-variant='elevated'] {
   box-shadow: 0 4px 12px rgba(0, 0, 0, 0.15);
   border-color: transparent;
 }
 .wiki-page-app-card[data-variant='outlined'] {
   box-shadow: none;
   border: 1px solid var(--color-border-strong, #cccccc);
   background: var(--color-surface-primary, #ffffff);
 }
 .wiki-page-app-card[data-variant='filled'] {
   box-shadow: none;
   background: var(--color-surface-sunken, #f8f9fa);
   border-color: transparent;
 }
 .wiki-page-app-card[data-variant='accent'] {
   border: none;
   background: linear-gradient(135deg, var(--color-accent-bg, #e9f2ff), transparent 60%), var(--color-surface-elevated, #ffffff);
 }
  /* Backdrop-image cards: the renderer composes background-image from the
     validated URL (https or /uploads/ only) plus this theme-tinted scrim layer
     so text stays readable over the photo in both light and dark themes. */
  .wiki-page-app-card[data-bg-image] {
    --page-app-card-backdrop-scrim: color-mix(in srgb, var(--color-surface-elevated, #ffffff) 62%, transparent);
    background-size: cover;
    background-position: center;
  }

  .wiki-page-app-stack {
    display: flex;
    flex-direction: column;
    gap: 12px;
    min-width: 0;
  }
  .wiki-page-app-stack[data-direction='horizontal'] {
    flex-direction: row;
    flex-wrap: wrap;
    align-items: center;
  }

  /* ── Flex (non-collapsing flexbox container, wiki-core@8) ─────────── */
  /* Unlike a plain horizontal Stack (which collapses to a column below 520px
     when wrap and justify are omitted), Flex stays in its declared direction
     on mobile and wraps only when children overflow the container width. */
  .wiki-page-app-flex {
    display: flex;
    flex-direction: row;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }
  .wiki-page-app-flex[data-direction='column'] {
    flex-direction: column;
    align-items: stretch;
  }

  /* Let explicit container alignment and non-collapsing horizontal rows
     override child align-self: flex-start defaults (Button, Badge, Tooltip,
     WikiLink, SegmentedControl, Stepper). */
  .wiki-page-app-stack[data-align] > *,
  .wiki-page-app-stack[data-direction='horizontal'][data-wrap] > *,
  .wiki-page-app-stack[data-direction='horizontal'][data-justify] > *,
  .wiki-page-app-flex[data-direction='row'] > *,
  .wiki-page-app-flex[data-align] > * {
    align-self: auto;
  }

  .wiki-page-app-stack[data-align='start'],
  .wiki-page-app-flex[data-align='start'] {
    align-items: flex-start;
  }
  .wiki-page-app-stack[data-align='center'],
  .wiki-page-app-flex[data-align='center'] {
    align-items: center;
  }
  .wiki-page-app-stack[data-align='end'],
  .wiki-page-app-flex[data-align='end'] {
    align-items: flex-end;
  }
  .wiki-page-app-stack[data-align='stretch'],
  .wiki-page-app-flex[data-align='stretch'] {
    align-items: stretch;
  }

  .wiki-page-app-stack[data-justify='start'],
  .wiki-page-app-flex[data-justify='start'] {
    justify-content: flex-start;
  }
  .wiki-page-app-stack[data-justify='center'],
  .wiki-page-app-flex[data-justify='center'] {
    justify-content: center;
  }
  .wiki-page-app-stack[data-justify='end'],
  .wiki-page-app-flex[data-justify='end'] {
    justify-content: flex-end;
  }
  .wiki-page-app-stack[data-justify='between'],
  .wiki-page-app-flex[data-justify='between'] {
    justify-content: space-between;
  }
  .wiki-page-app-stack[data-justify='around'],
  .wiki-page-app-flex[data-justify='around'] {
    justify-content: space-around;
  }

  .wiki-page-app-stack[data-wrap='wrap'],
  .wiki-page-app-flex[data-wrap='wrap'] {
    flex-wrap: wrap;
  }
  .wiki-page-app-stack[data-wrap='nowrap'],
  .wiki-page-app-flex[data-wrap='nowrap'] {
    flex-wrap: nowrap;
  }

  .wiki-page-app-text {
    margin: 0;
    font-size: 0.95rem;
    line-height: 1.5;
    color: var(--color-text-secondary, #666666);
    overflow-wrap: anywhere;
  }
  .wiki-page-app-text[data-variant='title'] {
    font-size: 1.25rem;
    font-weight: 650;
    line-height: 1.3;
    color: var(--color-text-primary, #333333);
  }
  .wiki-page-app-text[data-variant='body'] {
    font-size: 0.95rem;
  }
  .wiki-page-app-text[data-variant='caption'] {
    font-size: 0.8rem;
    line-height: 1.4;
    color: var(--color-text-muted, #707070);
  }

  .wiki-page-app-button {
    align-self: flex-start;
    padding: 8px 16px;
    border: none;
    border-radius: 8px;
    background: var(--color-action-confirm, #007bff);
    color: #ffffff;
    font-size: 0.9rem;
    font-weight: 600;
    cursor: pointer;
    transition: background 120ms ease;
  }
  .wiki-page-app-button:hover {
    background: var(--color-action-confirm-hover, #0056b3);
  }
  .wiki-page-app-button:active {
    transform: translateY(1px);
  }
  .wiki-page-app-button:disabled {
    opacity: 0.55;
    cursor: not-allowed;
    transform: none;
  }
  .wiki-page-app-input:disabled,
  .wiki-page-app-select:disabled,
  .wiki-page-app-number-input:disabled,
  .wiki-page-app-textarea:disabled,
  .wiki-page-app-datepicker:disabled,
  .wiki-page-app-slider:disabled,
  .wiki-page-app-checkbox-input:disabled,
  .wiki-page-app-radio-input:disabled,
  .wiki-page-app-switch-input:disabled {
    opacity: 0.55;
    cursor: not-allowed;
  }

  .wiki-page-app-button[data-variant='secondary'] {
    background: var(--color-action-secondary-bg, #ffffff);
    color: var(--color-text-secondary, #666666);
    border: 1px solid var(--color-border-default, #dddddd);
  }
  .wiki-page-app-button[data-variant='secondary']:hover {
    background: var(--color-action-secondary-hover-bg, #f8f9fa);
  }
  .wiki-page-app-button[data-variant='ghost'] {
    background: transparent;
    color: var(--color-action-confirm, #007bff);
  }
  .wiki-page-app-button[data-variant='ghost']:hover {
    background: var(--color-hover-overlay, rgba(0, 0, 0, 0.05));
  }
  .wiki-page-app-button[data-variant='danger'] {
    background: var(--color-action-danger, #dc3545);
  }
  .wiki-page-app-button[data-variant='danger']:hover {
    background: var(--color-action-danger-hover, #c82333);
  }

  .wiki-page-app-input,
  .wiki-page-app-select {
    box-sizing: border-box;
    width: 100%;
    max-width: 360px;
    padding: 8px 10px;
    border: 1px solid var(--color-border-default, #dddddd);
    border-radius: 8px;
    background: var(--color-surface-primary, #ffffff);
    color: var(--color-text-primary, #333333);
    font-size: 0.9rem;
  }
  .wiki-page-app-input:focus,
  .wiki-page-app-select:focus {
    outline: none;
    border-color: var(--color-border-focus, #4a90d9);
    box-shadow: 0 0 0 2px color-mix(in srgb, var(--color-border-focus, #4a90d9) 33%, transparent);
  }

  .wiki-page-app-field {
    display: flex;
    flex-direction: column;
    gap: 4px;
    min-width: 0;
    max-width: 360px;
  }
  .wiki-page-app-field-label {
    font-size: 0.8rem;
    font-weight: 600;
    color: var(--color-text-muted, #707070);
  }

  .wiki-page-app-progress {
    display: flex;
    flex-direction: column;
    gap: 4px;
    min-width: 0;
  }
  .wiki-page-app-progress-label {
    font-size: 0.85rem;
    font-weight: 600;
    color: var(--color-text-primary, #333333);
  }
  .wiki-page-app-progress-bar {
    height: 8px;
    border-radius: 4px;
    background: var(--color-surface-sunken, #f8f9fa);
    border: 1px solid var(--color-border-subtle, #e0e0e0);
    overflow: hidden;
  }
  .wiki-page-app-progress-fill {
    height: 100%;
    border-radius: 4px;
    background: var(--color-action-confirm, #007bff);
    transition: width 300ms ease;
  }

  .wiki-page-app-steps {
    display: flex;
    flex-direction: column;
    gap: 8px;
    min-width: 0;
  }
  .wiki-page-app-steps-label {
    font-size: 0.85rem;
    font-weight: 600;
    color: var(--color-text-primary, #333333);
  }
  .wiki-page-app-steps-indicator {
    font-size: 0.85rem;
    color: var(--color-text-secondary, #666666);
  }
  .wiki-page-app-steps-actions {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    flex-wrap: wrap;
    padding-top: 8px;
    border-top: 1px solid var(--color-border-subtle, #e0e0e0);
  }
  .wiki-page-app-steps-actions-leading {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .wiki-page-app-steps-actions-primary {
    display: flex;
    align-items: center;
    gap: 8px;
    margin-left: auto;
  }

  /* ── ActionBar ────────────────────────────────────────────────────── */
  /* Canonical card/step footer: primary CTA anchored on the trailing (right)
     edge via margin-left: auto (stays right-aligned even when leading actions
     are omitted on step 1); secondary actions on the leading (left) edge;
     destructive actions visually isolated on the far leading edge. */
  .wiki-page-app-action-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    flex-wrap: wrap;
    margin-top: 4px;
    padding-top: 12px;
    border-top: 1px solid var(--color-border-subtle, #e0e0e0);
  }
  .wiki-page-app-action-bar-leading {
    display: flex;
    align-items: center;
    gap: 12px;
    flex-wrap: wrap;
  }
  .wiki-page-app-action-bar-destructive {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .wiki-page-app-action-bar-secondary {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  }
  .wiki-page-app-action-bar-primary {
    display: flex;
    align-items: center;
    gap: 8px;
    margin-left: auto;
  }

  .wiki-page-app-table {
    width: 100%;
    border-collapse: collapse;
    font-size: 0.88rem;
  }
  .wiki-page-app-table-wrap {
    overflow-x: auto;
    min-width: 0;
  }
  .wiki-page-app-table th {
    text-align: left;
    padding: 8px 10px;
    background: var(--color-surface-sunken, #f8f9fa);
    color: var(--color-text-primary, #333333);
    border-bottom: 2px solid var(--color-border-default, #dddddd);
  }
  .wiki-page-app-table td {
    padding: 8px 10px;
    color: var(--color-text-secondary, #666666);
    border-bottom: 1px solid var(--color-border-subtle, #e0e0e0);
  }
  .wiki-page-app-table tr:hover td {
    background: var(--color-hover-overlay, rgba(0, 0, 0, 0.05));
  }

  .wiki-page-app-chart {
    margin: 0;
  }
  .wiki-page-app-chart-plot {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .wiki-page-app-chart-row {
    display: grid;
    grid-template-columns: minmax(72px, max-content) minmax(0, 1fr) minmax(32px, max-content);
    align-items: center;
    gap: 8px;
    font-size: 0.82rem;
    color: var(--color-text-secondary, #666666);
  }
  .wiki-page-app-chart-label {
    overflow-wrap: anywhere;
  }
  .wiki-page-app-chart-bar {
    height: 14px;
    border-radius: 4px;
    background: var(--color-action-confirm, #007bff);
    min-width: 2px;
    transition: width 300ms ease;
  }
  .wiki-page-app-chart-slice {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    padding: 4px 10px;
    border-radius: 10px;
    background: var(--color-surface-sunken, #f8f9fa);
    border: 1px solid var(--color-border-subtle, #e0e0e0);
    font-size: 0.82rem;
    color: var(--color-text-secondary, #666666);
  }
  .wiki-page-app-chart-line-wrap {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .wiki-page-app-chart-line-svg {
    width: 100%;
    height: auto;
    max-height: 180px;
    overflow: visible;
  }
  .wiki-page-app-chart-gridline {
    stroke: var(--color-border-subtle, #e0e0e0);
    stroke-width: 1;
    stroke-dasharray: 2 3;
  }
  .wiki-page-app-chart-area {
    fill: color-mix(in srgb, var(--color-action-confirm, #007bff) 15%, transparent);
    stroke: none;
  }
  .wiki-page-app-chart-line {
    fill: none;
    stroke: var(--color-action-confirm, #007bff);
    stroke-width: 2.25;
    stroke-linecap: round;
    stroke-linejoin: round;
  }
  .wiki-page-app-chart-point {
    fill: var(--color-surface-elevated, #ffffff);
    stroke: var(--color-action-confirm, #007bff);
    stroke-width: 2;
  }
  .wiki-page-app-chart-axis {
    display: flex;
    justify-content: space-between;
    gap: 4px;
    font-size: 0.75rem;
    color: var(--color-text-muted, #707070);
  }
  .wiki-page-app-chart-axis-label {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .wiki-page-app-chart-pie-wrap {
    display: flex;
    align-items: center;
    gap: 16px;
    flex-wrap: wrap;
  }
  .wiki-page-app-chart-pie-svg {
    width: 120px;
    height: 120px;
    flex: none;
  }
  .wiki-page-app-chart-pie-track {
    fill: none;
    stroke: var(--color-surface-sunken, #f8f9fa);
    stroke-width: 18;
  }
  .wiki-page-app-chart-pie-segment {
    fill: none;
    stroke-width: 18;
  }
  .wiki-page-app-chart-pie-total {
    fill: var(--color-text-primary, #333333);
    font-size: 16px;
    font-weight: 650;
  }
  .wiki-page-app-chart-legend {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    flex: 1;
    min-width: 160px;
  }
  .wiki-page-app-chart-swatch {
    width: 10px;
    height: 10px;
    border-radius: 50%;
    flex: none;
  }
  .wiki-page-app-chart-legend-pct {
    font-weight: 600;
    color: var(--color-text-primary, #333333);
  }
  .wiki-page-app-chart figcaption {
    font-size: 0.85rem;
    font-weight: 600;
    margin-bottom: 6px;
    color: var(--color-text-primary, #333333);
  }

  .wiki-page-app-grid {
    display: grid;
    grid-template-columns: 1fr;
    gap: 12px;
    min-width: 0;
  }
  .wiki-page-app-grid[data-cols='2'] {
    grid-template-columns: repeat(2, 1fr);
  }
  .wiki-page-app-grid[data-cols='3'] {
    grid-template-columns: repeat(3, 1fr);
  }
  .wiki-page-app-grid[data-cols='sidebar'] {
    grid-template-columns: 240px 1fr;
  }
  .wiki-page-app-grid > .wiki-page-app-card {
    max-width: none;
  }
  .wiki-page-app-divider {
    border: none;
    border-top: 1px solid var(--color-border-subtle, #e0e0e0);
    margin: 12px 0;
  }
  .wiki-page-app-section-header {
    display: flex;
    align-items: baseline;
    gap: 8px;
    min-width: 0;
  }
  .wiki-page-app-section-header-title {
    margin: 0;
    font-size: 1rem;
    font-weight: 650;
    color: var(--color-text-primary, #333333);
  }
  .wiki-page-app-section-header-rule {
    flex: 1;
    border-top: 1px solid var(--color-border-subtle, #e0e0e0);
  }

  .wiki-page-app-drawer-backdrop {
    position: fixed;
    inset: 0;
    background: rgba(0, 0, 0, 0.35);
    display: flex;
    z-index: 950;
  }
  .wiki-page-app-drawer-backdrop[data-placement='right'],
  .wiki-page-app-drawer-backdrop:not([data-placement]) {
    justify-content: flex-end;
    align-items: stretch;
  }
  .wiki-page-app-drawer-backdrop[data-placement='left'] {
    justify-content: flex-start;
    align-items: stretch;
  }
  .wiki-page-app-drawer-backdrop[data-placement='bottom'] {
    justify-content: stretch;
    align-items: flex-end;
  }
  .wiki-page-app-drawer {
    background: var(--color-surface-elevated, #ffffff);
    box-shadow: -4px 0 24px rgba(0, 0, 0, 0.2);
    display: flex;
    flex-direction: column;
    overflow-y: auto;
  }
  .wiki-page-app-drawer[data-placement='right'],
  .wiki-page-app-drawer:not([data-placement]) {
    width: min(360px, 90vw);
    height: 100%;
    box-shadow: -4px 0 24px rgba(0, 0, 0, 0.2);
  }
  .wiki-page-app-drawer[data-placement='left'] {
    width: min(360px, 90vw);
    height: 100%;
    box-shadow: 4px 0 24px rgba(0, 0, 0, 0.2);
  }
  .wiki-page-app-drawer[data-placement='bottom'] {
    width: 100%;
    max-height: 60vh;
    box-shadow: 0 -4px 24px rgba(0, 0, 0, 0.2);
    border-radius: 12px 12px 0 0;
  }
  .wiki-page-app-drawer-body {
    padding: 20px;
    display: flex;
    flex-direction: column;
    gap: 12px;
    flex: 1;
    overflow-y: auto;
  }

  .wiki-page-app-toast {
    position: fixed;
    bottom: 24px;
    right: 24px;
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 12px 16px;
    border-radius: 8px;
    background: var(--color-surface-elevated, #ffffff);
    border: 1px solid var(--color-border-subtle, #e0e0e0);
    box-shadow: 0 4px 16px rgba(0, 0, 0, 0.15);
    font-size: 0.9rem;
    color: var(--color-text-primary, #333333);
    max-width: 360px;
    z-index: 900;
    animation: wiki-page-app-toast-in 200ms ease;
  }
  @keyframes wiki-page-app-toast-in {
    from { opacity: 0; transform: translateY(8px); }
    to   { opacity: 1; transform: translateY(0); }
  }
  .wiki-page-app-toast[data-kind='success'] {
    border-left: 4px solid var(--color-success, #22c55e);
  }
  .wiki-page-app-toast[data-kind='warning'] {
    border-left: 4px solid var(--color-warning, #ca8a04);
  }
  .wiki-page-app-toast[data-kind='error'] {
    border-left: 4px solid var(--color-action-danger, #dc3545);
  }
  .wiki-page-app-toast[data-kind='info'] {
    border-left: 4px solid var(--color-action-confirm, #007bff);
  }
  .wiki-page-app-toast-message {
    flex: 1;
    overflow-wrap: anywhere;
  }
  .wiki-page-app-toast-dismiss {
    flex-shrink: 0;
    border: none;
    background: transparent;
    color: var(--color-text-muted, #707070);
    font-size: 1rem;
    cursor: pointer;
    padding: 2px 6px;
    border-radius: 4px;
    line-height: 1;
  }
  .wiki-page-app-toast-dismiss:hover {
    background: var(--color-hover-overlay, rgba(0, 0, 0, 0.05));
  }

  .wiki-page-app-dialog-backdrop {
    position: fixed;
    inset: 0;
    background: rgba(0, 0, 0, 0.45);
    display: flex;
    align-items: center;
    justify-content: center;
    z-index: 1000;
  }
  .wiki-page-app-dialog {
    background: var(--color-surface-elevated, #ffffff);
    border-radius: 12px;
    padding: 0;
    max-width: 480px;
    width: 90%;
    max-height: 80vh;
    overflow-y: auto;
    box-shadow: 0 20px 60px rgba(0, 0, 0, 0.3);
    display: flex;
    flex-direction: column;
  }
  .wiki-page-app-dialog-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 16px 20px 12px;
    border-bottom: 1px solid var(--color-border-subtle, #e0e0e0);
    gap: 12px;
  }
  .wiki-page-app-dialog-title {
    margin: 0;
    font-size: 1rem;
    font-weight: 650;
    color: var(--color-text-primary, #333333);
    flex: 1;
  }
  .wiki-page-app-dialog-close {
    flex-shrink: 0;
    border: none;
    background: transparent;
    color: var(--color-text-muted, #707070);
    font-size: 1.2rem;
    cursor: pointer;
    padding: 4px 8px;
    border-radius: 4px;
    line-height: 1;
  }
  .wiki-page-app-dialog-close:hover {
    background: var(--color-hover-overlay, rgba(0, 0, 0, 0.05));
    color: var(--color-text-primary, #333333);
  }
  .wiki-page-app-dialog-body {
    padding: 20px;
    display: flex;
    flex-direction: column;
    gap: 12px;
    overflow-y: auto;
  }

  .wiki-page-app-switch-field {
    display: inline-flex;
    align-items: center;
    gap: 10px;
    cursor: pointer;
    user-select: none;
  }
  .wiki-page-app-switch-track {
    position: relative;
    display: inline-flex;
    align-items: center;
    width: 44px;
    height: 24px;
    border-radius: 12px;
    background: var(--color-border-default, #dddddd);
    transition: background 160ms ease;
    flex-shrink: 0;
  }
  .wiki-page-app-switch-input {
    position: absolute;
    opacity: 0;
    width: 100%;
    height: 100%;
    margin: 0;
    cursor: pointer;
    z-index: 1;
  }
  .wiki-page-app-switch-thumb {
    position: absolute;
    left: 2px;
    width: 20px;
    height: 20px;
    border-radius: 50%;
    background: #ffffff;
    box-shadow: 0 1px 3px rgba(0, 0, 0, 0.2);
    transition: left 160ms ease;
    pointer-events: none;
  }
  .wiki-page-app-switch-input:checked ~ .wiki-page-app-switch-thumb {
    left: 22px;
  }
  .wiki-page-app-switch-field:has(.wiki-page-app-switch-input:checked) .wiki-page-app-switch-track {
    background: var(--color-action-confirm, #007bff);
  }
  .wiki-page-app-switch-label {
    font-size: 0.9rem;
    color: var(--color-text-primary, #333333);
  }

  .wiki-page-app-checkbox-field {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    cursor: pointer;
    user-select: none;
  }
  .wiki-page-app-checkbox-input {
    width: 16px;
    height: 16px;
    margin: 0;
    cursor: pointer;
    accent-color: var(--color-action-confirm, #007bff);
  }
  .wiki-page-app-checkbox-label {
    font-size: 0.9rem;
    color: var(--color-text-primary, #333333);
  }
  .wiki-page-app-slider-field .wiki-page-app-slider {
    box-sizing: border-box;
    width: 100%;
    max-width: 360px;
    margin: 4px 0 0;
    accent-color: var(--color-action-confirm, #007bff);
    cursor: pointer;
  }
  .wiki-page-app-slider-value {
    font-size: 0.8rem;
    font-variant-numeric: tabular-nums;
    color: var(--color-text-primary, #333333);
  }
  .wiki-page-app-number-input {
    box-sizing: border-box;
    width: 100%;
    max-width: 120px;
    padding: 8px 12px;
    border: 1px solid var(--color-border-default, #dddddd);
    border-radius: 8px;
    background: var(--color-surface-primary, #ffffff);
    color: var(--color-text-primary, #333333);
    font-size: 0.9rem;
    font-variant-numeric: tabular-nums;
  }
  .wiki-page-app-number-input:focus {
    outline: none;
    border-color: var(--color-border-focus, #4a90d9);
    box-shadow: 0 0 0 2px color-mix(in srgb, var(--color-border-focus, #4a90d9) 33%, transparent);
  }


 .wiki-page-app-textarea {
   box-sizing: border-box;
   width: 100%;
   max-width: 480px;
   padding: 8px 12px;
   border: 1px solid var(--color-border-default, #dddddd);
   border-radius: 8px;
   background: var(--color-surface-primary, #ffffff);
   color: var(--color-text-primary, #333333);
   font-size: 0.9rem;
   font-family: inherit;
   resize: vertical;
 }
 .wiki-page-app-textarea:focus {
   outline: none;
   border-color: var(--color-border-focus, #4a90d9);
   box-shadow: 0 0 0 2px color-mix(in srgb, var(--color-border-focus, #4a90d9) 33%, transparent);
 }
 .wiki-page-app-datepicker {
   box-sizing: border-box;
   width: 100%;
   max-width: 200px;
   padding: 8px 12px;
   border: 1px solid var(--color-border-default, #dddddd);
   border-radius: 8px;
   background: var(--color-surface-primary, #ffffff);
   color: var(--color-text-primary, #333333);
   font-size: 0.9rem;
 }
 .wiki-page-app-datepicker:focus {
   outline: none;
   border-color: var(--color-border-focus, #4a90d9);
   box-shadow: 0 0 0 2px color-mix(in srgb, var(--color-border-focus, #4a90d9) 33%, transparent);
 }
  .wiki-page-app-radio-group {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .wiki-page-app-radio-group-label {
    font-size: 0.9rem;
    font-weight: 600;
    color: var(--color-text-primary, #333333);
  }
  .wiki-page-app-radio-field {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    cursor: pointer;
    user-select: none;
  }
  .wiki-page-app-radio-input {
    width: 16px;
    height: 16px;
    margin: 0;
    cursor: pointer;
    accent-color: var(--color-action-confirm, #007bff);
  }
  .wiki-page-app-radio-label {
    font-size: 0.9rem;
    color: var(--color-text-primary, #333333);
  }


  .wiki-page-app-tabs {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .wiki-page-app-tabs-list {
    display: flex;
    flex-direction: row;
    gap: 2px;
    border-bottom: 2px solid var(--color-border-subtle, #e0e0e0);
    flex-wrap: wrap;
  }
  .wiki-page-app-tabs-tab {
    padding: 8px 16px;
    border: none;
    border-radius: 6px 6px 0 0;
    background: transparent;
    color: var(--color-text-secondary, #666666);
    font-size: 0.9rem;
    font-weight: 600;
    cursor: pointer;
    transition: background 120ms ease, color 120ms ease;
    border-bottom: 2px solid transparent;
    margin-bottom: -2px;
  }
  .wiki-page-app-tabs-tab:hover {
    background: var(--color-hover-overlay, rgba(0, 0, 0, 0.05));
    color: var(--color-text-primary, #333333);
  }
  .wiki-page-app-tabs-tab[data-active='true'] {
    color: var(--color-action-confirm, #007bff);
    border-bottom-color: var(--color-action-confirm, #007bff);
  }
  .wiki-page-app-tabs-panel {
    padding-top: 16px;
    min-width: 0;
  }

  .wiki-page-app-accordion {
    border: 1px solid var(--color-border-subtle, #e0e0e0);
    border-radius: 8px;
    overflow: hidden;
  }
  .wiki-page-app-accordion-summary {
    padding: 10px 14px;
    cursor: pointer;
    font-size: 0.95rem;
    font-weight: 600;
    color: var(--color-text-primary, #333333);
    background: var(--color-surface-sunken, #f8f9fa);
    list-style: none;
    display: flex;
    align-items: center;
    gap: 8px;
    user-select: none;
  }
  .wiki-page-app-accordion-summary::-webkit-details-marker {
    display: none;
  }
  .wiki-page-app-accordion-summary::before {
    content: '▶';
    font-size: 0.6rem;
    color: var(--color-text-muted, #707070);
    transition: transform 200ms ease;
    flex-shrink: 0;
  }
  .wiki-page-app-accordion[open] > .wiki-page-app-accordion-summary::before {
    transform: rotate(90deg);
  }
  .wiki-page-app-accordion-summary:hover {
    background: var(--color-hover-overlay, rgba(0, 0, 0, 0.05));
  }
  .wiki-page-app-accordion-content {
    padding: 12px 14px;
    display: flex;
    flex-direction: column;
    gap: 12px;
  }

  /* ── Tooltip ──────────────────────────────────────────────────────────── */
  /* Pure CSS tooltip via ::after + attr(data-tooltip). No per-element IDs. */
  .wiki-page-app-tooltip-wrap {
    position: relative;
    display: inline-block;
    align-self: flex-start;
  }
  .wiki-page-app-tooltip-wrap::after {
    content: attr(data-tooltip);
    position: absolute;
    bottom: calc(100% + 8px);
    left: 50%;
    transform: translateX(-50%);
    max-width: 220px;
    padding: 5px 9px;
    background: var(--color-surface-tooltip, #1a1a1a);
    color: var(--color-text-on-tooltip, #ffffff);
    border-radius: 6px;
    font-size: 0.78rem;
    line-height: 1.4;
    white-space: normal;
    text-align: center;
    pointer-events: none;
    opacity: 0;
    transition: opacity 150ms ease;
    z-index: 100;
  }
  /* Caret pointing down toward the trigger */
  .wiki-page-app-tooltip-wrap::before {
    content: '';
    position: absolute;
    bottom: calc(100% + 3px);
    left: 50%;
    transform: translateX(-50%);
    border: 5px solid transparent;
    border-top-color: var(--color-surface-tooltip, #1a1a1a);
    pointer-events: none;
    opacity: 0;
    transition: opacity 150ms ease;
    z-index: 101;
  }
  .wiki-page-app-tooltip-wrap:hover::after,
  .wiki-page-app-tooltip-wrap:hover::before {
    opacity: 1;
  }

  /* ── Badge ─────────────────────────────────────────────────────────── */
  /* Inline pill label. Kinds reuse the existing opaque semantic token
     pairs (PLAN-1302 PR5): primary/default sit on the --color-accent
     pair, danger on --color-error, secondary on the sunken chip pair,
     ghost transparent, accent the badge-only kind (accent wash with a
     matching outline so it reads heavier than primary). Non-interactive. */
  .wiki-page-app-badge {
    display: inline-block;
    align-self: flex-start;
    padding: 2px 10px;
    border-radius: 999px;
    border: 1px solid transparent;
    font-size: 0.75rem;
    font-weight: 600;
    line-height: 1.5;
    white-space: nowrap;
    background: var(--color-accent-bg, #e9f2ff);
    color: var(--color-accent-text, #0d5dd7);
  }
  .wiki-page-app-badge[data-variant='secondary'] {
    background: var(--color-surface-sunken, #f8f9fa);
    color: var(--color-text-secondary, #666666);
    border: 1px solid var(--color-border-subtle, #e0e0e0);
  }
  .wiki-page-app-badge[data-variant='ghost'] {
    background: transparent;
    color: var(--color-text-secondary, #666666);
  }
  .wiki-page-app-badge[data-variant='danger'] {
    background: var(--color-error-bg, #f8d7da);
    color: var(--color-error-text, #721c24);
  }
  .wiki-page-app-badge[data-variant='accent'] {
    border: 1px solid var(--color-accent-text, #0d5dd7);
  }

  /* ── Icon ──────────────────────────────────────────────────────────── */
  /* Inline SVG glyph drawn from the wiki-curated registry (library.ts
     ICON_LIBRARY); inherits the surrounding text color via currentColor
     and scales with the local font-size so it reads like a text glyph. */
  .wiki-page-app-icon {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 1em;
    height: 1em;
    vertical-align: -0.125em;
    color: inherit;
    flex: none;
  }
  .wiki-page-app-icon svg {
    width: 100%;
    height: 100%;
    display: block;
  }

  /* ── Avatar ──────────────────────────────────────────────────────── */
  /* Circular avatar with an initials/glyph fallback underneath (library
     Avatar). The accent pair is the same contrast-checked pair Badge
     primary uses — no new tokens. A failed image load stamps data-broken
     on the wrapper, which hides the <img> and reveals the fallback. */
  .wiki-page-app-avatar {
    position: relative;
    display: inline-flex;
    flex: none;
    overflow: hidden;
    border-radius: 50%;
    vertical-align: middle;
  }
  .wiki-page-app-avatar[data-size='sm'] {
    width: 24px;
    height: 24px;
  }
  .wiki-page-app-avatar[data-size='md'] {
    width: 32px;
    height: 32px;
  }
  .wiki-page-app-avatar[data-size='lg'] {
    width: 48px;
    height: 48px;
  }
  .wiki-page-app-avatar-fallback {
    position: absolute;
    inset: 0;
    display: flex;
    align-items: center;
    justify-content: center;
    width: 100%;
    height: 100%;
    background: var(--color-accent-bg, #e9f2ff);
    color: var(--color-accent-text, #0d5dd7);
    font-size: 0.8rem;
    font-weight: 600;
    letter-spacing: 0.02em;
  }
  .wiki-page-app-avatar[data-size='sm'] .wiki-page-app-avatar-fallback {
    font-size: 0.55rem;
  }
  .wiki-page-app-avatar[data-size='lg'] .wiki-page-app-avatar-fallback {
    font-size: 1.05rem;
  }
  .wiki-page-app-avatar-fallback svg {
    width: 55%;
    height: 55%;
    display: block;
  }
  .wiki-page-app-avatar-img {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    object-fit: cover;
  }
  .wiki-page-app-avatar[data-broken] .wiki-page-app-avatar-img {
    display: none;
  }

  /* ── Skeleton ──────────────────────────────────────────────────────── */
  /* Shimmer placeholder (library Skeleton): a stateless, pure-CSS block
     that marks content still loading. Base fill is the sunken surface;
     the sweep brightens toward the elevated surface so the same rules
     read in light and dark themes. aria-hidden decoration, no JS, no
     state; the optional library-side $loading gate just unmounts it. */
  .wiki-page-app-skeleton {
    display: block;
    box-sizing: border-box;
    width: 100%;
    height: 14px;
    border-radius: 4px;
    background-color: var(--color-surface-sunken, #f8f9fa);
    background-image: linear-gradient(
      90deg,
      transparent,
      color-mix(in srgb, var(--color-surface-elevated, #ffffff) 65%, transparent),
      transparent
    );
    background-size: 200% 100%;
    background-repeat: no-repeat;
    animation: wiki-page-app-skeleton-shimmer 1.4s ease-in-out infinite;
  }
  .wiki-page-app-skeleton[data-kind='title'] {
    width: 60%;
    height: 20px;
    border-radius: 6px;
  }
  .wiki-page-app-skeleton[data-kind='circle'] {
    /* flex: none: inside a horizontal Stack this circle is a flex item
       and must not shrink against a width:100% text-line sibling — same
       guard .wiki-page-app-avatar uses for its md circle. */
    width: 32px;
    height: 32px;
    border-radius: 50%;
    flex: none;
  }
  .wiki-page-app-skeleton[data-kind='card'] {
    height: 120px;
    border-radius: 8px;
  }
  @keyframes wiki-page-app-skeleton-shimmer {
    from { background-position: 200% 0; }
    to   { background-position: -200% 0; }
  }
  @media (prefers-reduced-motion: reduce) {
    .wiki-page-app-skeleton {
      animation: none;
    }
  }

/* ── List ─────────────────────────────────────────────────────────── */
  /* Semantic bulleted/numbered list (library List). Reuses the body
     text token pair — no new tokens. em-based spacing scales with the
     local font size, and the list inherits the surrounding surface. */
  .wiki-page-app-list {
    margin: 0 0 0.75rem 0;
    padding-left: 1.25em;
    color: var(--color-text-secondary, #666666);
  }
  .wiki-page-app-list > li {
    margin: 0;
    overflow-wrap: anywhere;
  }
  .wiki-page-app-list > li + li {
    margin-top: 0.25em;
  }

  /* ── Image ────────────────────────────────────────────────────────── */
  /* Content image (library Image). Reuses the muted text color for the
     broken-fallback glyph — no new tokens. The wrapper is a block that
     sizes to its intrinsic image; data-fit maps onto object-fit on the
     <img>, and a data-broken wrapper hides the <img> (failed fetch or
     unsafe src that never fetched) and reveals the curated glyph. */
  .wiki-page-app-image {
    display: block;
    position: relative;
    max-width: 100%;
    line-height: 0;
  }
  .wiki-page-app-image-img {
    display: block;
    max-width: 100%;
    height: auto;
  }
  .wiki-page-app-image[data-fit='contain'] .wiki-page-app-image-img {
    object-fit: contain;
  }
  .wiki-page-app-image[data-fit='fill'] .wiki-page-app-image-img {
    object-fit: fill;
  }
  /* cover (default): needs an explicit box to fill, so a sized image
     (width and/or height props set) crops to that box via object-fit. */
  .wiki-page-app-image[data-fit='cover'] .wiki-page-app-image-img[width],
  .wiki-page-app-image[data-fit='cover'] .wiki-page-app-image-img[height] {
    object-fit: cover;
  }
  .wiki-page-app-image-fallback {
    display: flex;
    align-items: center;
    justify-content: center;
    width: 48px;
    height: 48px;
    border-radius: 8px;
    background: var(--color-surface-sunken, #f8f9fa);
    color: var(--color-text-muted, #707070);
  }
  .wiki-page-app-image[data-broken] .wiki-page-app-image-img {
    display: none;
  }
  .wiki-page-app-image[data-broken] .wiki-page-app-image-fallback {
    line-height: normal;
  }

  /* ── wiki-core@7: Stat, Sparkline, StreakCalendar, Callout, KeyValue, EmptyState ── */
  .wiki-page-app-stat {
    display: flex;
    flex-direction: column;
    gap: 4px;
    padding: 12px 14px;
    border-radius: 10px;
    background: var(--color-surface-sunken, #f8f9fa);
    border: 1px solid var(--color-border-subtle, #e0e0e0);
  }
  .wiki-page-app-stat-label {
    font-size: 0.8rem;
    font-weight: 600;
    color: var(--color-text-muted, #707070);
  }
  .wiki-page-app-stat-main {
    display: flex;
    align-items: baseline;
    gap: 8px;
    flex-wrap: wrap;
  }
  .wiki-page-app-stat-value {
    font-size: 1.65rem;
    font-weight: 700;
    line-height: 1.15;
    color: var(--color-text-primary, #333333);
    font-variant-numeric: tabular-nums;
  }
  .wiki-page-app-stat-delta {
    padding: 2px 7px;
    border-radius: 999px;
    font-size: 0.75rem;
    font-weight: 600;
    background: var(--color-surface-elevated, #ffffff);
    color: var(--color-text-secondary, #666666);
    border: 1px solid var(--color-border-subtle, #e0e0e0);
  }
  .wiki-page-app-stat-delta[data-trend='up'] {
    color: var(--color-action-success, #28a745);
    border-color: color-mix(in srgb, var(--color-action-success, #28a745) 40%, transparent);
  }
  .wiki-page-app-stat-delta[data-trend='down'] {
    color: var(--color-action-danger, #dc3545);
    border-color: color-mix(in srgb, var(--color-action-danger, #dc3545) 40%, transparent);
  }
  .wiki-page-app-stat-caption {
    font-size: 0.78rem;
    color: var(--color-text-muted, #707070);
  }

  .wiki-page-app-sparkline {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    max-width: 100%;
  }
  .wiki-page-app-sparkline-label {
    font-size: 0.82rem;
    color: var(--color-text-secondary, #666666);
  }
  .wiki-page-app-sparkline-svg {
    width: 120px;
    height: 32px;
    flex: none;
  }
  .wiki-page-app-sparkline-line {
    fill: none;
    stroke: var(--color-action-confirm, #007bff);
    stroke-width: 2;
    stroke-linecap: round;
    stroke-linejoin: round;
  }
  .wiki-page-app-sparkline-dot,
  .wiki-page-app-sparkline-bar {
    fill: var(--color-action-confirm, #007bff);
  }
  .wiki-page-app-sparkline-value {
    font-size: 0.85rem;
    font-weight: 650;
    font-variant-numeric: tabular-nums;
    color: var(--color-text-primary, #333333);
  }

  .wiki-page-app-streak-calendar {
    display: flex;
    flex-direction: column;
    gap: 8px;
    min-width: 0;
  }
  .wiki-page-app-streak-header {
    display: flex;
    justify-content: space-between;
    align-items: baseline;
    gap: 8px;
    flex-wrap: wrap;
  }
  .wiki-page-app-streak-label {
    font-size: 0.85rem;
    font-weight: 650;
    color: var(--color-text-primary, #333333);
  }
  .wiki-page-app-streak-summary {
    font-size: 0.78rem;
    color: var(--color-text-muted, #707070);
  }
  .wiki-page-app-streak-grid {
    display: grid;
    grid-template-rows: repeat(7, 12px);
    grid-auto-flow: column;
    grid-auto-columns: 12px;
    gap: 3px;
    overflow-x: auto;
    padding-bottom: 2px;
  }
  .wiki-page-app-streak-cell {
    width: 12px;
    height: 12px;
    border-radius: 3px;
    background: var(--color-surface-sunken, #ebedf0);
    border: 1px solid var(--color-border-subtle, rgba(0, 0, 0, 0.06));
    box-sizing: border-box;
  }
  .wiki-page-app-streak-cell[data-level='1'] {
    background: color-mix(in srgb, var(--color-action-success, #28a745) 30%, var(--color-surface-sunken, #ebedf0));
  }
  .wiki-page-app-streak-cell[data-level='2'] {
    background: color-mix(in srgb, var(--color-action-success, #28a745) 55%, var(--color-surface-sunken, #ebedf0));
  }
  .wiki-page-app-streak-cell[data-level='3'] {
    background: color-mix(in srgb, var(--color-action-success, #28a745) 80%, var(--color-surface-sunken, #ebedf0));
  }
  .wiki-page-app-streak-cell[data-level='4'] {
    background: var(--color-action-success, #28a745);
  }

  .wiki-page-app-callout {
    display: flex;
    flex-direction: column;
    gap: 4px;
    padding: 10px 14px;
    border-radius: 8px;
    border: 1px solid var(--color-border-subtle, #e0e0e0);
    border-left: 4px solid var(--color-action-confirm, #007bff);
    background: var(--color-surface-sunken, #f8f9fa);
  }
  .wiki-page-app-callout[data-kind='success'] {
    border-left-color: var(--color-action-success, #28a745);
  }
  .wiki-page-app-callout[data-kind='warning'] {
    border-left-color: var(--color-action-warning, #f0ad4e);
  }
  .wiki-page-app-callout[data-kind='error'] {
    border-left-color: var(--color-action-danger, #dc3545);
  }
  .wiki-page-app-callout-title {
    font-size: 0.9rem;
    font-weight: 650;
    color: var(--color-text-primary, #333333);
  }
  .wiki-page-app-callout-message {
    margin: 0;
    font-size: 0.85rem;
    line-height: 1.45;
    color: var(--color-text-secondary, #666666);
  }

  .wiki-page-app-kv {
    margin: 0;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .wiki-page-app-kv-row {
    display: flex;
    justify-content: space-between;
    align-items: baseline;
    gap: 12px;
    padding-bottom: 6px;
    border-bottom: 1px solid var(--color-border-subtle, #e0e0e0);
    font-size: 0.88rem;
  }
  .wiki-page-app-kv-row:last-child {
    border-bottom: none;
    padding-bottom: 0;
  }
  .wiki-page-app-kv dt {
    color: var(--color-text-muted, #707070);
    font-weight: 600;
  }
  .wiki-page-app-kv dd {
    margin: 0;
    color: var(--color-text-primary, #333333);
    text-align: right;
  }

  .wiki-page-app-empty-state {
    display: flex;
    flex-direction: column;
    align-items: center;
    text-align: center;
    gap: 6px;
    padding: 20px 16px;
    border-radius: 10px;
    border: 1px dashed var(--color-border-default, #dddddd);
    background: var(--color-surface-sunken, #f8f9fa);
  }
  .wiki-page-app-empty-state-icon {
    font-size: 1.5rem;
    color: var(--color-text-muted, #707070);
  }
  .wiki-page-app-empty-state-title {
    font-size: 0.95rem;
    color: var(--color-text-primary, #333333);
  }
  .wiki-page-app-empty-state-desc {
    margin: 0;
    font-size: 0.84rem;
    color: var(--color-text-secondary, #666666);
  }
  .wiki-page-app-empty-state-action {
    margin-top: 6px;
  }

  /* ── wiki-core@7: SegmentedControl, Rating, Stepper, ChipSelect, WikiLink ── */
  .wiki-page-app-segmented-field,
  .wiki-page-app-rating-field,
  .wiki-page-app-stepper-field,
  .wiki-page-app-chips-field {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .wiki-page-app-segmented {
    display: inline-flex;
    flex-wrap: wrap;
    padding: 3px;
    border-radius: 8px;
    background: var(--color-surface-sunken, #f0f2f5);
    border: 1px solid var(--color-border-subtle, #e0e0e0);
    align-self: flex-start;
    gap: 2px;
  }
  .wiki-page-app-segmented-btn {
    padding: 5px 12px;
    border: none;
    border-radius: 6px;
    background: transparent;
    color: var(--color-text-secondary, #666666);
    font-size: 0.85rem;
    font-weight: 600;
    cursor: pointer;
  }
  .wiki-page-app-segmented-btn[data-active='true'] {
    background: var(--color-surface-elevated, #ffffff);
    color: var(--color-text-primary, #333333);
    box-shadow: 0 1px 2px rgba(0, 0, 0, 0.1);
  }
  .wiki-page-app-segmented-btn:disabled {
    opacity: 0.55;
    cursor: not-allowed;
  }

  .wiki-page-app-rating {
    display: inline-flex;
    align-items: center;
    gap: 4px;
  }
  .wiki-page-app-rating-btn {
    padding: 4px 7px;
    border: 1px solid transparent;
    border-radius: 6px;
    background: transparent;
    color: var(--color-text-muted, #707070);
    font-size: 1.2rem;
    line-height: 1;
    cursor: pointer;
  }
  .wiki-page-app-rating-btn[data-filled='true'] {
    color: var(--color-action-warning, #f0ad4e);
  }
  .wiki-page-app-rating[data-kind='heart'] .wiki-page-app-rating-btn[data-filled='true'] {
    color: var(--color-action-danger, #dc3545);
  }
  .wiki-page-app-rating[data-kind='scale'] .wiki-page-app-rating-btn {
    font-size: 0.85rem;
    font-weight: 600;
    border-color: var(--color-border-default, #dddddd);
    min-width: 28px;
  }
  .wiki-page-app-rating[data-kind='scale'] .wiki-page-app-rating-btn[data-filled='true'] {
    background: var(--color-action-confirm, #007bff);
    border-color: var(--color-action-confirm, #007bff);
    color: #ffffff;
  }
  .wiki-page-app-rating-btn:disabled {
    opacity: 0.55;
    cursor: not-allowed;
  }

  .wiki-page-app-stepper {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    align-self: flex-start;
  }
  .wiki-page-app-stepper-dec,
  .wiki-page-app-stepper-inc {
    width: 34px;
    height: 34px;
    border-radius: 8px;
    border: 1px solid var(--color-border-default, #dddddd);
    background: var(--color-action-secondary-bg, #ffffff);
    color: var(--color-text-primary, #333333);
    font-size: 1.1rem;
    font-weight: 700;
    cursor: pointer;
  }
  .wiki-page-app-stepper-dec:disabled,
  .wiki-page-app-stepper-inc:disabled {
    opacity: 0.45;
    cursor: not-allowed;
  }
  .wiki-page-app-stepper-value {
    min-width: 40px;
    text-align: center;
    font-size: 1rem;
    font-weight: 650;
    font-variant-numeric: tabular-nums;
    color: var(--color-text-primary, #333333);
  }

  .wiki-page-app-chips {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  .wiki-page-app-chip {
    padding: 5px 11px;
    border-radius: 999px;
    border: 1px solid var(--color-border-default, #dddddd);
    background: var(--color-action-secondary-bg, #ffffff);
    color: var(--color-text-secondary, #666666);
    font-size: 0.84rem;
    font-weight: 500;
    cursor: pointer;
  }
  .wiki-page-app-chip[data-active='true'] {
    background: var(--color-action-confirm, #007bff);
    border-color: var(--color-action-confirm, #007bff);
    color: #ffffff;
  }
  .wiki-page-app-chip:disabled {
    opacity: 0.55;
    cursor: not-allowed;
  }

  .wiki-page-app-wikilink {
    color: var(--color-action-confirm, #007bff);
    text-decoration: underline;
    font-weight: 500;
    align-self: flex-start;
  }
  .wiki-page-app-wikilink[data-variant='button'] {
    display: inline-block;
    padding: 8px 16px;
    border-radius: 8px;
    background: var(--color-action-confirm, #007bff);
    color: #ffffff;
    text-decoration: none;
    font-size: 0.9rem;
    font-weight: 600;
  }
  .wiki-page-app-wikilink[data-variant='secondary'] {
    display: inline-block;
    padding: 8px 16px;
    border-radius: 8px;
    background: var(--color-action-secondary-bg, #ffffff);
    color: var(--color-text-secondary, #666666);
    border: 1px solid var(--color-border-default, #dddddd);
    text-decoration: none;
    font-size: 0.9rem;
    font-weight: 600;
  }
  .wiki-page-app-wikilink-invalid {
    color: var(--color-text-muted, #707070);
  }

   @media (max-width: 520px) {
     .wiki-page-app-card {
       padding: 12px;
       border-radius: 8px;
     }
    /* Grids and spans collapse to one column on narrow screens. */
    .wiki-page-app-grid[data-cols],
    .wiki-page-app-grid {
      grid-template-columns: 1fr;
    }
    /* !important required: beats the inline grid-column: span n the Span
       component emits (inline style wins over normal author rules). */
    .wiki-page-app-span {
      grid-column: auto !important;
    }
     .wiki-page-app-stack[data-direction='horizontal']:not([data-wrap]):not([data-justify]) {
       flex-direction: column;
     }
     .wiki-page-app-stack[data-direction='horizontal']:not([data-wrap]):not([data-justify]):not([data-align]) {
       align-items: stretch;
     }
     .wiki-page-app-action-bar,
     .wiki-page-app-steps-actions {
       flex-direction: column-reverse;
       align-items: stretch;
     }
     .wiki-page-app-action-bar-primary,
     .wiki-page-app-action-bar-leading,
     .wiki-page-app-action-bar-secondary,
     .wiki-page-app-action-bar-destructive,
     .wiki-page-app-steps-actions-primary,
     .wiki-page-app-steps-actions-leading {
       margin-left: 0;
       width: 100%;
       flex-direction: column;
       align-items: stretch;
     }
     .wiki-page-app-action-bar .wiki-page-app-button,
     .wiki-page-app-steps-actions .wiki-page-app-button {
       align-self: stretch;
       width: 100%;
       text-align: center;
     }
  }
`;
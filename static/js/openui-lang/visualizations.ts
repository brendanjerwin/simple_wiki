/**
 * Pure inline-SVG data visualization renderers for `wiki-core@7` page apps:
 * - `Sparkline(values, label?, kind?)`
 * - `StreakCalendar(dates, weeks?, label?)`
 *
 * Self-contained, theme-aware via CSS custom properties, zero external assets.
 */
import { html, nothing, svg, type TemplateResult } from 'lit';

const ISO_DATE_RE = /^\d{4}-\d{2}-\d{2}$/;

/** Format a local Date as an ISO calendar date string `YYYY-MM-DD`. */
export function formatIsoDate(date: Date): string {
 const year = date.getFullYear();
 const month = String(date.getMonth() + 1).padStart(2, '0');
 const day = String(date.getDate()).padStart(2, '0');
 return `${year}-${month}-${day}`;
}

/**
 * Compute consecutive logged days ending at `anchorDate` (or yesterday if
 * today has not been logged yet).
 */
export function computeCurrentStreak(countsByDate: Map<string, number>, anchorDate: Date): number {
 const cursor = new Date(anchorDate.getFullYear(), anchorDate.getMonth(), anchorDate.getDate());
 const todayKey = formatIsoDate(cursor);
 if ((countsByDate.get(todayKey) ?? 0) === 0) {
  cursor.setDate(cursor.getDate() - 1);
 }
 let streak = 0;
 while ((countsByDate.get(formatIsoDate(cursor)) ?? 0) > 0) {
  streak += 1;
  cursor.setDate(cursor.getDate() - 1);
 }
 return streak;
}

function intensityLevel(count: number, maxCount: number): number {
 if (count <= 0) return 0;
 if (maxCount <= 1) return 4;
 const ratio = count / maxCount;
 if (ratio <= 0.25) return 1;
 if (ratio <= 0.5) return 2;
 if (ratio <= 0.75) return 3;
 return 4;
}

function renderSparklineBars(values: number[], widthPx: number, heightPx: number): TemplateResult {
 const max = Math.max(1e-9, ...values.map((v) => Math.abs(v)));
 const gapPx = 2;
 const barWidthPx = Math.max(2, (widthPx - gapPx * (values.length - 1)) / values.length);
 return html`<svg class="wiki-page-app-sparkline-svg" viewBox="0 0 ${widthPx} ${heightPx}" role="img" aria-label="Sparkline bar chart">
   ${values.map((val, i) => {
  const barHeightPx = Math.max(2, Math.round((Math.abs(val) / max) * (heightPx - 4)));
  const x = Math.round(i * (barWidthPx + gapPx) * 10) / 10;
  const y = heightPx - barHeightPx;
  return svg`<rect class="wiki-page-app-sparkline-bar" x="${x}" y="${y}" width="${Math.round(barWidthPx * 10) / 10}" height="${barHeightPx}" rx="1.5"><title>${val}</title></rect>`;
 })}
 </svg>`;
}

function renderSparklineLine(values: number[], widthPx: number, heightPx: number): TemplateResult {
 const padPx = 3;
 const plotW = widthPx - padPx * 2;
 const plotH = heightPx - padPx * 2;
 const minVal = Math.min(...values);
 const maxVal = Math.max(...values);
 const span = maxVal - minVal;
 const coords = values.map((val, i) => {
  const x = values.length === 1 ? widthPx / 2 : padPx + (i / (values.length - 1)) * plotW;
  const ratio = span === 0 ? 0.5 : (val - minVal) / span;
  const y = padPx + (1 - ratio) * plotH;
  return { x: Math.round(x * 10) / 10, y: Math.round(y * 10) / 10, val };
 });
 const points = coords.map((pt) => `${pt.x},${pt.y}`).join(' ');
 const last = coords[coords.length - 1];
 return html`<svg class="wiki-page-app-sparkline-svg" viewBox="0 0 ${widthPx} ${heightPx}" role="img" aria-label="Sparkline trend">
   <polyline class="wiki-page-app-sparkline-line" points="${points}" />
   ${last ? svg`<circle class="wiki-page-app-sparkline-dot" cx="${last.x}" cy="${last.y}" r="2.5"><title>${last.val}</title></circle>` : nothing}
 </svg>`;
}

/**
 * Render a compact inline sparkline (line or bar) with optional label and
 * latest-value readout.
 */
export function renderSparkline(values: number[], label?: string, kind?: 'line' | 'bar'): TemplateResult {
 const cleanValues = values.filter((v) => typeof v === 'number' && Number.isFinite(v));
 const sparkKind = kind === 'bar' ? 'bar' : 'line';
 const latest = cleanValues.length > 0 ? cleanValues[cleanValues.length - 1] : undefined;
 let graphic: TemplateResult;
 if (cleanValues.length === 0) {
  graphic = html`<span class="wiki-page-app-sparkline-empty">—</span>`;
 } else if (sparkKind === 'bar') {
  graphic = renderSparklineBars(cleanValues, 120, 32);
 } else {
  graphic = renderSparklineLine(cleanValues, 120, 32);
 }
 return html`<div class="wiki-page-app-sparkline" data-kind="${sparkKind}">
   ${typeof label === 'string' && label !== '' ? html`<span class="wiki-page-app-sparkline-label">${label}</span>` : nothing}
   ${graphic}
   ${latest !== undefined ? html`<span class="wiki-page-app-sparkline-value">${latest}</span>` : nothing}
 </div>`;
}

/**
 * Render a GitHub-style habit heatmap calendar for the past `weeks` weeks
 * (default 12, clamped 1..52) from an array of ISO `YYYY-MM-DD` date strings.
 */
export function renderStreakCalendar(
 dates: string[],
 weeks?: number,
 label?: string,
 anchorDate: Date = new Date(),
): TemplateResult {
 const weekCount = typeof weeks === 'number' && Number.isFinite(weeks)
  ? Math.min(52, Math.max(1, Math.floor(weeks)))
  : 12;
 const countsByDate = new Map<string, number>();
 for (const entry of dates) {
  if (typeof entry !== 'string') continue;
  const trimmed = entry.trim();
  if (!ISO_DATE_RE.test(trimmed)) continue;
  countsByDate.set(trimmed, (countsByDate.get(trimmed) ?? 0) + 1);
 }
 let maxCount = 0;
 let totalEntries = 0;
 for (const count of countsByDate.values()) {
  if (count > maxCount) maxCount = count;
  totalEntries += count;
 }
 const totalDays = weekCount * 7;
 const end = new Date(anchorDate.getFullYear(), anchorDate.getMonth(), anchorDate.getDate());
 const start = new Date(end);
 start.setDate(start.getDate() - (totalDays - 1));

 const cells: { date: string; count: number; level: number }[] = [];
 const cursor = new Date(start);
 for (let i = 0; i < totalDays; i++) {
  const iso = formatIsoDate(cursor);
  const count = countsByDate.get(iso) ?? 0;
  cells.push({ date: iso, count, level: intensityLevel(count, maxCount) });
  cursor.setDate(cursor.getDate() + 1);
 }

 const streak = computeCurrentStreak(countsByDate, end);

 return html`<div class="wiki-page-app-streak-calendar">
   <div class="wiki-page-app-streak-header">
     ${typeof label === 'string' && label !== '' ? html`<span class="wiki-page-app-streak-label">${label}</span>` : nothing}
     <span class="wiki-page-app-streak-summary">${streak}d streak · ${totalEntries} logged</span>
   </div>
   <div class="wiki-page-app-streak-grid" style="--streak-weeks:${weekCount}" role="grid" aria-label="${typeof label === 'string' && label !== '' ? label : 'Activity calendar'}">
     ${cells.map((cell) => html`<span
       class="wiki-page-app-streak-cell"
       data-level="${cell.level}"
       data-date="${cell.date}"
       title="${cell.date}: ${cell.count}"
     ></span>`)}
   </div>
 </div>`;
}

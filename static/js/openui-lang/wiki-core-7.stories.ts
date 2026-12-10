import type { Meta, StoryObj } from '@storybook/web-components-vite';
import { html } from 'lit';
import { renderWikiProgram } from './page-app-story-wrap.js';

/**
 * Stories for the wiki-core@7 components & actions: Stat, Sparkline,
 * StreakCalendar, Callout, KeyValue, EmptyState, SegmentedControl, Rating,
 * Stepper, ChipSelect, Stopwatch, IntervalTimer, WikiLink, and CopyButton.
 */
const METRICS_DASHBOARD = [
 '$streak = 14',
 'root = Card("Mobility Dashboard", Stack([kpis, trends, cal, note]))',
 'kpis = Grid([s1, s2], 2, "md")',
 's1 = Stat("Active Streak", $streak, "+3 days", "up", "best this month")',
 's2 = Stat("Weekly Holds", 28, "-2 vs last wk", "down", "goal: 30")',
 'trends = Grid([sp1, sp2], 2, "md")',
 'sp1 = Sparkline([15, 20, 20, 25, 30, 35, 35], "Hold sec", "line")',
 'sp2 = Sparkline([3, 4, 2, 5, 4, 6, 4], "Daily sets", "bar")',
 'cal = StreakCalendar(["2026-12-01", "2026-12-03", "2026-12-08", "2026-12-09", "2026-12-10"], 8, "Stretching log")',
 'note = Callout("Recovery reminder", "Leave 24 hours between eccentric loaded sessions.", "info")',
].join('\n');

const CONTROLS_AND_SUMMARY = [
 '$range = "30d"',
 '$score = 4',
 '$reps = 12',
 '$muscles = ["hamstring", "calves"]',
 'root = Card("Session Log", Stack([seg, rat, stp, chips, kv, links]))',
 'seg = SegmentedControl(["7d", "30d", "All"], $range, @Set($range, $value), "Window")',
 'rat = Rating($score, 5, @Set($score, $value), "Effort", "star")',
 'stp = Stepper($reps, @Set($reps, $value), 1, 50, 1, "Reps")',
 'chips = ChipSelect(["hamstring", "calves", "hips", "lower back"], $muscles, @Set($muscles, $value), "Areas")',
 'kv = KeyValue([["Routine", "Hamstring Mobility"], ["Target", "3 × 30s"], ["Last Run", "Today"]])',
 'links = Stack([WikiLink("hamstring_routine", "Open routine", "secondary"), CopyButton("Copy summary", "12 reps · 4/5 effort", "secondary")], "horizontal", "sm")',
].join('\n');

const TIMERS_AND_EMPTY = [
 '$phase = ""',
 'root = Card("Timers & Zero-State", Stack([it, sw, es]))',
 'it = IntervalTimer([{ label: "Left Hold", seconds: 30 }, { label: "Rest", seconds: 10 }, { label: "Right Hold", seconds: 30 }], false, @Set($phase, $value), @Notify("Routine complete!", "success"))',
 'sw = Stopwatch("Warm-up Timer")',
 'es = EmptyState("No saved splits yet", "Tap Lap during a stopwatch run to record splits.", "clock", Button("Notify ready", @Notify("Ready to go!", "info")))',
].join('\n');

const meta: Meta = {
 title: 'Components/WikiPageAppCore7',
 parameters: {
  layout: 'padded',
  docs: {
   description: {
    component: [
     'wiki-core@7 data, control, timer, and wiki-native components rendered through the REAL wiki library.',
     'Open the browser developer tools console to see the action logs.',
    ].join('\n'),
   },
  },
 },
};

export default meta;
type Story = StoryObj;

export const MetricsDashboard: Story = {
 name: 'Metrics (Stat, Sparkline, StreakCalendar, Callout)',
 render: () => html`${renderWikiProgram(METRICS_DASHBOARD)}`,
};

export const ControlsAndSummary: Story = {
 name: 'Controls (SegmentedControl, Rating, Stepper, ChipSelect, KeyValue, WikiLink, CopyButton)',
 render: () => html`${renderWikiProgram(CONTROLS_AND_SUMMARY)}`,
};

export const TimersAndEmptyState: Story = {
 name: 'Timers & EmptyState (IntervalTimer, Stopwatch, EmptyState)',
 render: () => html`${renderWikiProgram(TIMERS_AND_EMPTY)}`,
};

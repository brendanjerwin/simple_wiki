import type { Meta, StoryObj } from '@storybook/web-components-vite';
import { html } from 'lit';
import { renderWikiProgram } from './page-app-story-wrap.js';

/**
 * Stories for the wiki-core@5 ActionBar component and Steps per-step labels.
 * Each story parses a REAL OpenUI Lang program through the wiki library and
 * renders the resulting Lit template — mock data, never mock markup.
 */
const PRIMARY_ONLY_STEP_ONE = [
 '$step = 1',
 'root = Card("Step 1 — Warm-up", [body, bar])',
 'body = Text("Spend 2 minutes loosening hips and ankles before leg swings.")',
 'bar = ActionBar(nextBtn)',
 'nextBtn = Button("Next → Leg Swings", @Set($step, 2))',
].join('\n');

const BACK_AND_PRIMARY = [
 '$step = 2',
 'root = Card("Step 2 — Leg Swings", [body, bar])',
 'body = Text("10 controlled front-to-back swings per leg.")',
 'bar = ActionBar(nextBtn, backBtn)',
 'backBtn = Button("Back", @Set($step, 1), "ghost")',
 'nextBtn = Button("Next → Hamstring Hold", @Set($step, 3))',
].join('\n');

const WITH_DESTRUCTIVE_ISOLATED = [
 '$step = 4',
 'root = Card("Step 4 — Forward Bend", [body, bar])',
 'body = Text("Relax shoulders and hinge at the hips for 30 seconds.")',
 'bar = ActionBar(finishBtn, backBtn, resetBtn)',
 'finishBtn = Button("✓ Finish routine", @Set($step, 1))',
 'backBtn = Button("Back", @Set($step, 3), "ghost")',
 'resetBtn = Button("Reset routine", @Set($step, 1), "danger")',
].join('\n');

const DISAMBIGUATION_EXAMPLE = [
 '$step = 3',
 '$holds = 0',
 'root = Card("Step 3 — Hamstring Hold", [status, logBtn, bar])',
 'status = Text("Holds logged: " + $holds, "caption")',
 'logBtn = Button("Log hold (no timer)", @Set($holds, $holds + 1), "secondary")',
 'bar = ActionBar(nextBtn, backBtn)',
 'backBtn = Button("Back", @Set($step, 2), "ghost")',
 'nextBtn = Button("Next → Forward Bend", @Set($step, 4))',
].join('\n');

const STEPS_WITH_LABELS = [
 '$i = 2',
 'root = Card("Hamstring Routine", [steps])',
 'steps = Steps($i, 4, @Set($i, $i - 1), @Set($i, $i + 1), "Daily mobility", ["Warm-up", "Leg Swings", "Hamstring Hold", "Forward Bend"])',
].join('\n');

const meta: Meta = {
 title: 'Components/WikiPageAppActionBar',
 parameters: {
  layout: 'padded',
  docs: {
   description: {
    component: [
     'wiki-core@5 `ActionBar` and `Steps` per-step labels rendered through the REAL wiki library',
     '(real parse via createParser + renderNode — mock data only, never mock markup).',
     '',
     '- `ActionBar(primary, secondary?, destructive?)` — canonical card/wizard footer: right-aligns',
     '  the single primary CTA (even when `secondary` is omitted on step 1), left-aligns secondary',
     '  navigation (`Back`, `Cancel`), and visually isolates destructive actions (`Reset`, `Delete`)',
     '  on the far left away from the primary CTA.',
     '- `Steps(current, total, onBack?, onNext?, label?, stepLabels?)` — aligns Back left and',
     '  Next/Finish right, and previews the current and next step names when `stepLabels` is provided.',
     'Open the browser developer tools console to see the action logs.',
    ].join('\n'),
   },
  },
 },
};

export default meta;
type Story = StoryObj;

export const PrimaryOnlyStepOne: Story = {
 name: 'Step 1 (primary only, pinned right)',
 render: () => html`${renderWikiProgram(PRIMARY_ONLY_STEP_ONE)}`,
 parameters: {
  docs: {
   description: { story: 'With no Back button on step 1, ActionBar still pins the primary CTA to the right edge — no empty ghost button spacer needed.' },
  },
 },
};

export const BackAndPrimary: Story = {
 name: 'Step 2 (Back left, Primary right)',
 render: () => html`${renderWikiProgram(BACK_AND_PRIMARY)}`,
 parameters: {
  docs: {
   description: { story: 'Canonical step footer: ghost Back on the leading edge, primary Next on the trailing edge.' },
  },
 },
};

export const WithDestructiveIsolated: Story = {
 name: 'Destructive isolated from Primary',
 render: () => html`${renderWikiProgram(WITH_DESTRUCTIVE_ISOLATED)}`,
 parameters: {
  docs: {
   description: { story: 'Destructive Reset button sits on the far left, separated from secondary and never adjacent to the primary Finish CTA.' },
  },
 },
};

export const DisambiguationPattern: Story = {
 name: 'Item action vs step-advance primary',
 render: () => html`${renderWikiProgram(DISAMBIGUATION_EXAMPLE)}`,
 parameters: {
  docs: {
   description: { story: 'Two distinct actions without competing "Done" labels: inline secondary "Log hold (no timer)" in the card body vs single primary "Next → Forward Bend" in ActionBar.' },
  },
 },
};

export const StepsWithLabels: Story = {
 name: 'Steps with stepLabels',
 render: () => html`${renderWikiProgram(STEPS_WITH_LABELS)}`,
 parameters: {
  docs: {
   description: { story: 'Steps with the optional 6th positional stepLabels array: indicator shows the current step name and the right-aligned Next button previews the next step.' },
  },
 },
};

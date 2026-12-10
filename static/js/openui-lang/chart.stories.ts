import type { Meta, StoryObj } from '@storybook/web-components-vite';
import { html } from 'lit';
import { renderWikiProgram } from './page-app-story-wrap.js';

/**
 * Stories for the wiki-core@6 Chart SVG renderers (bar, line, pie) and
 * reactive disabled controls. Every story parses a REAL OpenUI Lang program
 * through the wiki library — mock data, never mock markup.
 */
const BAR_CHART = [
 'root = Card("Weekly Sets", [c])',
 'c = Chart("bar", "Sets per day", ["Mon", "Tue", "Wed", "Thu", "Fri"], [3, 5, 4, 6, 2])',
].join('\n');

const LINE_CHART = [
 'root = Card("Hold Duration Trend", [c])',
 'c = Chart("line", "Seconds held", ["W1", "W2", "W3", "W4", "W5", "W6"], [20, 25, 25, 35, 40, 45])',
].join('\n');

const PIE_CHART = [
 'root = Card("Routine Breakdown", [c])',
 'c = Chart("pie", "Minutes per phase", ["Warm-up", "Holds", "Strength", "Cooldown"], [5, 15, 20, 10])',
].join('\n');

const DISABLED_CONTROLS = [
 '$locked = true',
 '$name = "Hamstring routine"',
 '$notes = "Read-only archived session"',
 'root = Card("Locked Form", Stack([inp, ta, btn]))',
 'inp = Input("Title", $name, @Set($name, $value), "", $locked)',
 'ta = Textarea("Notes", "", 2, $notes, @Set($notes, $value), $locked)',
 'btn = Button("Save changes", @Set($locked, false), "primary", $locked)',
].join('\n');

const meta: Meta = {
 title: 'Components/WikiPageAppChart',
 parameters: {
  layout: 'padded',
  docs: {
   description: {
    component: [
     'wiki-core@6 `Chart` (bar, inline SVG line, inline SVG donut/pie) and reactive `disabled` controls',
     'rendered through the REAL wiki library (real parse via createParser + renderNode).',
    ].join('\n'),
   },
  },
 },
};

export default meta;
type Story = StoryObj;

export const BarChart: Story = {
 name: 'Bar chart',
 render: () => html`${renderWikiProgram(BAR_CHART)}`,
};

export const LineChart: Story = {
 name: 'Line chart (inline SVG)',
 render: () => html`${renderWikiProgram(LINE_CHART)}`,
};

export const PieChart: Story = {
 name: 'Pie / donut chart (inline SVG)',
 render: () => html`${renderWikiProgram(PIE_CHART)}`,
};

export const DisabledControls: Story = {
 name: 'Disabled interactive controls',
 render: () => html`${renderWikiProgram(DISABLED_CONTROLS)}`,
};

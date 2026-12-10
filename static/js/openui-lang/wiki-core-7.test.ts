/**
 * Unit and renderer tests for the `wiki-core@7` component & action additions:
 * Stat, Sparkline, StreakCalendar, Callout, KeyValue, EmptyState,
 * SegmentedControl, Rating, Stepper, ChipSelect, Stopwatch, IntervalTimer,
 * WikiLink, CopyButton, Toast auto-dismiss, and @Copy/@Speak/@Notify actions.
 */
import { expect, fixture } from '@open-wc/testing';
import sinon from 'sinon';
import { createParser } from '@openuidev/lang-core';
import {
 generateWikiPageAppRenderer,
 PAGE_APP_ACTION_EVENT,
} from './renderer.js';
import {
 wikiLibrary,
 WIKI_LIBRARY_VERSION,
 WIKI_ROOT_COMPONENT,
 type PageAppActionEventDetail,
} from './library.js';
import type { WikiPageAppIntervalTimer, WikiPageAppStopwatch } from './timers.js';

const NEW_COMPONENT_NAMES = [
 'Stat',
 'Sparkline',
 'StreakCalendar',
 'Callout',
 'KeyValue',
 'EmptyState',
 'SegmentedControl',
 'Rating',
 'Stepper',
 'ChipSelect',
 'Stopwatch',
 'IntervalTimer',
 'WikiLink',
 'CopyButton',
] as const;

describe('wiki-core@7 catalog & actions', () => {
 let parser: ReturnType<typeof createParser>;

 beforeEach(() => {
  parser = createParser(wikiLibrary.toJSONSchema(), WIKI_ROOT_COMPONENT);
 });

 it('should register all 14 new components in wikiLibrary', () => {
  const names = Object.keys(wikiLibrary.components);
  for (const name of NEW_COMPONENT_NAMES) {
   expect(names, name).to.include(name);
  }
 });

 it('should register Copy, Speak, and Notify library actions', () => {
  const actions = Object.keys(wikiLibrary.actions ?? {});
  expect(actions).to.include('Copy');
  expect(actions).to.include('Speak');
  expect(actions).to.include('Notify');
 });

 describe('when parsing @Copy, @Speak, and @Notify inside Action([...])', () => {
  let result: ReturnType<ReturnType<typeof createParser>['parse']>;

  beforeEach(() => {
   result = parser.parse([
    'root = Card("Actions", [b])',
    'b = Button("Run", Action([@Copy("hello"), @Speak("Switch legs", 1.1), @Notify("Saved!", "success")]))',
   ].join('\n'));
  });

  it('should parse with zero errors', () => {
   expect(result.meta.errors).to.deep.equal([]);
  });
 });
});

describe('wiki-core@7 data & display components', () => {
 let runtime: ReturnType<typeof generateWikiPageAppRenderer>;

 beforeEach(() => {
  runtime = generateWikiPageAppRenderer(null, {
   setState: () => {},
   toAssistant: () => {},
   openUrl: () => {},
   rerun: () => {},
  });
 });

 describe('when rendering Stat', () => {
  let el: HTMLElement;
  let errors: ReturnType<typeof runtime.render>['errors'];

  beforeEach(async () => {
   const rendered = runtime.render([
    '$streak = 14',
    'root = Card("KPI", [st])',
    'st = Stat("Active streak", $streak, "+3 days", "up", "best this month")',
   ].join('\n'), {});
   errors = rendered.errors;
   el = await fixture<HTMLElement>(rendered.template as never);
  });

  it('should have no parse errors', () => {
   expect(errors).to.deep.equal([]);
  });

  it('should render value, delta with trend, and caption', () => {
   expect(el.querySelector('.wiki-page-app-stat-value')?.textContent?.trim()).to.equal('14');
   const delta = el.querySelector('.wiki-page-app-stat-delta');
   expect(delta?.textContent?.trim()).to.equal('+3 days');
   expect(delta?.getAttribute('data-trend')).to.equal('up');
   expect(el.querySelector('.wiki-page-app-stat-caption')?.textContent?.trim()).to.equal('best this month');
  });
 });

 describe('when rendering Sparkline', () => {
  let el: HTMLElement;
  let errors: ReturnType<typeof runtime.render>['errors'];

  beforeEach(async () => {
   const rendered = runtime.render([
    'root = Card("Trends", Stack([s1, s2]))',
    's1 = Sparkline([10, 14, 12, 18], "Reps", "line")',
    's2 = Sparkline([2, 4, 3], "Sets", "bar")',
   ].join('\n'), {});
   errors = rendered.errors;
   el = await fixture<HTMLElement>(rendered.template as never);
  });

  it('should have no parse errors', () => {
   expect(errors).to.deep.equal([]);
  });

  it('should render both line polyline and bar rects', () => {
   expect(el.querySelector('svg.wiki-page-app-sparkline-svg polyline.wiki-page-app-sparkline-line')).to.exist;
   expect(el.querySelectorAll('svg.wiki-page-app-sparkline-svg rect.wiki-page-app-sparkline-bar')).to.have.lengthOf(3);
  });
 });

 describe('when rendering StreakCalendar', () => {
  let el: HTMLElement;
  let errors: ReturnType<typeof runtime.render>['errors'];

  beforeEach(async () => {
   const rendered = runtime.render([
    'root = Card("Habits", [cal])',
    'cal = StreakCalendar(["2026-12-09", "2026-12-10"], 4, "Stretching")',
   ].join('\n'), {});
   errors = rendered.errors;
   el = await fixture<HTMLElement>(rendered.template as never);
  });

  it('should have no parse errors', () => {
   expect(errors).to.deep.equal([]);
  });

  it('should render 28 day cells for 4 weeks', () => {
   expect(el.querySelectorAll('.wiki-page-app-streak-cell')).to.have.lengthOf(28);
  });
 });

 describe('when rendering Callout, KeyValue, and EmptyState', () => {
  let el: HTMLElement;
  let errors: ReturnType<typeof runtime.render>['errors'];

  beforeEach(async () => {
   const rendered = runtime.render([
    'root = Card("Info", Stack([co, kv, es]))',
    'co = Callout("Rest day", "Take 24h before heavy loads", "warning")',
    'kv = KeyValue([["Prep", "10 min"], ["Cook", "25 min"]])',
    'es = EmptyState("No sessions yet", "Log your first hold to begin", "flame", Button("Start"))',
   ].join('\n'), {});
   errors = rendered.errors;
   el = await fixture<HTMLElement>(rendered.template as never);
  });

  it('should have no parse errors', () => {
   expect(errors).to.deep.equal([]);
  });

  it('should render Callout with kind attribute', () => {
   const callout = el.querySelector('.wiki-page-app-callout');
   expect(callout?.getAttribute('data-kind')).to.equal('warning');
   expect(callout?.textContent).to.include('Rest day');
  });

  it('should render KeyValue dt/dd pairs', () => {
   expect(el.querySelectorAll('.wiki-page-app-kv dt')).to.have.lengthOf(2);
   expect(el.querySelectorAll('.wiki-page-app-kv dd')).to.have.lengthOf(2);
  });

  it('should render EmptyState with icon and action button', () => {
   expect(el.querySelector('.wiki-page-app-empty-state .wiki-page-app-icon')).to.exist;
   expect(el.querySelector('.wiki-page-app-empty-state button.wiki-page-app-button')?.textContent?.trim()).to.equal('Start');
  });
 });
});

describe('wiki-core@7 interactive controls and wiki-native components', () => {
 let runtime: ReturnType<typeof generateWikiPageAppRenderer>;

 beforeEach(() => {
  runtime = generateWikiPageAppRenderer(null, {
   setState: () => {},
   toAssistant: () => {},
   openUrl: () => {},
   rerun: () => {},
  });
 });

 describe('when interacting with SegmentedControl, Rating, Stepper, and ChipSelect', () => {
  let el: HTMLElement;
  let dispatched: PageAppActionEventDetail[];

  beforeEach(async () => {
   dispatched = [];
   const rendered = runtime.render([
    '$range = "7d"',
    '$stars = 3',
    '$reps = 10',
    '$tags = ["hamstring"]',
    'root = Card("Controls", Stack([seg, rat, stp, chips]))',
    'seg = SegmentedControl(["7d", "30d", "All"], $range, @Set($range, $value), "Window")',
    'rat = Rating($stars, 5, @Set($stars, $value), "Difficulty", "star")',
    'stp = Stepper($reps, @Set($reps, $value), 0, 20, 2, "Reps")',
    'chips = ChipSelect(["hamstring", "calves", "hips"], $tags, @Set($tags, $value), "Muscles")',
   ].join('\n'), {});
   expect(rendered.errors).to.deep.equal([]);
   el = await fixture<HTMLElement>(rendered.template as never);
   el.addEventListener(PAGE_APP_ACTION_EVENT, (event) => {
    dispatched.push((event as CustomEvent<PageAppActionEventDetail>).detail);
   });
  });

  it('should dispatch the clicked option from SegmentedControl', () => {
   const buttons = el.querySelectorAll<HTMLButtonElement>('.wiki-page-app-segmented-btn');
   buttons[1]?.click();
   expect(dispatched[0]?.value).to.equal('30d');
  });

  it('should dispatch the clicked numeric rating from Rating', () => {
   const stars = el.querySelectorAll<HTMLButtonElement>('.wiki-page-app-rating-btn');
   stars[3]?.click();
   expect(dispatched[0]?.value).to.equal(4);
  });

  it('should dispatch incremented value from Stepper plus button', () => {
   const inc = el.querySelector<HTMLButtonElement>('.wiki-page-app-stepper-inc');
   inc?.click();
   expect(dispatched[0]?.value).to.equal(12);
  });

  it('should toggle array membership on ChipSelect click', () => {
   const chipBtns = el.querySelectorAll<HTMLButtonElement>('.wiki-page-app-chip');
   chipBtns[1]?.click();
   expect(dispatched[0]?.value).to.deep.equal(['hamstring', 'calves']);
  });
 });

 describe('when rendering WikiLink', () => {
  let el: HTMLElement;

  beforeEach(async () => {
   const rendered = runtime.render([
    'root = Card("Links", Stack([safe, unsafe]))',
    'safe = WikiLink("hamstring_routine", "Open routine", "button")',
    'unsafe = WikiLink("javascript:alert(1)", "Bad")',
   ].join('\n'), {});
   expect(rendered.errors).to.deep.equal([]);
   el = await fixture<HTMLElement>(rendered.template as never);
  });

  it('should render a safe in-app href for a valid page identifier', () => {
   const link = el.querySelector<HTMLAnchorElement>('a.wiki-page-app-wikilink');
   expect(link?.getAttribute('href')).to.equal('/hamstring_routine/view');
   expect(link?.textContent?.trim()).to.equal('Open routine');
  });

  it('should refuse unsafe page identifiers and render plain text instead of an anchor', () => {
   expect(el.querySelectorAll('a.wiki-page-app-wikilink')).to.have.lengthOf(1);
  });
 });

 describe('when using Stopwatch and IntervalTimer with fake timers', () => {
  let clock: sinon.SinonFakeTimers;

  beforeEach(() => {
   clock = sinon.useFakeTimers({
    now: 1_700_000_000_000,
    toFake: ['Date', 'setInterval', 'clearInterval', 'setTimeout', 'clearTimeout'],
   });
  });

  afterEach(() => {
   clock.restore();
  });

  describe('when starting Stopwatch and recording a lap after 3 seconds', () => {
   let el: HTMLElement;
   let dispatched: PageAppActionEventDetail[];

   beforeEach(async () => {
    dispatched = [];
    const rendered = runtime.render([
     '$lastLap = 0',
     'root = Card("Watch", [sw])',
     'sw = Stopwatch("Workout", true, @Set($lastLap, $value))',
    ].join('\n'), {});
    expect(rendered.errors).to.deep.equal([]);
    el = await fixture<HTMLElement>(rendered.template as never);
    el.addEventListener(PAGE_APP_ACTION_EVENT, (event) => {
     dispatched.push((event as CustomEvent<PageAppActionEventDetail>).detail);
    });
    const sw = el.querySelector<WikiPageAppStopwatch>('wiki-page-app-stopwatch')!;
    await sw.updateComplete;
    await clock.tickAsync(3000);
    await sw.updateComplete;
    const lapBtn = Array.from(sw.shadowRoot?.querySelectorAll('button') ?? []).find((b) => b.textContent?.trim() === 'Lap');
    lapBtn?.click();
    await sw.updateComplete;
   });

   it('should advance elapsed readout to 0:03 and dispatch lap value 3', () => {
    const sw = el.querySelector<WikiPageAppStopwatch>('wiki-page-app-stopwatch')!;
    expect(sw.shadowRoot?.querySelector('.readout')?.textContent?.trim()).to.equal('0:03');
    expect(dispatched).to.have.lengthOf(1);
    expect(dispatched[0]?.value).to.equal(3);
   });
  });

  describe('when IntervalTimer advances through two short phases', () => {
   let el: HTMLElement;
   let dispatched: PageAppActionEventDetail[];

   beforeEach(async () => {
    dispatched = [];
    const rendered = runtime.render([
     '$phase = ""',
     '$done = false',
     'root = Card("Intervals", [it])',
     'it = IntervalTimer([{ label: "Hold", seconds: 2 }, { label: "Rest", seconds: 2 }], true, @Set($phase, $value), @Set($done, true))',
    ].join('\n'), {});
    expect(rendered.errors).to.deep.equal([]);
    el = await fixture<HTMLElement>(rendered.template as never);
    el.addEventListener(PAGE_APP_ACTION_EVENT, (event) => {
     dispatched.push((event as CustomEvent<PageAppActionEventDetail>).detail);
    });
    const timer = el.querySelector<WikiPageAppIntervalTimer>('wiki-page-app-interval-timer')!;
    await timer.updateComplete;
    await clock.tickAsync(2250);
    await timer.updateComplete;
    await clock.tickAsync(2250);
    await timer.updateComplete;
   });

   it('should fire onPhaseComplete for each phase and onComplete at the end', () => {
    expect(dispatched.map((d) => d.value)).to.deep.equal(['Hold', 'Rest', undefined]);
    const timer = el.querySelector<WikiPageAppIntervalTimer>('wiki-page-app-interval-timer')!;
    expect(timer.shadowRoot?.querySelector('.phase-name')?.textContent?.trim()).to.equal('Complete');
   });
  });

  describe('when Toast has a durationMs auto-dismiss timer', () => {
   let dispatched: PageAppActionEventDetail[];

   beforeEach(async () => {
    dispatched = [];
    const rendered = runtime.render([
     '$vis = true',
     'root = Card("Notice", [t])',
     't = Toast("Saved!", $vis, "success", @Set($vis, false), 2000)',
    ].join('\n'), {});
    expect(rendered.errors).to.deep.equal([]);
    const el = await fixture<HTMLElement>(rendered.template as never);
    el.addEventListener(PAGE_APP_ACTION_EVENT, (event) => {
     dispatched.push((event as CustomEvent<PageAppActionEventDetail>).detail);
    });
    await clock.tickAsync(2100);
   });

   it('should dispatch onDismiss automatically after durationMs', () => {
    expect(dispatched).to.have.lengthOf(1);
    expect(dispatched[0]?.plan?.steps).to.have.lengthOf(1);
   });
  });
 });
});

describe('WIKI_LIBRARY_VERSION', () => {
 it('should equal wiki-core@7', () => {
  expect(WIKI_LIBRARY_VERSION).to.equal('wiki-core@7');
 });
});

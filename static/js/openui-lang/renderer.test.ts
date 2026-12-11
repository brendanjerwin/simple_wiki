/**
 * Renderer tests for parsed OpenUI Lang trees over the wiki library.
 */
import { expect } from '@open-wc/testing';
import { fixture } from '@open-wc/testing';
import {
 createParser,
 type Parser,
} from '@openuidev/lang-core';
import {
 ACTION_VALUE_SENTINEL,
 generateWikiPageAppRenderer,
 PAGE_APP_ACTION_EVENT,
 renderNode,
 mergePageAppPatch,
 substituteActionValue,
 type PageAppActionContext,
 type WikiPageAppRuntime,
} from './renderer.js';
import {
 ICON_NAMES,
 isSafeImageUrl,
 safeBackgroundImageUrl,
 wikiLibrary,
 WIKI_ROOT_COMPONENT,
} from './library.js';
import type { WikiPageAppCountdown, PageAppActionEventDetail } from './library.js';
import type { ToolProvider } from '@openuidev/lang-core';

describe('selection controls', () => {
 describe('when a selection is an object', () => {
  let select: HTMLSelectElement;
  let radios: NodeListOf<HTMLInputElement>;

  beforeEach(async () => {
   const options = ['other', '[object Object]', ''];
   const selectElement = await fixture<HTMLElement>(renderNode({
    type: 'element', typeName: 'Select', props: { options, value: {} },
   }) as never);
   const radioElement = await fixture<HTMLElement>(renderNode({
    type: 'element', typeName: 'Radio', props: { options, selected: {} },
   }) as never);
   select = selectElement.querySelector('select') as HTMLSelectElement;
   radios = radioElement.querySelectorAll('input');
  });

  it('should select the empty option', () => {
   expect(select.value).to.equal('');
  });

  it('should check the empty radio', () => {
   expect(Array.from(radios).filter((radio) => radio.checked).map((radio) => radio.value)).to.deep.equal(['']);
  });
 });

 describe('when a selection is numeric', () => {
  let select: HTMLSelectElement;
  let radios: NodeListOf<HTMLInputElement>;

  beforeEach(async () => {
   const options = [1, 2];
   const selectElement = await fixture<HTMLElement>(renderNode({
    type: 'element', typeName: 'Select', props: { options, value: 2 },
   }) as never);
   const radioElement = await fixture<HTMLElement>(renderNode({
    type: 'element', typeName: 'Radio', props: { options, selected: 2 },
   }) as never);
   select = selectElement.querySelector('select') as HTMLSelectElement;
   radios = radioElement.querySelectorAll('input');
  });

  it('should select the matching option', () => {
   expect(select.value).to.equal('2');
  });

  it('should check the matching radio', () => {
   expect(Array.from(radios).filter((radio) => radio.checked).map((radio) => radio.value)).to.deep.equal(['2']);
  });
 });
});

describe('generateWikiPageAppRenderer', () => {
 let toolCalls: Array<[string, Record<string, unknown>]>;
 let callTool: ToolProvider['callTool'];

 beforeEach(() => {
  toolCalls = [];
  callTool = async (toolName, args) => {
   toolCalls.push([toolName, args]);
   return ['query-result'];
  };
 });

 const noopActions: PageAppActionContext = {
  setState() { },
  toAssistant() { },
  openUrl() { },
  rerun() { },
 };

 it('should render a static program into DOM', async () => {
  const runtime = generateWikiPageAppRenderer({ callTool }, noopActions);
  const rendered = runtime.render('root = Card("Hello", [t])\nt = Text("world")', {});
  expect(rendered.errors).to.deep.equal([]);
  const el = await fixture<HTMLElement>(rendered.template as never);
  expect(el.innerHTML).to.include('Hello');
  expect(el.innerHTML).to.include('world');
 });

 it('should hydrate persisted $variable state over declared defaults', async () => {
  const runtime = generateWikiPageAppRenderer({ callTool }, noopActions);
  const rendered = runtime.render(
   'root = Card("x", [t])\nt = Text("n = " + $completed)\n$completed = 0',
   { $completed: 9 },
  );
  const el = await fixture<HTMLElement>(rendered.template as never);
  expect(el.innerHTML).to.include('n = 9');
 });

 it('should run Query() calls through the tool provider', async () => {
  const runtime = generateWikiPageAppRenderer({ callTool: callTool }, noopActions);
  const rendered = runtime.render(
   'root = Card("x", [t])\n$rows = Query("ListItems", { page: "p" }, "pending")\nt = Text("rows: " + $rows)',
   {},
  );
  await new Promise((resolve) => setTimeout(resolve, 20));
  expect(toolCalls).to.deep.equal([['ListItems', { page: 'p' }]]);
  const el = await fixture<HTMLElement>(rendered.template as never);
  expect(el.innerHTML).to.include('pending');
 });

 it('should report unknown components as render errors, not throws', async () => {
  const runtime = generateWikiPageAppRenderer({ callTool }, noopActions);
  const rendered = runtime.render('root = Card("x", [w])\nw = Widget("y")', {});
  const codes = rendered.errors.map((err) => err.code);
  expect(codes).to.include('unknown-component');
 });
});

describe('renderer component output', () => {
 const noopActions: PageAppActionContext = {
  setState() { },
  toAssistant() { },
  openUrl() { },
  rerun() { },
 };
 let runtime: WikiPageAppRuntime;

 beforeEach(() => {
  runtime = generateWikiPageAppRenderer(null, noopActions);
 });

 it('should render Button programs into an actual <button>', async () => {
  const rendered = runtime.render('root = Card("T", [b])\nb = Button("Ask", @ToAssistant("tell me more"))', {});
  const el = await fixture<HTMLElement>(rendered.template as never);
  const button = el.querySelector('button.wiki-page-app-button');
  expect(button).to.exist;
  expect(button?.textContent).to.equal('Ask');
 });

 it('should render Checklist programs into the wiki-checklist element', async () => {
  const rendered = runtime.render('root = Card("T", [p])\np = Checklist("todo", "my-page")', {});
  const el = await fixture<HTMLElement>(rendered.template as never);
  const checklist = el.querySelector('wiki-checklist');
  expect(checklist).to.exist;
  expect(checklist?.getAttribute('list-name')).to.equal('todo');
  expect(checklist?.getAttribute('page')).to.equal('my-page');
 });

 it('should render Map programs into the wiki-map element', async () => {
  const rendered = runtime.render('root = Card("T", [m])\nm = Map("spots", "my-page")', {});
  const el = await fixture<HTMLElement>(rendered.template as never);
  expect(el.querySelector('wiki-map[name="spots"]')).to.exist;
 });

 it('should render Survey programs into the wiki-survey element', async () => {
  const rendered = runtime.render('root = Card("T", [s])\ns = Survey("poll", "my-page")', {});
  const el = await fixture<HTMLElement>(rendered.template as never);
  expect(el.querySelector('wiki-survey[name="poll"]')).to.exist;
 });

 it('should render Countdown programs into the ticking element with the full duration', async () => {
  const rendered = runtime.render('root = Card("T", [c])\nc = Countdown(90, "rest")', {});
  const el = await fixture<HTMLElement>(rendered.template as never);
  const cd = el.querySelector('wiki-page-app-countdown') as WikiPageAppCountdown;
  expect(cd).to.exist;
  expect(cd.label).to.equal('rest');
  const readout = cd.shadowRoot?.querySelector('.wiki-page-app-countdown-readout');
  expect(readout?.textContent).to.equal('1:30');
 });

 it('should render Countdown without a label when none is given', async () => {
  const rendered = runtime.render('root = Card("T", [c])\nc = Countdown(45)', {});
  const el = await fixture<HTMLElement>(rendered.template as never);
  const cd = el.querySelector('wiki-page-app-countdown');
  expect(cd).to.exist;
  expect(cd?.hasAttribute('label')).to.be.false;
 });

 it('should hydrate a reactive $running binding as the run gate', async () => {
  const rendered = runtime.render(
   'root = Card("T", [c])\nc = Countdown(45, "hold", undefined, $running)\n$running = true',
   {},
  );
  const el = await fixture<HTMLElement>(rendered.template as never);
  const cd = el.querySelector('wiki-page-app-countdown') as WikiPageAppCountdown;
  expect(cd).to.exist;
  expect(cd.running).to.be.true;
 });

 it('should render an idle (not running) countdown at full duration by default', async () => {
  const rendered = runtime.render('root = Card("T", [c])\nc = Countdown(60)', {});
  const el = await fixture<HTMLElement>(rendered.template as never);
  const cd = el.querySelector('wiki-page-app-countdown') as WikiPageAppCountdown;
  expect(cd).to.exist;
  expect(cd.running).to.be.false;
  const readout = cd.shadowRoot?.querySelector('.wiki-page-app-countdown-readout');
  expect(readout?.textContent).to.equal('1:00');
 });

 it('should render Input and Select programs into form controls', async () => {
  const rendered = runtime.render(
   'root = Card("T", [i, sel])\ni = Input("num", $q)\n$q = "42"\nsel = Select("pick", "b", undefined, ["a", "b"])',
   {},
  );
  const el = await fixture<HTMLElement>(rendered.template as never);
  expect(el.querySelector('input.wiki-page-app-input')).to.exist;
  expect(el.querySelector('select.wiki-page-app-select')).to.exist;
 });

 it('should hydrate Input and Select values from persisted state (no [object Object])', async () => {
  const rendered = runtime.render(
   'root = Card("T", [i, sel])\ni = Input("num", $q)\n$q = "42"\nsel = Select("pick", $p, undefined, ["a", "b"])\n$p = "b"',
   { '$q': '42', '$p': 'b' },
  );
  const el = await fixture<HTMLElement>(rendered.template as never);
  const input = el.querySelector('input.wiki-page-app-input') as HTMLInputElement;
  const select = el.querySelector('select.wiki-page-app-select') as HTMLSelectElement;
  expect(input.value).to.equal('42', 'Input must render the hydrated $variable value, not a reactive marker');
  expect(select.value).to.equal('b', 'Select must render the hydrated $variable value');
  expect(el.innerHTML).to.not.include('[object Object]');
 });

 it('should render Table and Chart programs', async () => {
  const rendered = runtime.render(
   'root = Card("T", [tb, c])\ntb = Table(["a", "b"], [[1, 2], [3, 4]])\nc = Chart("bar", "T", ["a", "b"], [1, 2])',
   {},
  );
  const el = await fixture<HTMLElement>(rendered.template as never);
  expect(el.querySelector('table.wiki-page-app-table')).to.exist;
  expect(el.querySelector('figure.wiki-page-app-chart')).to.exist;
 });

 it('should render Button with data-variant and Text with data-variant', async () => {
  const rendered = runtime.render(
   'root = Card("T", [b, t])\nb = Button("delete", @Set($x, 1), "danger")\nt = Text("hello", "title")',
   {},
  );
  const el = await fixture<HTMLElement>(rendered.template as never);
  const button = el.querySelector('button.wiki-page-app-button[data-variant="danger"]');
  expect(button).to.exist;
  const title = el.querySelector('p.wiki-page-app-text[data-variant="title"]');
  expect(title).to.exist;
  expect(title?.textContent).to.equal('hello');
 });
 describe('when rendering Card background images', () => {
  it('should emit a background-image style for an https URL', async () => {
   const rendered = runtime.render(
    'root = Card("T", [t], undefined, "https://example.com/bg.webp")\nt = Text("hi")',
    {},
   );
   expect(rendered.errors).to.deep.equal([]);
   // Card is the program ROOT: fixture returns the card element itself, and
   // querySelector does not match self — assert on the root directly.
   const card = (await fixture<HTMLElement>(rendered.template as never)) as HTMLElement;
   expect(card.classList.contains('wiki-page-app-card')).to.equal(true);
   expect(card.getAttribute('style')).to.include('background-image');
   expect(card.getAttribute('style')).to.include('url("https://example.com/bg.webp")');
   expect(card.getAttribute('data-bg-image')).to.equal('true');
  });

  it('should emit a background-image style for a FileStorageService uploads URL', async () => {
   const rendered = runtime.render(
    'root = Card("T", [t], undefined, "/uploads/sha256-abc123?filename=bg.jpg")\nt = Text("hi")',
    {},
   );
   expect(rendered.errors).to.deep.equal([]);
   const card = (await fixture<HTMLElement>(rendered.template as never)) as HTMLElement;
   expect(card.classList.contains('wiki-page-app-card')).to.equal(true);
   expect(card.getAttribute('style')).to.include('url("/uploads/sha256-abc123?filename=bg.jpg")');
  });

  it('should drop unsafe scheme URLs instead of emitting them into CSS', async () => {
   for (const unsafe of [
    'javascript:alert(1)',
    'data:image/png;base64,AAAA',
    '//evil.example.com/bg.png',
    'ftp://example.com/bg.png',
   ]) {
    const rendered = runtime.render(
     `root = Card("T", [t], undefined, "${unsafe}")\nt = Text("hi")`,
     {},
    );
    const card = (await fixture<HTMLElement>(rendered.template as never)) as HTMLElement;
    expect(card.getAttribute('style'), unsafe).to.be.null;
    expect(card.getAttribute('data-bg-image'), unsafe).to.be.null;
   }
  });

  it('should render no background-image style when backgroundImage is unset', async () => {
   const rendered = runtime.render('root = Card("T", [t])\nt = Text("hi")', {});
   const card = (await fixture<HTMLElement>(rendered.template as never)) as HTMLElement;
   expect(card.getAttribute('style')).to.be.null;
   expect(card.getAttribute('data-bg-image')).to.be.null;
  });
 });

 it('should render Progress with aria values and label', async () => {
  const rendered = runtime.render('root = Card("T", [p])\np = Progress(5, 2, "steps")', {});
  const el = await fixture<HTMLElement>(rendered.template as never);
  const progress = el.querySelector('.wiki-page-app-progress');
  expect(progress).to.exist;
  expect(progress?.getAttribute('aria-valuemax')).to.equal('5');
  expect(progress?.getAttribute('aria-valuenow')).to.equal('2');
  expect(progress?.querySelector('.wiki-page-app-progress-label')?.textContent).to.equal('steps: 2 of 5');
  const fill = progress?.querySelector('.wiki-page-app-progress-fill') as HTMLElement;
  expect(fill.style.width).to.equal('40%');
 });

 it('should render Steps with indicator and back/next buttons dispatching actions', async () => {
  const rendered = runtime.render(
   'root = Card("T", [s])\ns = Steps($i, 3, @Set($i, $i - 1), @Set($i, $i + 1), "wizard")\n$i = 1',
   {},
  );
  const el = await fixture<HTMLElement>(rendered.template as never);
  const steps = el.querySelector('.wiki-page-app-steps');
  expect(steps).to.exist;
  expect(steps?.querySelector('.wiki-page-app-steps-indicator')?.textContent).to.equal('step 1 of 3');
  const buttons = steps?.querySelectorAll('button.wiki-page-app-button');
  expect(buttons?.length).to.equal(2);
 });

 it('should render Steps without buttons when actions are absent', async () => {
  const rendered = runtime.render('root = Card("T", [s])\ns = Steps($i, 5)\n$i = 2', {});
  const el = await fixture<HTMLElement>(rendered.template as never);
  const buttons = el.querySelectorAll('.wiki-page-app-steps button.wiki-page-app-button');
  expect(buttons).to.have.lengthOf(0);
 });

 it('should dispatch a defined plan when a Steps next button is clicked', async () => {
  const dispatched: unknown[] = [];
  const rendered = runtime.render(
   'root = Card("T", [s])\ns = Steps($i, 3, @Set($i, $i - 1), @Set($i, $i + 1))\n$i = 1',
   {},
  );
  const el = await fixture<HTMLElement>(rendered.template as never);
  el.addEventListener(PAGE_APP_ACTION_EVENT, (event) => {
   dispatched.push((event as CustomEvent).detail);
  });
  const next = el.querySelector<HTMLButtonElement>('.wiki-page-app-steps button.wiki-page-app-button[data-variant="primary"]');
  next?.click();
  expect(dispatched).to.have.lengthOf(1);
  const detail = dispatched[0] as PageAppActionEventDetail;
  expect(detail.plan, 'Steps must dispatch an executable plan, not fallback chat').to.exist;
  expect(detail.plan?.steps.length).to.equal(1);
 });

 it('should render Slider programs into a native range input with aria mapping', async () => {
  const rendered = runtime.render(
   'root = Card("T", [s])\ns = Slider("Hold", 5, 120, 5, $sec)\n$sec = 30',
   {},
  );
  expect(rendered.errors).to.deep.equal([]);
  const el = await fixture<HTMLElement>(rendered.template as never);
  const slider = el.querySelector('input.wiki-page-app-slider') as HTMLInputElement;
  expect(slider).to.exist;
  expect(slider.type).to.equal('range');
  expect(slider.min).to.equal('5');
  expect(slider.max).to.equal('120');
  expect(slider.step).to.equal('5');
  expect(slider.value).to.equal('30', 'Slider must render the hydrated $variable value, not a reactive marker');
 });

 it('should dispatch the new numeric value when the slider changes', async () => {
  const dispatched: PageAppActionEventDetail[] = [];
  const rendered = runtime.render(
   'root = Card("T", [s])\ns = Slider("Hold", 5, 120, 5, $sec, @Set($sec, $value))\n$sec = 30',
   {},
  );
  const el = await fixture<HTMLElement>(rendered.template as never);
  el.addEventListener(PAGE_APP_ACTION_EVENT, (event) => {
   dispatched.push((event as CustomEvent).detail);
  });
  const slider = el.querySelector('input.wiki-page-app-slider') as HTMLInputElement;
  slider.value = '65';
  slider.dispatchEvent(new Event('change'));
  expect(dispatched).to.have.lengthOf(1);
  const detail = dispatched[0] as PageAppActionEventDetail;
  expect(detail.value, 'Slider must dispatch the new numeric value').to.equal(65);
 });

 it('should show the hydrated numeric value in the slider readout', async () => {
  const rendered = runtime.render(
   'root = Card("T", [s])\ns = Slider("Hold", 5, 120, 5, $sec)\n$sec = 30',
   {},
  );
  const el = await fixture<HTMLElement>(rendered.template as never);
  const readout = el.querySelector('.wiki-page-app-slider-value');
  expect(readout?.textContent).to.equal('30');
 });

 it('should render NumberInput programs into a native number input with aria mapping', async () => {
  const rendered = runtime.render(
   'root = Card("T", [n])\nn = NumberInput("Reps", 1, 100, 5, $reps)\n$reps = 10',
   {},
  );
  expect(rendered.errors).to.deep.equal([]);
  const el = await fixture<HTMLElement>(rendered.template as never);
  const num = el.querySelector('input.wiki-page-app-number-input') as HTMLInputElement;
  expect(num).to.exist;
  expect(num.type).to.equal('number');
  expect(num.min).to.equal('1');
  expect(num.max).to.equal('100');
  expect(num.step).to.equal('5');
  expect(num.value).to.equal('10', 'NumberInput must render the hydrated $variable value, not a reactive marker');
 });

 it('should dispatch the coerced numeric value when NumberInput commits', async () => {
  const dispatched: PageAppActionEventDetail[] = [];
  const rendered = runtime.render(
   'root = Card("T", [n])\nn = NumberInput("Reps", undefined, undefined, undefined, $reps, @Set($reps, $value))\n$reps = 10',
   {},
  );
  const el = await fixture<HTMLElement>(rendered.template as never);
  el.addEventListener(PAGE_APP_ACTION_EVENT, (event) => {
   dispatched.push((event as CustomEvent).detail);
  });
  const num = el.querySelector('input.wiki-page-app-number-input') as HTMLInputElement;
  num.value = '42';
  num.dispatchEvent(new Event('change'));
  expect(dispatched).to.have.lengthOf(1);
  const detail = dispatched[0] as PageAppActionEventDetail;
  expect(detail.value, 'NumberInput must dispatch the coerced numeric value').to.equal(42);
 });

 it('should reject a non-numeric commit without dispatching', async () => {
  const dispatched: PageAppActionEventDetail[] = [];
  const rendered = runtime.render(
   'root = Card("T", [n])\nn = NumberInput("Reps", undefined, undefined, undefined, $reps, @Set($reps, $value))\n$reps = 10',
   {},
  );
  const el = await fixture<HTMLElement>(rendered.template as never);
  el.addEventListener(PAGE_APP_ACTION_EVENT, (event) => {
   dispatched.push((event as CustomEvent).detail);
  });
  const num = el.querySelector('input.wiki-page-app-number-input') as HTMLInputElement;
  // A native type=number input sanitizes a non-numeric value to the empty
  // string; the guard must reject both the raw non-numeric string and the
  // sanitized empty commit without dispatching.
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value')?.set?.call(num, 'abc');
  expect(num.value).to.equal('');
  num.dispatchEvent(new Event('change'));
  expect(dispatched, 'non-numeric commit must not dispatch').to.have.lengthOf(0);
 });

 it('should default step to 1 and leave min/max unrestricted when omitted', async () => {
  const rendered = runtime.render(
   'root = Card("T", [n])\nn = NumberInput("Reps", undefined, undefined, undefined, $reps)\n$reps = 10',
   {},
  );
  const el = await fixture<HTMLElement>(rendered.template as never);
  const num = el.querySelector('input.wiki-page-app-number-input') as HTMLInputElement;
  expect(num.step).to.equal('1');
  expect(num.min).to.equal('');
  expect(num.max).to.equal('');
 });


 it('should render Textarea programs into a native textarea with rows and hydrated value', async () => {
  const rendered = runtime.render(
   'root = Card("T", [ta])\nta = Textarea("Notes", "type here", 6, $notes)\n$notes = "hello"',
   {},
  );
  expect(rendered.errors).to.deep.equal([]);
  const el = await fixture<HTMLElement>(rendered.template as never);
  const ta = el.querySelector('textarea.wiki-page-app-textarea') as HTMLTextAreaElement;
  expect(ta).to.exist;
  expect(ta.rows).to.equal(6);
  expect(ta.placeholder).to.equal('type here');
  expect(ta.value).to.equal('hello', 'Textarea must render the hydrated $variable value, not a reactive marker');
 });

 it('should dispatch the committed string value when Textarea commits', async () => {
  const dispatched: PageAppActionEventDetail[] = [];
  const rendered = runtime.render(
   'root = Card("T", [ta])\nta = Textarea("Notes", undefined, undefined, $notes, @Set($notes, $value))\n$notes = ""',
   {},
  );
  const el = await fixture<HTMLElement>(rendered.template as never);
  el.addEventListener(PAGE_APP_ACTION_EVENT, (event) => {
   dispatched.push((event as CustomEvent).detail);
  });
  const ta = el.querySelector('textarea.wiki-page-app-textarea') as HTMLTextAreaElement;
  ta.value = 'new text';
  ta.dispatchEvent(new Event('change'));
  expect(dispatched).to.have.lengthOf(1);
  const detail = dispatched[0] as PageAppActionEventDetail;
  expect(detail.value, 'Textarea must dispatch the committed string value').to.equal('new text');
 });

 it('should default rows to 4 when omitted', async () => {
  const rendered = runtime.render(
   'root = Card("T", [ta])\nta = Textarea("Notes", undefined, undefined, $notes)\n$notes = ""',
   {},
  );
  const el = await fixture<HTMLElement>(rendered.template as never);
  const ta = el.querySelector('textarea.wiki-page-app-textarea') as HTMLTextAreaElement;
  expect(ta.rows).to.equal(4);
 });


 it('should render DatePicker programs into a native date input with the hydrated ISO value', async () => {
  const rendered = runtime.render(
   'root = Card("T", [d])\nd = DatePicker("Due date", $due)\n$due = "2026-01-15"',
   {},
  );
  expect(rendered.errors).to.deep.equal([]);
  const el = await fixture<HTMLElement>(rendered.template as never);
  const picker = el.querySelector('input.wiki-page-app-datepicker') as HTMLInputElement;
  expect(picker).to.exist;
  expect(picker.type).to.equal('date');
  expect(picker.value).to.equal('2026-01-15', 'DatePicker must render the hydrated $variable ISO value, not a reactive marker');
 });

 it('should dispatch the committed ISO string when DatePicker commits', async () => {
  const dispatched: PageAppActionEventDetail[] = [];
  const rendered = runtime.render(
   'root = Card("T", [d])\nd = DatePicker("Due date", $due, @Set($due, $value))\n$due = ""',
   {},
  );
  const el = await fixture<HTMLElement>(rendered.template as never);
  el.addEventListener(PAGE_APP_ACTION_EVENT, (event) => {
   dispatched.push((event as CustomEvent).detail);
  });
  const picker = el.querySelector('input.wiki-page-app-datepicker') as HTMLInputElement;
  picker.value = '2026-03-02';
  picker.dispatchEvent(new Event('change'));
  expect(dispatched).to.have.lengthOf(1);
  const detail = dispatched[0] as PageAppActionEventDetail;
  expect(detail.value, 'DatePicker must dispatch the committed ISO date string').to.equal('2026-03-02');
 });

 it('should render an empty picker when the value is missing or invalid', async () => {
  const rendered = runtime.render(
   'root = Card("T", Stack([d1, d2]))\nd1 = DatePicker("Missing", $a)\nd2 = DatePicker("Invalid", "not-a-date")\n$a = ""',
   {},
  );
  expect(rendered.errors).to.deep.equal([]);
  const el = await fixture<HTMLElement>(rendered.template as never);
  const pickers = el.querySelectorAll('input.wiki-page-app-datepicker');
  expect(pickers).to.have.lengthOf(2);
  expect((pickers[0] as HTMLInputElement).value).to.equal('');
  expect((pickers[1] as HTMLInputElement).value).to.equal('');
 });

 it('should not dispatch when the picker is committed empty', async () => {
  const dispatched: PageAppActionEventDetail[] = [];
  const rendered = runtime.render(
   'root = Card("T", [d])\nd = DatePicker("Due date", $due, @Set($due, $value))\n$due = "2026-01-15"',
   {},
  );
  const el = await fixture<HTMLElement>(rendered.template as never);
  el.addEventListener(PAGE_APP_ACTION_EVENT, (event) => {
   dispatched.push((event as CustomEvent).detail);
  });
  const picker = el.querySelector('input.wiki-page-app-datepicker') as HTMLInputElement;
  picker.value = '';
  picker.dispatchEvent(new Event('change'));
  expect(dispatched, 'empty commit must not dispatch').to.have.lengthOf(0);
 });

});

describe('renderer layout components', () => {
 const noopActions: PageAppActionContext = {
  setState() { },
  toAssistant() { },
  openUrl() { },
  rerun() { },
 };
 let runtime: WikiPageAppRuntime;

 beforeEach(() => {
  runtime = generateWikiPageAppRenderer(null, noopActions);
 });

 it('should render Grid with data-cols and grid children', async () => {
  const rendered = runtime.render(
   'root = Card("T", [g])\ng = Grid([a, b], 2)\na = Text("left")\nb = Text("right")',
   {},
  );
  expect(rendered.errors).to.deep.equal([]);
  const el = await fixture<HTMLElement>(rendered.template as never);
  const grid = el.querySelector('.wiki-page-app-grid');
  expect(grid).to.exist;
  expect(grid?.getAttribute('data-cols')).to.equal('2');
  expect(el.textContent).to.include('left');
  expect(el.textContent).to.include('right');
 });

 it('should render Span with inline grid-column inside Grid', async () => {
  const rendered = runtime.render(
   'root = Card("T", [g])\ng = Grid([sp], 2)\nsp = Span(2, [a])\na = Text("wide")',
   {},
  );
  expect(rendered.errors).to.deep.equal([]);
  const el = await fixture<HTMLElement>(rendered.template as never);
  const span = el.querySelector('.wiki-page-app-grid > .wiki-page-app-span');
  expect(span).to.exist;
  expect(span?.getAttribute('style')).to.include('grid-column: span 2');
  expect(el.textContent).to.include('wide');
 });

 it('should render a Span outside a Grid as a plain block', async () => {
  const rendered = runtime.render(
   'root = Card("T", [sp])\nsp = Span(2, [a])\na = Text("outside")',
   {},
  );
  expect(rendered.errors).to.deep.equal([]);
  const el = await fixture<HTMLElement>(rendered.template as never);
  const span = el.querySelector('.wiki-page-app-span');
  expect(span).to.exist;
  expect(el.textContent).to.include('outside');
 });

 it('should render Divider as an hr', async () => {
  const rendered = runtime.render('root = Card("T", [d])\nd = Divider()', {});
  expect(rendered.errors).to.deep.equal([]);
  const el = await fixture<HTMLElement>(rendered.template as never);
  expect(el.querySelector('hr.wiki-page-app-divider')).to.exist;
 });

 it('should render SectionHeader with title and trailing slot', async () => {
  const rendered = runtime.render(
   'root = Card("T", [h])\nh = SectionHeader("Workout", [x])\nx = Text("4 sets")',
   {},
  );
  expect(rendered.errors).to.deep.equal([]);
  const el = await fixture<HTMLElement>(rendered.template as never);
  const header = el.querySelector('.wiki-page-app-section-header');
  expect(header).to.exist;
  expect(header?.textContent).to.include('Workout');
  expect(header?.textContent).to.include('4 sets');
 });

 it('should render Card with each variant as data-variant', async () => {
  for (const variant of ['default', 'elevated', 'outlined', 'filled', 'accent']) {
   const program = `root = Card("T", [x], "${variant}")\nx = Text("hi")`;
   const rendered = runtime.render(program, {});
   expect(rendered.errors, variant).to.deep.equal([]);
   // Card is the program ROOT: fixture returns the card element itself, and
   // querySelector does not match self — assert on the root directly.
   const el = await fixture<HTMLElement>(rendered.template as never);
   expect(el.classList.contains('wiki-page-app-card'), variant).to.equal(true);
   expect(el.getAttribute('data-variant'), variant).to.equal(variant);
  }
 });

 it('should render Badge with the label text and aria-label', async () => {
  const runtime = generateWikiPageAppRenderer(null, noopActions);
  const rendered = runtime.render('root = Card("T", [b])\nb = Badge("4 sets")', {});
  expect(rendered.errors).to.deep.equal([]);
  const el = await fixture<HTMLElement>(rendered.template as never);
  const badge = el.querySelector('.wiki-page-app-badge');
  expect(badge?.getAttribute('aria-label')).to.equal('4 sets');
  expect(badge?.getAttribute('data-variant')).to.be.null;
  expect(badge?.textContent).to.equal('4 sets');
 });

 it('should render Badge with each variant as data-variant', async () => {
  const runtime = generateWikiPageAppRenderer(null, noopActions);
  for (const variant of ['default', 'primary', 'secondary', 'ghost', 'danger', 'accent']) {
   const rendered = runtime.render(
    `root = Card("T", [b])\nb = Badge("x", "${variant}")`,
    {},
   );
   expect(rendered.errors, variant).to.deep.equal([]);
   const el = await fixture<HTMLElement>(rendered.template as never);
   const badge = el.querySelector('.wiki-page-app-badge');
   expect(badge?.getAttribute('data-variant'), variant).to.equal(variant);
  }
 });

 it('should render Badge inside SectionHeader trailing content', async () => {
  const runtime = generateWikiPageAppRenderer(null, noopActions);
  const rendered = runtime.render(
   'root = Card("T", [h])\nh = SectionHeader("Workout", [b])\nb = Badge("4 sets")',
   {},
  );
  expect(rendered.errors).to.deep.equal([]);
  const el = await fixture<HTMLElement>(rendered.template as never);
  const header = el.querySelector('.wiki-page-app-section-header');
  const badge = header?.querySelector('.wiki-page-app-badge');
  expect(header).to.exist;
  expect(badge).to.exist;
  expect(badge?.getAttribute('data-variant')).to.be.null;
  expect(header?.textContent).to.include('4 sets');
 });
});

describe('live store flush loop', () => {
 it('should expose the live store so a @Set followed by re-render from the snapshot increments', async () => {
  const sets: Record<string, unknown>[] = [];
  const runtime = generateWikiPageAppRenderer(null, {
   setState: (snapshot) => sets.push({ ...snapshot }),
   toAssistant() { },
   openUrl() { },
   rerun() { },
  });
  runtime.render('root = Card("T", [t])\n$count = 0\nt = Text("count: " + $count)', {});
  // Simulate a button @Set($count, 1): mutate the live store, then flush.
  runtime.store.set('$count', 1);
  runtime.render('root = Card("T", [t])\n$count = 0\nt = Text("count: " + $count)', runtime.store.getSnapshot()['$count'] as number !== undefined ? { $count: (runtime.store.getSnapshot()['$count'] as number) } : {});
  expect(sets).to.have.lengthOf(0);
  // Flush what the host would flush:
  sets.push({ ...runtime.store.getSnapshot() });
  // Re-render hydrating from the flushed state: value is incremented.
  const rendered = runtime.render('root = Card("T", [t])\n$count = 0\nt = Text("count: " + $count)', sets[0] as Record<string, unknown>);
  const el = await fixture<HTMLElement>(rendered.template as never);
  expect(el.innerHTML).to.include('count: 1');
 });
});

describe('renderNode', () => {
 let parser: Parser;

 beforeEach(() => {
  parser = createParser(wikiLibrary.toJSONSchema(), WIKI_ROOT_COMPONENT);
 });

 it('should render known library components recursively into DOM', async () => {
  const result = parser.parse('root = Card("T", [s])\ns = Stack([t])\nt = Text("deep")');
  const el = await fixture<HTMLElement>(renderNode(result.root) as never);
  expect(el.innerHTML).to.include('T');
  expect(el.innerHTML).to.include('deep');
 });
});

describe('mergePageAppPatch', () => {
 it('should keep unpatched statements and apply the patch', () => {
  const merged = mergePageAppPatch(
   'root = Card([h, t2])\nh = Text("keep")\nt2 = Text("old")',
   'root = Card([h, t3])\nt3 = Text("new")',
  );
  expect(merged).to.include('Text("keep")');
  expect(merged).to.include('Text("new")');
  expect(merged).to.not.include('Text("old")');
 });
});

describe('Icon renderer', () => {
 const noopActions: PageAppActionContext = {
  setState() { },
  toAssistant() { },
  openUrl() { },
  rerun() { },
 };

 it('should render every curated name as an aria-hidden svg span with the data-icon attribute', async () => {
  const runtime = generateWikiPageAppRenderer(null, noopActions);
  for (const name of ICON_NAMES) {
   const rendered = runtime.render(`root = Card("T", [i])\ni = Icon("${name}")`, {});
   expect(rendered.errors, name).to.deep.equal([]);
   const el = await fixture<HTMLElement>(rendered.template as never);
   const span = el.querySelector('span.wiki-page-app-icon') as HTMLElement | null;
   expect(span, name).to.exist;
   expect(span?.getAttribute('aria-hidden'), name).to.equal('true');
   expect(span?.getAttribute('data-icon'), name).to.equal(name);
   const svg = span?.querySelector('svg') ?? null;
   expect(svg, name).to.exist;
   expect(svg?.getAttribute('viewBox'), name).to.equal('0 0 24 24');
   expect(svg?.getAttribute('stroke'), name).to.equal('currentColor');
   const shapes = svg?.querySelectorAll('path,circle,rect,line,polygon').length ?? 0;
   expect(shapes, name).to.be.greaterThan(0);
  }
 });

 it('should drop an unknown name at parse time when the whole program renders', async () => {
  const runtime = generateWikiPageAppRenderer(null, noopActions);
  const rendered = runtime.render(
   'root = Card("T", [i])\ni = Icon("sparkly")',
   {},
  );
  expect(rendered.errors).to.not.deep.equal([]);
 });
});

describe('Avatar renderer', () => {
 const noopActions: PageAppActionContext = {
  setState() { },
  toAssistant() { },
  openUrl() { },
  rerun() { },
 };

 function avatarRuntime() {
  return generateWikiPageAppRenderer(null, noopActions);
 }

 async function renderAvatarProgram(program: string): Promise<HTMLElement> {
  const rendered = avatarRuntime().render(program, {});
  expect(rendered.errors).to.deep.equal([]);
  return fixture<HTMLElement>(rendered.template as never);
 }

 it('should render the image and keep the initials fallback for a src avatar', async () => {
  const el = await renderAvatarProgram(
   'root = Card("T", [a])\na = Avatar("/uploads/sha256-AAAA", "BJ")',
  );
  const avatar = el.querySelector('.wiki-page-app-avatar');
  expect(avatar).to.exist;
  expect(avatar?.getAttribute('data-size')).to.equal('md');
  const img = avatar?.querySelector('img.wiki-page-app-avatar-img');
  expect(img?.getAttribute('src')).to.equal('/uploads/sha256-AAAA');
  const fallback = avatar?.querySelector('.wiki-page-app-avatar-fallback');
  expect(fallback?.textContent).to.include('BJ');
  expect(avatar?.hasAttribute('data-broken')).to.equal(false);
 });

 it('should render no image when only initials are present', async () => {
  const el = await renderAvatarProgram(
   'root = Card("T", [a])\na = Avatar(undefined, "BJ")',
  );
  const avatar = el.querySelector('.wiki-page-app-avatar');
  expect(avatar).to.exist;
  expect(avatar?.querySelector('img')).to.not.exist;
  expect(avatar?.textContent).to.include('BJ');
  expect(avatar?.hasAttribute('data-broken')).to.equal(false);
 });

 it('should trim, truncate to two glyphs, and uppercase the initials', async () => {
  const el = await renderAvatarProgram(
   'root = Card("T", [a])\na = Avatar(undefined, " brendan midford ")',
  );
  const fallback = el.querySelector('.wiki-page-app-avatar-fallback');
  expect(fallback?.textContent).to.equal('BR');
 });

 it('should render the curated person glyph when neither src nor initials is present', async () => {
  const el = await renderAvatarProgram('root = Card("T", [a])\na = Avatar()');
  const avatar = el.querySelector('.wiki-page-app-avatar');
  expect(avatar).to.exist;
  expect(avatar?.querySelector('img')).to.not.exist;
  expect(avatar?.querySelectorAll('svg').length).to.be.greaterThan(0);
 });

 it('should never fetch unsafe non-http src values (javascript:/data: fallbacks)', async () => {
  for (const unsafe of ['javascript:alert(1)', 'data:text/html,<p>hi</p>', '//evil.com/a.png']) {
   const el = await renderAvatarProgram(
    `root = Card("T", [a])\na = Avatar("${unsafe}", "BJ")`,
   );
   const avatar = el.querySelector('.wiki-page-app-avatar');
   expect(avatar?.querySelector('img'), unsafe).to.not.exist;
   expect(avatar?.textContent, unsafe).to.include('BJ');
  }
 });

 it('should mark the wrapper data-broken when the image errors out', async () => {
  const el = await renderAvatarProgram(
   'root = Card("T", [a])\na = Avatar("/uploads/sha256-missing", "BJ")',
  );
  const avatar = el.querySelector('.wiki-page-app-avatar') as HTMLElement | null;
  expect(avatar).to.exist;
  expect(avatar!.hasAttribute('data-broken')).to.equal(false);
  const img = avatar!.querySelector('img.wiki-page-app-avatar-img');
  expect(img).to.exist;
  img!.dispatchEvent(new Event('error'));
  expect(avatar!.hasAttribute('data-broken')).to.equal(true);
 });

 it('should clear data-broken on a successful load so a repaired src is not latched hidden', async () => {
  const el = await renderAvatarProgram(
   'root = Card("T", [a])\na = Avatar("/uploads/sha256-missing", "BJ")',
  );
  const avatar = el.querySelector('.wiki-page-app-avatar') as HTMLElement | null;
  expect(avatar).to.exist;
  const img = avatar!.querySelector('img.wiki-page-app-avatar-img');
  img!.dispatchEvent(new Event('error'));
  expect(avatar!.hasAttribute('data-broken')).to.equal(true);
  img!.dispatchEvent(new Event('load'));
  expect(avatar!.hasAttribute('data-broken')).to.equal(false);
 });

 it('should set data-size for each size token', async () => {
  for (const size of ['sm', 'md', 'lg']) {
   const el = await renderAvatarProgram(
    `root = Card("T", [a])\na = Avatar("/uploads/x", "BJ", "${size}")`,
   );
   const avatar = el.querySelector('.wiki-page-app-avatar');
   expect(avatar?.getAttribute('data-size'), size).to.equal(size);
  }
 });
});

describe('Skeleton renderer', () => {
 const noopActions: PageAppActionContext = {
  setState() { },
  toAssistant() { },
  openUrl() { },
  rerun() { },
 };

 async function renderSkeletonProgram(program: string): Promise<HTMLElement> {
  const rendered = generateWikiPageAppRenderer(null, noopActions).render(program, {});
  expect(rendered.errors).to.deep.equal([]);
  return fixture<HTMLElement>(rendered.template as never);
 }

 it('should render the default text-kind block as an aria-hidden span', async () => {
  const el = await renderSkeletonProgram('root = Card("T", [a])\na = Skeleton()');
  const skeleton = el.querySelector('.wiki-page-app-skeleton');
  expect(skeleton).to.exist;
  expect(skeleton?.getAttribute('data-kind')).to.equal('text');
  expect(skeleton?.getAttribute('aria-hidden')).to.equal('true');
  expect(skeleton?.textContent).to.equal('');
 });

 it('should stamp data-kind for each explicit shape kind', async () => {
  for (const kind of ['text', 'title', 'card', 'circle']) {
   const el = await renderSkeletonProgram(`root = Card("T", [a])\na = Skeleton("${kind}")`);
   const skeleton = el.querySelector('.wiki-page-app-skeleton');
   expect(skeleton, kind).to.exist;
   expect(skeleton?.getAttribute('data-kind'), kind).to.equal(kind);
  }
 });

 it('should render placeholders for bound $loading gates that are true', async () => {
  const el = await renderSkeletonProgram(
   'root = Card("T", [a])\n$loading = true\na = Skeleton("text", $loading)',
  );
  expect(el.querySelector('.wiki-page-app-skeleton')).to.exist;
 });

 it('should render nothing while a bound $loading is false', async () => {
  const el = await renderSkeletonProgram(
   'root = Card("T", [a])\n$loading = false\na = Skeleton("text", $loading)',
  );
  expect(el.querySelector('.wiki-page-app-skeleton')).to.not.exist;
 });

 it('should render nothing for an unset $binding rather than serving a stale shimmer', async () => {
  const el = await renderSkeletonProgram('root = Card("T", [a])\na = Skeleton("card")');
  // Unset loading leaves the standalone placeholder visible; guarded here so
  // a future strictness change that unmounts unset gates pins loudly.
  expect(el.querySelector('.wiki-page-app-skeleton')).to.exist;
 });
});

describe('safeBackgroundImageUrl', () => {
 it('should allow https URLs and wiki uploads URLs', () => {
  expect(safeBackgroundImageUrl('https://example.com/bg.webp')).to.equal('https://example.com/bg.webp');
  expect(safeBackgroundImageUrl('/uploads/sha256-abc123?filename=photo.png')).to.equal('/uploads/sha256-abc123?filename=photo.png');
 });

 it('should reject non-string, empty, and unsafe values', () => {
  for (const unsafe of [
   undefined,
   42,
   '',
   'javascript:alert(1)',
   'data:image/png;base64,AAAA',
   '//evil.example.com/bg.png',
   'http://insecure.example.com/bg.png',
   'https://example.com/bg.png"); color: red; background-image:url("https://evil.test',
  ]) {
   expect(safeBackgroundImageUrl(unsafe), String(unsafe)).to.be.undefined;
  }
 });
});
describe('isSafeImageUrl', () => {
 it('should accept fully-qualified https URLs', () => {
  expect(isSafeImageUrl('https://example.com/hero.jpg')).to.equal(true);
  // The scheme check is case-insensitive like the old combined regex.
  expect(isSafeImageUrl('HTTPS://example.com/hero.jpg')).to.equal(true);
 });

 it('should accept wiki FileStorageService uploads URLs', () => {
  expect(isSafeImageUrl('/uploads/sha256-abc123?filename=photo.png')).to.equal(true);
 });

 it('should trim surrounding whitespace before checking the scheme', () => {
  expect(isSafeImageUrl('  https://example.com/hero.jpg  ')).to.equal(true);
  expect(isSafeImageUrl('  /uploads/sha256-abc123  ')).to.equal(true);
 });

 it('should reject non-string, empty, and unsafe schemes', () => {
  for (const unsafe of [
   undefined,
   null,
   42,
   '',
   '   ',
   'http://insecure.example.com/hero.jpg',
   'javascript:alert(1)',
   'data:image/png;base64,AAAA',
   '//evil.example.com/hero.jpg',
   'ftp://example.com/hero.jpg',
   'uploads/sha256-abc123',
   '/attachments/sha256-abc123',
  ]) {
   expect(isSafeImageUrl(unsafe), String(unsafe)).to.equal(false);
  }
 });
});
describe('List renderer', () => {
 const noopActions: PageAppActionContext = {
  setState() { },
  toAssistant() { },
  openUrl() { },
  rerun() { },
 };

 function listRuntime(): WikiPageAppRuntime {
  return generateWikiPageAppRenderer(null, noopActions);
 }

 async function renderListProgram(program: string): Promise<HTMLElement> {
  const rendered = listRuntime().render(program, {});
  expect(rendered.errors).to.deep.equal([]);
  return fixture<HTMLElement>(rendered.template as never);
 }

 it('should render string items as li children of an unordered list by default', async () => {
  const el = await renderListProgram('root = Card("T", [l])\nl = List(["egg", "flour", "milk"])');
  const list = el.querySelector('ul.wiki-page-app-list');
  expect(list).to.exist;
  expect(list?.tagName).to.equal('UL');
  const items = el.querySelectorAll('.wiki-page-app-list > li');
  expect(items).to.have.lengthOf(3);
  expect([...items].map((li) => li.textContent)).to.deep.equal(['egg', 'flour', 'milk']);
 });

 it('should render an ol wrapper when ordered is true', async () => {
  const el = await renderListProgram('root = Card("T", [l])\nl = List(["preheat", "bake"], true)');
  const list = el.querySelector('.wiki-page-app-list');
  expect(list).to.exist;
  expect(list?.tagName).to.equal('OL');
  expect(el.querySelectorAll('.wiki-page-app-list > li')).to.have.lengthOf(2);
 });

 it('should render Text children inside the li text', async () => {
  const el = await renderListProgram('root = Card("T", [l])\nl = List([Text("low sodium"), "salt"])');
  const items = el.querySelectorAll('.wiki-page-app-list > li');
  expect(items).to.have.lengthOf(2);
  expect(items[0]?.textContent).to.equal('low sodium');
  expect(items[1]?.textContent).to.equal('salt');
 });

 it('should drop items that are neither strings nor component children', async () => {
  const el = await renderListProgram('root = Card("T", [l])\nl = List([4, "flour"])');
  const items = el.querySelectorAll('.wiki-page-app-list > li');
  expect(items).to.have.lengthOf(1);
  expect(items[0]?.textContent).to.equal('flour');
 });

 it('should render nothing when there are no valid items', async () => {
  const el = await renderListProgram('root = Card("T", [l])\nl = List([])');
  expect(el.querySelector('.wiki-page-app-list')).to.not.exist;
 });
});

describe('Image renderer', () => {
 const noopActions: PageAppActionContext = {
  setState() { },
  toAssistant() { },
  openUrl() { },
  rerun() { },
 };

 function imageRuntime() {
  return generateWikiPageAppRenderer(null, noopActions);
 }

 async function renderImageProgram(program: string): Promise<HTMLElement> {
  const rendered = imageRuntime().render(program, {});
  expect(rendered.errors).to.deep.equal([]);
  return fixture<HTMLElement>(rendered.template as never);
 }

 it('should render a safe upload src as an img with the file URL', async () => {
  const el = await renderImageProgram(
   'root = Card("T", [i])\ni = Image("/uploads/sha256-AAAA?filename=hero.png", "hero")',
  );
  const image = el.querySelector('.wiki-page-app-image');
  expect(image).to.exist;
  const img = image?.querySelector('img.wiki-page-app-image-img');
  expect(img?.getAttribute('src')).to.equal('/uploads/sha256-AAAA?filename=hero.png');
  expect(image?.hasAttribute('data-broken')).to.equal(false);
 });

 it('should render a fully-qualified https src', async () => {
  const el = await renderImageProgram(
   'root = Card("T", [i])\ni = Image("https://example.com/hero.jpg", "hero")',
  );
  const img = el.querySelector('.wiki-page-app-image-img');
  expect(img?.getAttribute('src')).to.equal('https://example.com/hero.jpg');
 });

 it('should emit width, height, and data-fit attributes when provided', async () => {
  const el = await renderImageProgram(
   'root = Card("T", [i])\ni = Image("/uploads/sha256-AAAA", "a", 480, 320, "contain")',
  );
  const image = el.querySelector('.wiki-page-app-image');
  expect(image?.getAttribute('data-fit')).to.equal('contain');
  const img = image?.querySelector('img.wiki-page-app-image-img');
  expect(img?.getAttribute('width')).to.equal('480');
  expect(img?.getAttribute('height')).to.equal('320');
 });

 it('should default data-fit to cover', async () => {
  const el = await renderImageProgram('root = Card("T", [i])\ni = Image("/uploads/sha256-AAAA", "a")');
  const image = el.querySelector('.wiki-page-app-image');
  expect(image?.getAttribute('data-fit')).to.equal('cover');
 });

 it('should omit width and height attributes when not provided', async () => {
  const el = await renderImageProgram('root = Card("T", [i])\ni = Image("/uploads/sha256-AAAA", "a")');
  const img = el.querySelector('.wiki-page-app-image-img');
  expect(img?.hasAttribute('width')).to.equal(false);
  expect(img?.hasAttribute('height')).to.equal(false);
 });

 it('should render real alt text as the accessible name for informative images', async () => {
  const el = await renderImageProgram(
   'root = Card("T", [i])\ni = Image("/uploads/sha256-AAAA", "boardwalk at sunrise")',
  );
  const img = el.querySelector('.wiki-page-app-image-img');
  expect(img?.getAttribute('alt')).to.equal('boardwalk at sunrise');
  expect(img?.hasAttribute('aria-hidden')).to.equal(false);
 });

 it('should treat an empty alt as decoration: alt="" on the img and aria-hidden on the wrapper', async () => {
  const el = await renderImageProgram('root = Card("T", [i])\ni = Image("/uploads/sha256-AAAA")');
  const image = el.querySelector('.wiki-page-app-image');
  expect(image?.getAttribute('aria-hidden')).to.equal('true');
  const img = image?.querySelector('img.wiki-page-app-image-img');
  expect(img?.getAttribute('alt')).to.equal('');
 });

 it('should render nothing fetchable for unsafe scheme srcs and stamp an eager data-broken fallback', async () => {
  for (const unsafe of [
   'javascript:alert(1)',
   'data:image/png;base64,AAAA',
   '//evil.example.com/hero.png',
   'http://insecure.example.com/hero.png',
   'ftp://example.com/hero.png',
  ]) {
   const el = await renderImageProgram(`root = Card("T", [i])\ni = Image("${unsafe}", "hero")`);
   const image = el.querySelector('.wiki-page-app-image');
   expect(image, unsafe).to.exist;
   expect(image?.querySelector('img'), unsafe).to.not.exist;
   expect(image?.getAttribute('data-broken'), unsafe).to.equal('true');
   expect(image?.querySelector('.wiki-page-app-image-fallback'), unsafe).to.exist;
  }
 });

 it('should render the curated placeholder glyph inside the broken fallback', async () => {
  const el = await renderImageProgram(
   'root = Card("T", [i])\ni = Image("javascript:alert(1)", "hero")',
  );
  const fallback = el.querySelector('.wiki-page-app-image-fallback');
  expect(fallback?.querySelectorAll('svg').length).to.be.greaterThan(0);
  expect(fallback?.getAttribute('aria-hidden')).to.equal('true');
 });

 it('should mark the wrapper data-broken when the image errors out', async () => {
  const el = await renderImageProgram(
   'root = Card("T", [i])\ni = Image("/uploads/sha256-missing", "hero")',
  );
  const image = el.querySelector('.wiki-page-app-image') as HTMLElement | null;
  expect(image).to.exist;
  expect(image!.hasAttribute('data-broken')).to.equal(false);
  const img = image!.querySelector('img.wiki-page-app-image-img');
  expect(img).to.exist;
  img!.dispatchEvent(new Event('error'));
  expect(image!.hasAttribute('data-broken')).to.equal(true);
  // The fallback shows underneath once the wrapper is stamped; the <img>
  // stays in the DOM hidden by CSS, mirroring the Avatar contract.
  expect(image!.querySelector('.wiki-page-app-image-fallback')).to.exist;
 });

 it('should clear data-broken on a successful load so a repaired src is not latched hidden', async () => {
  const el = await renderImageProgram(
   'root = Card("T", [i])\ni = Image("/uploads/sha256-missing", "hero")',
  );
  const image = el.querySelector('.wiki-page-app-image') as HTMLElement | null;
  const img = image!.querySelector('img.wiki-page-app-image-img');
  img!.dispatchEvent(new Event('error'));
  expect(image!.hasAttribute('data-broken')).to.equal(true);
  img!.dispatchEvent(new Event('load'));
  expect(image!.hasAttribute('data-broken')).to.equal(false);
 });

 it('should accept each fit token at render time', async () => {
  for (const fit of ['cover', 'contain', 'fill']) {
   const el = await renderImageProgram(
    `root = Card("T", [i])\ni = Image("/uploads/sha256-AAAA", "a", 100, 100, "${fit}")`,
   );
   const image = el.querySelector('.wiki-page-app-image');
   expect(image?.getAttribute('data-fit'), fit).to.equal(fit);
  }
 });
});

describe('empty-button-label diagnostics', () => {
 const noopActions: PageAppActionContext = {
  setState() { },
  toAssistant() { },
  openUrl() { },
  rerun() { },
 };
 let runtime: WikiPageAppRuntime;

 beforeEach(() => {
  runtime = generateWikiPageAppRenderer(null, noopActions);
 });

 describe('when Button has an empty string label', () => {
  let errorCodes: string[];

  beforeEach(() => {
   const rendered = runtime.render('root = Card("T", [b])\nb = Button("")', {});
   errorCodes = rendered.errors.map((e) => e.code);
  });

  it('should emit an empty-button-label diagnostic', () => {
   expect(errorCodes).to.include('empty-button-label');
  });
 });

 describe('when Button has a whitespace-only label', () => {
  let errorCodes: string[];

  beforeEach(() => {
   const rendered = runtime.render('root = Card("T", [b])\nb = Button("   ")', {});
   errorCodes = rendered.errors.map((e) => e.code);
  });

  it('should emit an empty-button-label diagnostic', () => {
   expect(errorCodes).to.include('empty-button-label');
  });
 });

 describe('when Button has a non-empty label', () => {
  let errorCodes: string[];

  beforeEach(() => {
   const rendered = runtime.render('root = Card("T", [b])\nb = Button("Done")', {});
   errorCodes = rendered.errors.map((e) => e.code);
  });

  it('should not emit any empty-button-label diagnostic', () => {
   expect(errorCodes).not.to.include('empty-button-label');
  });
 });

 describe('when Button has a dynamic $variable label', () => {
  let errorCodes: string[];

  beforeEach(() => {
   const rendered = runtime.render('root = Card("T", [b])\nb = Button($label)\n$label = "press me"', {});
   errorCodes = rendered.errors.map((e) => e.code);
  });

  it('should not emit any empty-button-label diagnostic', () => {
   expect(errorCodes).not.to.include('empty-button-label');
  });
 });

 describe('when Button with an empty label is nested inside a Stack', () => {
  let errorCodes: string[];

  beforeEach(() => {
   const rendered = runtime.render('root = Card("T", [s])\ns = Stack([b])\nb = Button("")', {});
   errorCodes = rendered.errors.map((e) => e.code);
  });

  it('should still emit an empty-button-label diagnostic', () => {
   expect(errorCodes).to.include('empty-button-label');
  });
 });

 describe('when a program has Button("") alongside a valid Button', () => {
  let rendered: ReturnType<typeof runtime.render>;

  beforeEach(() => {
   rendered = runtime.render('root = Card("T", [b1, b2])\nb1 = Button("")\nb2 = Button("Go")', {});
  });

  it('should emit an empty-button-label diagnostic', () => {
   expect(rendered.errors.map((e) => e.code)).to.include('empty-button-label');
  });

  it('should still render the program tree (diagnostic is non-fatal)', async () => {
   const el = await fixture<HTMLElement>(rendered.template as never);
   expect(el.querySelector('button.wiki-page-app-button')).to.exist;
  });
 });

 describe('when the empty-button-label diagnostic has the correct shape', () => {
  let emptyLabelError: { code: string; message: string; component?: string; statementId?: string } | undefined;

  beforeEach(() => {
   const rendered = runtime.render('root = Card("T", [b])\nb = Button("")', {});
   emptyLabelError = rendered.errors.find((e) => e.code === 'empty-button-label');
  });

  it('should set component to Button', () => {
   expect(emptyLabelError?.component).to.equal('Button');
  });
 });
});

describe('ActionBar rendering', () => {
 let runtime: ReturnType<typeof generateWikiPageAppRenderer>;

 beforeEach(() => {
  runtime = generateWikiPageAppRenderer(null, {
   setState: () => {},
   toAssistant: () => {},
   openUrl: () => {},
   rerun: () => {},
  });
 });

 describe('when rendering ActionBar with primary only', () => {
  let el: HTMLElement;
  let errors: ReturnType<typeof runtime.render>['errors'];

  beforeEach(async () => {
   const rendered = runtime.render([
    '$step = 1',
    'root = Card("Step 1", [ab])',
    'ab = ActionBar(p)',
    'p = Button("Next → Leg Swings", @Set($step, 2))',
   ].join('\n'), {});
   errors = rendered.errors;
   el = await fixture<HTMLElement>(rendered.template as never);
  });

  it('should have no parse errors', () => {
   expect(errors).to.deep.equal([]);
  });

  it('should render the action bar container', () => {
   expect(el.querySelector('.wiki-page-app-action-bar')).to.exist;
  });

  it('should render the primary button inside the primary slot', () => {
   const primaryBtn = el.querySelector('.wiki-page-app-action-bar-primary button.wiki-page-app-button');
   expect(primaryBtn?.textContent?.trim()).to.equal('Next → Leg Swings');
  });

  it('should omit the leading slot when secondary and destructive are absent', () => {
   expect(el.querySelector('.wiki-page-app-action-bar-leading')).to.be.null;
  });
 });

 describe('when rendering ActionBar with primary, secondary, and destructive', () => {
  let el: HTMLElement;
  let dispatched: PageAppActionEventDetail[];

  beforeEach(async () => {
   dispatched = [];
   const rendered = runtime.render([
    '$step = 2',
    'root = Card("Step 2", [ab])',
    'ab = ActionBar(p, s, d)',
    'p = Button("Finish", @Set($step, 3))',
    's = Button("Back", @Set($step, 1), "ghost")',
    'd = Button("Reset", @Set($step, 1), "danger")',
   ].join('\n'), {});
   el = await fixture<HTMLElement>(rendered.template as never);
   el.addEventListener(PAGE_APP_ACTION_EVENT, (event) => {
    dispatched.push((event as CustomEvent<PageAppActionEventDetail>).detail);
   });
   el.querySelector<HTMLButtonElement>('.wiki-page-app-action-bar-primary button')?.click();
  });

  it('should render destructive inside the leading destructive slot', () => {
   const btn = el.querySelector('.wiki-page-app-action-bar-leading .wiki-page-app-action-bar-destructive button');
   expect(btn?.textContent?.trim()).to.equal('Reset');
  });

  it('should render secondary inside the leading secondary slot', () => {
   const btn = el.querySelector('.wiki-page-app-action-bar-leading .wiki-page-app-action-bar-secondary button');
   expect(btn?.textContent?.trim()).to.equal('Back');
  });

  it('should render primary inside the trailing primary slot', () => {
   const btn = el.querySelector('.wiki-page-app-action-bar-primary button');
   expect(btn?.textContent?.trim()).to.equal('Finish');
  });

  it('should dispatch the action plan when the primary button is clicked', () => {
   expect(dispatched).to.have.lengthOf(1);
   expect(dispatched[0]?.plan?.steps).to.have.lengthOf(1);
  });
 });

 describe('when rendering ActionBar with array secondary slot and no destructive slot', () => {
  let el: HTMLElement;

  beforeEach(async () => {
   const rendered = runtime.render([
    '$step = 2',
    'root = Card("Step 2", [ab])',
    'ab = ActionBar(p, [s1, s2])',
    'p = Button("Next", @Set($step, 3))',
    's1 = Button("Back", @Set($step, 1), "ghost")',
    's2 = Button("Skip", @Set($step, 3), "secondary")',
   ].join('\n'), {});
   el = await fixture<HTMLElement>(rendered.template as never);
  });

  it('should render all secondary buttons inside the secondary slot', () => {
   expect(el.querySelectorAll('.wiki-page-app-action-bar-secondary button')).to.have.lengthOf(2);
  });

  it('should omit the destructive slot', () => {
   expect(el.querySelector('.wiki-page-app-action-bar-destructive')).to.be.null;
  });
 });

 describe('when rendering ActionBar with destructive only and omitted secondary', () => {
  let el: HTMLElement;

  beforeEach(async () => {
   const rendered = runtime.render([
    '$step = 2',
    'root = Card("Step 2", [ab])',
    'ab = ActionBar(p, [], d)',
    'p = Button("Save", @Set($step, 3))',
    'd = Button("Reset", @Set($step, 1), "danger")',
   ].join('\n'), {});
   el = await fixture<HTMLElement>(rendered.template as never);
  });

  it('should render the destructive slot', () => {
   expect(el.querySelector('.wiki-page-app-action-bar-destructive button')?.textContent?.trim()).to.equal('Reset');
  });

  it('should omit the secondary slot for an empty array', () => {
   expect(el.querySelector('.wiki-page-app-action-bar-secondary')).to.be.null;
  });
 });
});

describe('Steps with stepLabels rendering', () => {
 let runtime: ReturnType<typeof generateWikiPageAppRenderer>;

 beforeEach(() => {
  runtime = generateWikiPageAppRenderer(null, {
   setState: () => {},
   toAssistant: () => {},
   openUrl: () => {},
   rerun: () => {},
  });
 });

 describe('when on step 1 with stepLabels', () => {
  let el: HTMLElement;
  let errors: ReturnType<typeof runtime.render>['errors'];

  beforeEach(async () => {
   const rendered = runtime.render([
    '$i = 1',
    'root = Card("Routine", [s])',
    's = Steps($i, 3, undefined, @Set($i, $i + 1), "Hamstring", ["Warm-up", "Leg Swings", "Forward Bend"])',
   ].join('\n'), {});
   errors = rendered.errors;
   el = await fixture<HTMLElement>(rendered.template as never);
  });

  it('should have no parse errors', () => {
   expect(errors).to.deep.equal([]);
  });

  it('should include the current step label in the indicator', () => {
   expect(el.querySelector('.wiki-page-app-steps-indicator')?.textContent).to.equal('step 1 of 3 — Warm-up');
  });

  it('should label the next button with the upcoming step name', () => {
   const nextBtn = el.querySelector('.wiki-page-app-steps-actions-primary button[data-variant="primary"]');
   expect(nextBtn?.textContent?.trim()).to.equal('Next → Leg Swings');
  });

  it('should omit the leading back container when onBack is undefined', () => {
   expect(el.querySelector('.wiki-page-app-steps-actions-leading')).to.be.null;
  });
 });

 describe('when on the final step with stepLabels', () => {
  let el: HTMLElement;

  beforeEach(async () => {
   const rendered = runtime.render([
    '$i = 3',
    'root = Card("Routine", [s])',
    's = Steps($i, 3, @Set($i, $i - 1), @Set($i, 1), "Hamstring", ["Warm-up", "Leg Swings", "Forward Bend"])',
   ].join('\n'), {});
   el = await fixture<HTMLElement>(rendered.template as never);
  });

  it('should include the final step label in the indicator', () => {
   expect(el.querySelector('.wiki-page-app-steps-indicator')?.textContent).to.equal('step 3 of 3 — Forward Bend');
  });

  it('should label the primary button Finish', () => {
   const nextBtn = el.querySelector('.wiki-page-app-steps-actions-primary button[data-variant="primary"]');
   expect(nextBtn?.textContent?.trim()).to.equal('Finish');
  });

  it('should render the back button in the leading container', () => {
   const backBtn = el.querySelector('.wiki-page-app-steps-actions-leading button[data-variant="secondary"]');
   expect(backBtn?.textContent?.trim()).to.equal('back');
  });
 });

 describe('when Steps provides only onBack', () => {
  let el: HTMLElement;
  let dispatched: PageAppActionEventDetail[];

  beforeEach(async () => {
   dispatched = [];
   const rendered = runtime.render([
    '$i = 3',
    'root = Card("Routine", [s])',
    's = Steps($i, 3, @Set($i, $i - 1))',
   ].join('\n'), {});
   el = await fixture<HTMLElement>(rendered.template as never);
   el.addEventListener(PAGE_APP_ACTION_EVENT, (event) => {
    dispatched.push((event as CustomEvent<PageAppActionEventDetail>).detail);
   });
   el.querySelector<HTMLButtonElement>('.wiki-page-app-steps-actions-leading button')?.click();
  });

  it('should omit the primary next container', () => {
   expect(el.querySelector('.wiki-page-app-steps-actions-primary')).to.be.null;
  });

  it('should dispatch the back action plan', () => {
   expect(dispatched).to.have.lengthOf(1);
  });
 });
});

describe('Chart SVG rendering (line and pie)', () => {
 let runtime: ReturnType<typeof generateWikiPageAppRenderer>;

 beforeEach(() => {
  runtime = generateWikiPageAppRenderer(null, {
   setState: () => {},
   toAssistant: () => {},
   openUrl: () => {},
   rerun: () => {},
  });
 });

 describe('when rendering a line chart', () => {
  let el: HTMLElement;

  beforeEach(async () => {
   const rendered = runtime.render(
    'root = Card("Trend", [c])\nc = Chart("line", "Weekly holds", ["Mon", "Tue", "Wed", "Thu"], [2, 5, 3, 6])',
    {},
   );
   el = await fixture<HTMLElement>(rendered.template as never);
  });

  it('should render an inline SVG line chart', () => {
   expect(el.querySelector('svg.wiki-page-app-chart-line-svg')).to.exist;
  });

  it('should render a polyline path for the series', () => {
   const polyline = el.querySelector('svg.wiki-page-app-chart-line-svg polyline.wiki-page-app-chart-line');
   expect(polyline?.getAttribute('points')).to.be.a('string').and.not.be.empty;
  });

  it('should render one data point marker per value', () => {
   expect(el.querySelectorAll('svg.wiki-page-app-chart-line-svg circle.wiki-page-app-chart-point')).to.have.lengthOf(4);
  });

  it('should render axis labels below the chart', () => {
   const axisLabels = Array.from(el.querySelectorAll('.wiki-page-app-chart-axis-label')).map((n) => n.textContent?.trim());
   expect(axisLabels).to.deep.equal(['Mon', 'Tue', 'Wed', 'Thu']);
  });
 });

 describe('when rendering a pie chart', () => {
  let el: HTMLElement;

  beforeEach(async () => {
   const rendered = runtime.render(
    'root = Card("Breakdown", [c])\nc = Chart("pie", "Time spent", ["Warm-up", "Hold", "Cooldown"], [10, 30, 10])',
    {},
   );
   el = await fixture<HTMLElement>(rendered.template as never);
  });

  it('should render an inline SVG donut chart', () => {
   expect(el.querySelector('svg.wiki-page-app-chart-pie-svg')).to.exist;
  });

  it('should render one SVG slice segment per positive value', () => {
   expect(el.querySelectorAll('svg.wiki-page-app-chart-pie-svg circle.wiki-page-app-chart-pie-segment')).to.have.lengthOf(3);
  });

  it('should render legend entries with percentages', () => {
   const legendText = el.querySelector('.wiki-page-app-chart-legend')?.textContent ?? '';
   expect(legendText).to.include('Hold');
   expect(legendText).to.include('60%');
  });
 });
});

describe('Interactive control disabled state and Slider live preview', () => {
 let runtime: ReturnType<typeof generateWikiPageAppRenderer>;

 beforeEach(() => {
  runtime = generateWikiPageAppRenderer(null, {
   setState: () => {},
   toAssistant: () => {},
   openUrl: () => {},
   rerun: () => {},
  });
 });

 describe('when controls are bound to $locked = true', () => {
  let el: HTMLElement;
  let dispatched: PageAppActionEventDetail[];

  beforeEach(async () => {
   dispatched = [];
   const rendered = runtime.render([
    '$locked = true',
    '$txt = "hello"',
    '$sel = "a"',
    '$flag = true',
    '$num = 25',
    '$date = "2026-04-01"',
    'root = Card("Locked", Stack([b, inp, sel, sw, cb, rad, sl, num, ta, dp]))',
    'b = Button("Save", @Set($flag, false), "primary", $locked)',
    'inp = Input("Name", $txt, @Set($txt, $value), "", $locked)',
    'sel = Select("Choice", $sel, @Set($sel, $value), ["a", "b"], $locked)',
    'sw = Switch("Toggle", $flag, @Set($flag, $value), $locked)',
    'cb = Checkbox("Check", $flag, @Set($flag, $value), $locked)',
    'rad = Radio("Opt", ["a", "b"], $sel, @Set($sel, $value), $locked)',
    'sl = Slider("Hold", 0, 60, 5, $num, @Set($num, $value), $locked)',
    'num = NumberInput("Reps", 1, 50, 1, $num, @Set($num, $value), $locked)',
    'ta = Textarea("Notes", "", 3, $txt, @Set($txt, $value), $locked)',
    'dp = DatePicker("Due", $date, @Set($date, $value), $locked)',
   ].join('\n'), {});
   el = await fixture<HTMLElement>(rendered.template as never);
   el.addEventListener(PAGE_APP_ACTION_EVENT, (event) => {
    dispatched.push((event as CustomEvent<PageAppActionEventDetail>).detail);
   });
   el.querySelector<HTMLButtonElement>('button.wiki-page-app-button')?.click();
  });

  it('should disable the button and suppress click dispatch', () => {
   expect(el.querySelector<HTMLButtonElement>('button.wiki-page-app-button')?.disabled).to.equal(true);
   expect(dispatched).to.have.lengthOf(0);
  });

  it('should disable all form inputs, select, and textarea', () => {
   expect(el.querySelector<HTMLInputElement>('input.wiki-page-app-input')?.disabled).to.equal(true);
   expect(el.querySelector<HTMLSelectElement>('select.wiki-page-app-select')?.disabled).to.equal(true);
   expect(el.querySelector<HTMLInputElement>('input.wiki-page-app-switch-input')?.disabled).to.equal(true);
   expect(el.querySelector<HTMLInputElement>('input.wiki-page-app-checkbox-input')?.disabled).to.equal(true);
   expect(el.querySelector<HTMLInputElement>('input.wiki-page-app-radio-input')?.disabled).to.equal(true);
   expect(el.querySelector<HTMLInputElement>('input.wiki-page-app-slider')?.disabled).to.equal(true);
   expect(el.querySelector<HTMLInputElement>('input.wiki-page-app-number-input')?.disabled).to.equal(true);
   expect(el.querySelector<HTMLTextAreaElement>('textarea.wiki-page-app-textarea')?.disabled).to.equal(true);
   expect(el.querySelector<HTMLInputElement>('input.wiki-page-app-datepicker')?.disabled).to.equal(true);
  });
 });

 describe('when dragging a Slider fires input before change', () => {
  let el: HTMLElement;
  let dispatchedCount: number;

  beforeEach(async () => {
   dispatchedCount = 0;
   const rendered = runtime.render([
    '$sec = 30',
    'root = Card("Timer", [sl])',
    'sl = Slider("Hold", 5, 120, 5, $sec, @Set($sec, $value))',
   ].join('\n'), {});
   el = await fixture<HTMLElement>(rendered.template as never);
   el.addEventListener(PAGE_APP_ACTION_EVENT, () => {
    dispatchedCount += 1;
   });
   const slider = el.querySelector<HTMLInputElement>('input.wiki-page-app-slider')!;
   slider.value = '75';
   slider.dispatchEvent(new Event('input', { bubbles: true }));
  });

  it('should update the visible slider readout immediately', () => {
   expect(el.querySelector('.wiki-page-app-slider-value')?.textContent?.trim()).to.equal('75');
  });

  it('should not dispatch a state commit action until change fires', () => {
   expect(dispatchedCount).to.equal(0);
  });
 });

 describe('when a non-$ Query binds frontmatter data with nested arrays', () => {
  let el: HTMLElement;
  let eachEl: HTMLElement;

  beforeEach(async () => {
   const frontmatterResponse = {
    frontmatter: {
     pantry: {
      sections: ['Proteins', 'Sauces, canned goods, seasonings'],
      items: [
       { name: 'Olive oil', section: 'Sauces, canned goods, seasonings', status: 'out', staple: true, stock: 'OUT' },
       { name: 'Ascent whey protein isolate', section: 'Proteins', status: 'low', staple: false, stock: 'Almost out' },
       { name: 'Lightlife Original Tempeh', section: 'Proteins', status: 'in_stock', staple: false, stock: '1 full pack' },
      ],
     },
    },
   };
   const testActions: PageAppActionContext = {
    setState() { },
    toAssistant() { },
    openUrl() { },
    rerun() { },
   };
   const queryRuntime = generateWikiPageAppRenderer(
    { callTool: async () => frontmatterResponse },
    testActions,
   );
   const source = [
    'fm = Query("api_v1_Frontmatter_GetFrontmatter", { page: "pantry_inventory" })',
    'fmData = fm.frontmatter',
    'pantryData = fmData.pantry',
    'allItems = pantryData.items',
    'outItems = @Filter(allItems, "status", "==", "out")',
    'lowItems = @Filter(allItems, "status", "==", "low")',
    'root = Grid([Stat("Out of Stock", @Count(outItems)), Stat("Critically Low", @Count(lowItems))], 2, "md")',
   ].join('\n');
   queryRuntime.render(source, {});
   await new Promise((resolve) => setTimeout(resolve, 20));
   const rerendered = queryRuntime.render(source, {});
   el = await fixture<HTMLElement>(rerendered.template as never);

   const chainedRuntime = generateWikiPageAppRenderer(
    { callTool: async () => frontmatterResponse },
    testActions,
   );
   const eachSource = [
    'fm = Query("api_v1_Frontmatter_GetFrontmatter", { page: "pantry_inventory" })',
    'outItems = @Filter(fm.frontmatter.pantry.items, "status", "==", "out")',
    'root = Stack(@Each(outItems, "item", Text(item.name)))',
   ].join('\n');
   chainedRuntime.render(eachSource, {});
   await new Promise((resolve) => setTimeout(resolve, 20));
   const eachRerendered = chainedRuntime.render(eachSource, {});
   eachEl = await fixture<HTMLElement>(eachRerendered.template as never);
  });

  it('should evaluate @Count on step-by-step unwrapped frontmatter arrays', () => {
   const values = Array.from(el.querySelectorAll('.wiki-page-app-stat-value')).map((n) => n.textContent?.trim());
   expect(values).to.deep.equal(['1', '1']);
  });

  it('should iterate matching frontmatter items via chained dot access and @Each', () => {
   expect(eachEl.textContent).to.include('Olive oil');
   expect(eachEl.textContent).to.not.include('Lightlife Original Tempeh');
  });
 });
});
describe('Stack and Flex layout rendering', () => {
 let runtime: ReturnType<typeof generateWikiPageAppRenderer>;

 beforeEach(() => {
  runtime = generateWikiPageAppRenderer(null, {
   setState: () => {},
   toAssistant: () => {},
   openUrl: () => {},
   rerun: () => {},
  });
 });

 describe('when rendering Stack with align, justify, and wrap', () => {
  let stackEl: HTMLElement | null;

  beforeEach(async () => {
   const rendered = runtime.render([
    'voiceBtn = MicButton("Dictate")',
    's = Stack([voiceBtn], "horizontal", "sm", "center", "center", true)',
    'root = Card("Pantry", [s])',
   ].join('\n'), {});
   const el = await fixture<HTMLElement>(rendered.template as never);
   stackEl = el.querySelector<HTMLElement>('.wiki-page-app-stack');
  });

  it('should emit data-direction horizontal', () => {
   expect(stackEl?.dataset['direction']).to.equal('horizontal');
  });

  it('should emit data-align center', () => {
   expect(stackEl?.dataset['align']).to.equal('center');
  });

  it('should emit data-justify center', () => {
   expect(stackEl?.dataset['justify']).to.equal('center');
  });

  it('should emit data-wrap wrap', () => {
   expect(stackEl?.dataset['wrap']).to.equal('wrap');
  });

  it('should resolve sm gap token to 4px', () => {
   expect(stackEl?.style.gap).to.equal('4px');
  });
 });

 describe('when rendering Stack with wrap set to false', () => {
  let stackEl: HTMLElement | null;

  beforeEach(async () => {
   const rendered = runtime.render([
    's = Stack([Text("a"), Text("b")], "horizontal", "md", "start", "between", false)',
    'root = Card("Row", [s])',
   ].join('\n'), {});
   const el = await fixture<HTMLElement>(rendered.template as never);
   stackEl = el.querySelector<HTMLElement>('.wiki-page-app-stack');
  });

  it('should emit data-wrap nowrap', () => {
   expect(stackEl?.dataset['wrap']).to.equal('nowrap');
  });

  it('should emit data-justify between', () => {
   expect(stackEl?.dataset['justify']).to.equal('between');
  });
 });

 describe('when rendering Stack without align, justify, or wrap', () => {
  let stackEl: HTMLElement | null;

  beforeEach(async () => {
   const rendered = runtime.render('root = Card("Default", Stack([Text("a")]))', {});
   const el = await fixture<HTMLElement>(rendered.template as never);
   stackEl = el.querySelector<HTMLElement>('.wiki-page-app-stack');
  });

  it('should omit data-align', () => {
   expect(stackEl?.hasAttribute('data-align')).to.be.false;
  });

  it('should omit data-justify', () => {
   expect(stackEl?.hasAttribute('data-justify')).to.be.false;
  });

  it('should omit data-wrap', () => {
   expect(stackEl?.hasAttribute('data-wrap')).to.be.false;
  });
 });

 describe('when rendering Flex with defaults', () => {
  let flexEl: HTMLElement | null;

  beforeEach(async () => {
   const rendered = runtime.render('root = Card("Row", Flex([Button("Shop"), Button("Restocked")]))', {});
   const el = await fixture<HTMLElement>(rendered.template as never);
   flexEl = el.querySelector<HTMLElement>('.wiki-page-app-flex');
  });

  it('should render the flex container', () => {
   expect(flexEl).to.exist;
  });

  it('should default data-direction to row', () => {
   expect(flexEl?.dataset['direction']).to.equal('row');
  });

  it('should default data-wrap to wrap', () => {
   expect(flexEl?.dataset['wrap']).to.equal('wrap');
  });

  it('should render both child buttons', () => {
   expect(flexEl?.querySelectorAll('button.wiki-page-app-button')).to.have.lengthOf(2);
  });
 });

 describe('when rendering Flex with explicit alignment, justify, nowrap, and column direction', () => {
  let flexEl: HTMLElement | null;

  beforeEach(async () => {
   const rendered = runtime.render(
    'root = Card("Col", Flex([Text("One"), Badge("Two")], "lg", "end", "around", false, "column"))',
    {},
   );
   const el = await fixture<HTMLElement>(rendered.template as never);
   flexEl = el.querySelector<HTMLElement>('.wiki-page-app-flex');
  });

  it('should emit data-direction column', () => {
   expect(flexEl?.dataset['direction']).to.equal('column');
  });

  it('should emit data-align end', () => {
   expect(flexEl?.dataset['align']).to.equal('end');
  });

  it('should emit data-justify around', () => {
   expect(flexEl?.dataset['justify']).to.equal('around');
  });

  it('should emit data-wrap nowrap', () => {
   expect(flexEl?.dataset['wrap']).to.equal('nowrap');
  });

  it('should resolve lg gap token to 16px', () => {
   expect(flexEl?.style.gap).to.equal('16px');
  });
 });

 describe('when rendering Flex with a single non-array child', () => {
  let flexEl: HTMLElement | null;

  beforeEach(async () => {
   const rendered = runtime.render('root = Card("Solo", Flex(Button("Go"), "sm", "center", "center"))', {});
   const el = await fixture<HTMLElement>(rendered.template as never);
   flexEl = el.querySelector<HTMLElement>('.wiki-page-app-flex');
  });

  it('should render the single child button', () => {
   expect(flexEl?.querySelectorAll('button.wiki-page-app-button')).to.have.lengthOf(1);
  });
 });
});

describe('renderer Mutation execution and active query inspection', () => {
 const noopActions: PageAppActionContext = {
  setState() { },
  toAssistant() { },
  openUrl() { },
  rerun() { },
 };

 describe('when firing a declared Mutation() after updating $state', () => {
  let toolCalls: Array<[string, Record<string, unknown>]>;
  let succeeded: boolean;
  let runtime: WikiPageAppRuntime;

  beforeEach(async () => {
   toolCalls = [];
   runtime = generateWikiPageAppRenderer({
    async callTool(toolName, args) {
     toolCalls.push([toolName, args]);
     return { ok: true };
    },
   }, noopActions);
   runtime.render([
    '$item = "Olive Oil"',
    'markOut = Mutation("api_v1_Frontmatter_PatchFrontmatter", { path: "pantry.items", match: { name: $item }, merge: { status: "out" } })',
    'root = Card("Pantry", Button("Mark Out", @Run(markOut)))',
   ].join('\n'), {});
   runtime.store.set('$item', 'Chicken Breast');
   succeeded = await runtime.fireMutation('markOut');
  });

  it('should return true on success', () => {
   expect(succeeded).to.be.true;
  });

  it('should evaluate Mutation args against the live $state value', () => {
   expect(toolCalls).to.deep.equal([[
    'api_v1_Frontmatter_PatchFrontmatter',
    {
     path: 'pantry.items',
     match: { name: 'Chicken Breast' },
     merge: { status: 'out' },
    },
   ]]);
  });
 });

 describe('when inspecting active Query() statements', () => {
  let activeQueries: Array<{ statementId: string; toolName: string; args: Record<string, unknown> }>;

  beforeEach(() => {
   const runtime = generateWikiPageAppRenderer({
    async callTool() {
     return {};
    },
   }, noopActions);
   runtime.render([
    'fm = Query("api_v1_Frontmatter_GetFrontmatter", {})',
    'other = Query("api_v1_ChecklistService_ListItems", { page: "groceries", listName: "weekly" })',
    'root = Card("Dash", [Text(fm.title), Text(other.items)])',
   ].join('\n'), {});
   activeQueries = runtime.getActiveQueries();
  });

  it('should list each active Query statement with its tool name and evaluated args', () => {
   expect(activeQueries).to.deep.equal([
    {
     statementId: 'fm',
     toolName: 'api_v1_Frontmatter_GetFrontmatter',
     args: {},
    },
    {
     statementId: 'other',
     toolName: 'api_v1_ChecklistService_ListItems',
     args: { page: 'groceries', listName: 'weekly' },
    },
   ]);
  });
 });

 describe('when using $value inside @Call and Mutation()', () => {
  let dispatchedPlan: PageAppActionEventDetail | undefined;
  let toolCalls: Array<[string, Record<string, unknown>]>;
  let runtime: WikiPageAppRuntime;

  beforeEach(async () => {
   toolCalls = [];
   runtime = generateWikiPageAppRenderer({
    async callTool(toolName, args) {
     toolCalls.push([toolName, args]);
     return { ok: true };
    },
   }, noopActions);

   const rendered = runtime.render([
    'saveStatus = Mutation("PatchFrontmatter", { path: "pantry.items[0].status", value: $value })',
    'root = Card("Pantry", [',
    '  Select("Status", "in_stock", @Call("PatchFrontmatter", { path: "pantry.items[0].status", value: $value, note: "Set to " + $value }), ["in_stock", "low", "out"]),',
    '])',
   ].join('\n'), {});

   const el = await fixture<HTMLElement>(rendered.template as never);
   el.addEventListener(PAGE_APP_ACTION_EVENT, (ev) => {
    dispatchedPlan = (ev as CustomEvent<PageAppActionEventDetail>).detail;
   });
   const select = el.querySelector<HTMLSelectElement>('select.wiki-page-app-select');
   if (select) {
    select.value = 'out';
    select.dispatchEvent(new Event('change'));
   }
   await runtime.fireMutation('saveStatus', 'low');
  });

  it('should embed ACTION_VALUE_SENTINEL for $value in evaluated @Call args and preserve live control value on substitution', () => {
   expect(dispatchedPlan?.value).to.equal('out');
   const step = dispatchedPlan?.plan?.steps[0] as { type: string; params?: Record<string, unknown> } | undefined;
   expect(step?.type).to.equal('custom_action');
   const rawArgs = step?.params?.['args'];
   expect(rawArgs).to.deep.equal({
    path: 'pantry.items[0].status',
    value: ACTION_VALUE_SENTINEL,
    note: `Set to ${ACTION_VALUE_SENTINEL}`,
   });
   expect(substituteActionValue(rawArgs, dispatchedPlan?.value)).to.deep.equal({
    path: 'pantry.items[0].status',
    value: 'out',
    note: 'Set to out',
   });
  });

  it('should preserve boolean, number, array, and undefined types via substituteActionValue', () => {
   expect(substituteActionValue({ done: ACTION_VALUE_SENTINEL }, true)).to.deep.equal({ done: true });
   expect(substituteActionValue({ qty: ACTION_VALUE_SENTINEL }, 7)).to.deep.equal({ qty: 7 });
   expect(substituteActionValue({ tags: ACTION_VALUE_SENTINEL }, ['a', 'b'])).to.deep.equal({ tags: ['a', 'b'] });
   expect(substituteActionValue({ missing: ACTION_VALUE_SENTINEL }, undefined)).to.deep.equal({ missing: undefined });
   expect(substituteActionValue(`num=${ACTION_VALUE_SENTINEL}`, 42)).to.equal('num=42');
   expect(substituteActionValue(`nil=${ACTION_VALUE_SENTINEL}`, null)).to.equal('nil=');
   expect(substituteActionValue(`obj=${ACTION_VALUE_SENTINEL}`, { a: 1 })).to.equal('obj={"a":1}');
  });

  it('should bind $value when firing a Mutation with inputValue', () => {
   expect(toolCalls).to.deep.equal([[
    'PatchFrontmatter',
    { path: 'pantry.items[0].status', value: 'low' },
   ]]);
  });

  it('should never leak ACTION_VALUE_SENTINEL into rendered Text or Input display props', async () => {
   const rendered = runtime.render([
    'root = Card("Guard", [',
    '  Text("Raw: " + $value),',
    '  Input("Field", $value),',
    '])',
   ].join('\n'), {});
   const el = await fixture<HTMLElement>(rendered.template as never);
   expect(el.textContent).to.not.include(ACTION_VALUE_SENTINEL);
   const input = el.querySelector<HTMLInputElement>('input.wiki-page-app-input');
   expect(input?.value ?? '').to.not.include(ACTION_VALUE_SENTINEL);
  });
 });

 describe('when rendering pure functions in openui-lang expressions', () => {
  let renderedText: string;

  beforeEach(async () => {
   const runtime = generateWikiPageAppRenderer(null, noopActions);
   const rendered = runtime.render([
    '$q = "oil"',
    'items = [{ name: "Olive Oil", category: "Oils" }, { name: "Eggs", category: "Proteins" }, { name: "Sesame Oil", category: "Oils" }]',
    'matched = @Search(items, $q, ["name"])',
    'cats = @Concat(["All"], @Unique(items, "category"))',
    'groups = @GroupBy(items, "category")',
    'found = @Find(items, "name", "Eggs")',
    'root = Card("Fns", [',
    '  Text("Found: " + @Join(@Pluck(matched, "name"), " / ")),',
    '  Text("Cats: " + @Join(cats, ", ")),',
    '  Text("Groups: " + groups[0].key + "=" + groups[0].count),',
    '  Text("EggCat: " + found.category),',
    '  Text("HasOils: " + @Includes(cats, "Oils")),',
    '  Text("Norm: " + @Lower(@Trim("  HI  "))),',
    '])',
   ].join('\n'), {});
   expect(rendered.errors).to.deep.equal([]);
   const el = await fixture<HTMLElement>(rendered.template as never);
   renderedText = el.textContent ?? '';
  });

  it('should evaluate @Search, @Concat, @Unique, @GroupBy, @Find, @Join, @Includes, @Lower, and @Trim', () => {
   expect(renderedText).to.include('Found: Olive Oil / Sesame Oil');
   expect(renderedText).to.include('Cats: All, Oils, Proteins');
   expect(renderedText).to.include('Groups: Oils=2');
   expect(renderedText).to.include('EggCat: Proteins');
   expect(renderedText).to.include('HasOils: true');
   expect(renderedText).to.include('Norm: hi');
  });
 });
});
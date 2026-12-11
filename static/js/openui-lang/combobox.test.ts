/**
 * Unit and integration tests for `Combobox` (`<wiki-page-app-combobox>`) and
 * the `@Pluck` array builtin (Issue #1606).
 */
import { expect, fixture } from '@open-wc/testing';
import {
 generateWikiPageAppRenderer,
 PAGE_APP_ACTION_EVENT,
 type PageAppActionContext,
} from './renderer.js';
import { filterComboboxOptions, type WikiPageAppCombobox } from './combobox.js';
import type { PageAppActionEventDetail } from './library.js';

const noopActions: PageAppActionContext = {
 setState() { },
 toAssistant() { },
 openUrl() { },
 rerun() { },
};

describe('filterComboboxOptions', () => {
 describe('when query is empty', () => {
  let result: string[];

  beforeEach(() => {
   result = filterComboboxOptions(['Eggs', 'Lemons', 'FAGE yogurt'], '');
  });

  it('should return all options in original order', () => {
   expect(result).to.deep.equal(['Eggs', 'Lemons', 'FAGE yogurt']);
  });
 });

 describe('when query matches both prefixes and substrings case-insensitively', () => {
  let result: string[];

  beforeEach(() => {
   result = filterComboboxOptions(['Olive oil', 'FAGE yogurt', 'Yogurt parfait', 'Eggs'], 'yogurt');
  });

  it('should rank prefix matches ahead of substring matches', () => {
   expect(result).to.deep.equal(['Yogurt parfait', 'FAGE yogurt']);
  });
 });
});

describe('Combobox and @Pluck integration', () => {
 describe('when Combobox receives reactive options from Query + @Pluck', () => {
  let el: HTMLElement;
  let combobox: WikiPageAppCombobox;
  let input: HTMLInputElement;
  let dispatched: PageAppActionEventDetail[];

  beforeEach(async () => {
   dispatched = [];
   const runtime = generateWikiPageAppRenderer(
    {
     callTool: async () => ({
      frontmatter: {
       pantry: {
        items: [
         { name: 'Eggs', status: 'in_stock' },
         { name: 'Lemons', status: 'low' },
         { name: 'FAGE yogurt', status: 'out' },
         { name: 'Eggs', status: 'in_stock' },
        ],
       },
      },
     }),
    },
    noopActions,
   );
   const source = [
    '$itemName = ""',
    'fm = Query("api_v1_Frontmatter_GetFrontmatter", { page: "pantry_inventory" })',
    'itemNames = @Pluck(fm.frontmatter.pantry.items, "name")',
    'itemInput = Combobox("Item name (e.g. Eggs, Lemons, FAGE yogurt)", $itemName, @Set($itemName, $value), itemNames, true, "Item Name")',
    'root = Card("Quick Update", [itemInput])',
   ].join('\n');

   runtime.render(source, {});
   await new Promise((resolve) => setTimeout(resolve, 20));
   const rerendered = runtime.render(source, {});
   expect(rerendered.errors).to.deep.equal([]);

   el = await fixture<HTMLElement>(rerendered.template as never);
   el.addEventListener(PAGE_APP_ACTION_EVENT, (ev) => {
    dispatched.push((ev as CustomEvent<PageAppActionEventDetail>).detail);
   });
   combobox = el.querySelector('wiki-page-app-combobox') as WikiPageAppCombobox;
   await combobox.updateComplete;
   input = combobox.shadowRoot?.querySelector<HTMLInputElement>('input.input') as HTMLInputElement;
  });

  it('should render the placeholder and label', () => {
   expect(input.placeholder).to.equal('Item name (e.g. Eggs, Lemons, FAGE yogurt)');
   expect(combobox.shadowRoot?.querySelector('.label')?.textContent?.trim()).to.equal('Item Name');
  });

  it('should populate options via @Pluck from the Query frontmatter items', () => {
   expect(combobox.options).to.deep.equal(['Eggs', 'Lemons', 'FAGE yogurt', 'Eggs']);
  });

  describe('when the user focuses and types a substring', () => {
   let optionTexts: string[];

   beforeEach(async () => {
    input.dispatchEvent(new FocusEvent('focus'));
    input.value = 'yogurt';
    input.dispatchEvent(new Event('input', { bubbles: true }));
    await combobox.updateComplete;
    optionTexts = Array.from(combobox.shadowRoot?.querySelectorAll('li.option') ?? []).map(
     (li) => li.textContent?.trim() ?? '',
    );
   });

   it('should filter visible dropdown options to matching items', () => {
    expect(optionTexts).to.deep.equal(['FAGE yogurt']);
   });
  });

  describe('when the user clicks a suggested option', () => {
   beforeEach(async () => {
    input.dispatchEvent(new FocusEvent('focus'));
    await combobox.updateComplete;
    const options = combobox.shadowRoot?.querySelectorAll<HTMLLIElement>('li.option');
    options?.[1]?.dispatchEvent(new MouseEvent('mousedown', { bubbles: true, cancelable: true }));
    options?.[1]?.click();
    await combobox.updateComplete;
   });

   it('should dispatch onChange with the chosen option value', () => {
    expect(dispatched).to.have.lengthOf(1);
    expect(dispatched[0]?.value).to.equal('Lemons');
   });

   it('should update the visible input value', () => {
    expect(input.value).to.equal('Lemons');
   });
  });

  describe('when the user selects an option via ArrowDown and Enter', () => {
   beforeEach(async () => {
    input.dispatchEvent(new FocusEvent('focus'));
    await combobox.updateComplete;
    input.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true }));
    await combobox.updateComplete;
    input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
    await combobox.updateComplete;
   });

   it('should commit the highlighted option', () => {
    expect(dispatched).to.have.lengthOf(1);
    expect(dispatched[0]?.value).to.equal('Eggs');
   });
  });

  describe('when the user types a brand-new custom value with allowCustom true', () => {
   beforeEach(async () => {
    input.dispatchEvent(new FocusEvent('focus'));
    input.value = 'Organic Oat Milk';
    input.dispatchEvent(new Event('input', { bubbles: true }));
    await combobox.updateComplete;
   });

   it('should dispatch a debounced live update on keystroke so reactive validation responds immediately', () => {
    expect(dispatched).to.have.lengthOf(1);
    expect(dispatched[0]?.value).to.equal('Organic Oat Milk');
    expect(dispatched[0]?.debounceFlush).to.be.true;
   });

   describe('when the input blurs after typing', () => {
    beforeEach(async () => {
     input.dispatchEvent(new FocusEvent('blur'));
     await combobox.updateComplete;
    });

    it('should dispatch an immediate flush commit with the custom value', () => {
     expect(dispatched).to.have.lengthOf(2);
     expect(dispatched[1]?.value).to.equal('Organic Oat Milk');
     expect(dispatched[1]?.debounceFlush).to.be.undefined;
    });
   });
  });
 });

 describe('when allowCustom is false', () => {
  let combobox: WikiPageAppCombobox;
  let input: HTMLInputElement;
  let dispatched: PageAppActionEventDetail[];

  beforeEach(async () => {
   dispatched = [];
   const runtime = generateWikiPageAppRenderer(null, noopActions);
   const rendered = runtime.render([
    '$choice = "Eggs"',
    'cb = Combobox("Pick", $choice, @Set($choice, $value), ["Eggs", "Lemons"], false)',
    'root = Card("Strict", [cb])',
   ].join('\n'), {});
   const el = await fixture<HTMLElement>(rendered.template as never);
   el.addEventListener(PAGE_APP_ACTION_EVENT, (ev) => {
    dispatched.push((ev as CustomEvent<PageAppActionEventDetail>).detail);
   });
   combobox = el.querySelector('wiki-page-app-combobox') as WikiPageAppCombobox;
   await combobox.updateComplete;
   input = combobox.shadowRoot?.querySelector<HTMLInputElement>('input.input') as HTMLInputElement;
  });

  describe('when an unknown value is blurred', () => {
   beforeEach(async () => {
    input.dispatchEvent(new FocusEvent('focus'));
    input.value = 'NotInList';
    input.dispatchEvent(new Event('input', { bubbles: true }));
    input.dispatchEvent(new FocusEvent('blur'));
    await combobox.updateComplete;
   });

   it('should revert to the previous valid value without dispatching', () => {
    expect(input.value).to.equal('Eggs');
    expect(dispatched).to.have.lengthOf(0);
   });
  });

  describe('when a case-insensitive matching option is blurred', () => {
   beforeEach(async () => {
    input.dispatchEvent(new FocusEvent('focus'));
    input.value = 'lemons';
    input.dispatchEvent(new Event('input', { bubbles: true }));
    input.dispatchEvent(new FocusEvent('blur'));
    await combobox.updateComplete;
   });

   it('should commit the canonical option casing', () => {
    expect(dispatched).to.have.lengthOf(1);
    expect(dispatched[0]?.value).to.equal('Lemons');
    expect(input.value).to.equal('Lemons');
   });
  });
 });

 describe('when @Pluck traverses nested dot paths and skips missing values', () => {
  let textOutput: string;

  beforeEach(async () => {
   const runtime = generateWikiPageAppRenderer(
    {
     callTool: async () => ({
      items: [
       { meta: { label: 'Alpha' } },
       { meta: null },
       { meta: { label: 'Beta' } },
      ],
     }),
    },
    noopActions,
   );
   const source = [
    'res = Query("api_v1_Frontmatter_GetFrontmatter", { page: "p" })',
    'labels = @Pluck(res.items, "meta.label")',
    'root = Card("Pluck", [Text("count=" + @Count(labels)), List(labels)])',
   ].join('\n');
   runtime.render(source, {});
   await new Promise((resolve) => setTimeout(resolve, 20));
   const rerendered = runtime.render(source, {});
   const el = await fixture<HTMLElement>(rerendered.template as never);
   textOutput = el.textContent ?? '';
  });

  it('should extract nested values and skip nulls', () => {
   expect(textOutput).to.include('count=2');
   expect(textOutput).to.include('Alpha');
   expect(textOutput).to.include('Beta');
  });
 });
});

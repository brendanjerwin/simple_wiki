/**
 * Tests for the wiki component library over @openuidev/lang-core.
 */
import { expect } from '@open-wc/testing';
import { useFakeTimers, type SinonFakeTimers } from 'sinon';
import {
 createParser,
 createStore,
 evaluateRoot,
 type ElementNode,
 type Library,
 type LibraryJSONSchema,
 type Parser,
} from '@openuidev/lang-core';
import {
 createLibraryDefinition,
 formatRemaining,
 generateWikiSystemPrompt,
 ICON_LIBRARY,
 ICON_NAMES,
 interpolateMicTemplate,
 PAGE_APP_ACTION_EVENT,
 WIKI_LIBRARY_VERSION,
 WIKI_ROOT_COMPONENT,
 WIKI_TOOLS,
 wikiLibrary,
} from './library.js';
import type {
 PageAppActionEventDetail,
 WikiPageAppCountdown,
 WikiPageAppMicButton,
} from './library.js';

describe('wikiLibrary', () => {
 it('should export the wiki-core@10 version id', () => {
  expect(WIKI_LIBRARY_VERSION).to.equal('wiki-core@10');
  expect(wikiLibrary.id).to.equal(WIKI_LIBRARY_VERSION);
 });

 it('should use Card as the library root and the parser entry', () => {
  expect(WIKI_ROOT_COMPONENT).to.equal('Card');
  expect(wikiLibrary.root).to.equal('Card');
 });

 it('should expose the built-in and wiki-native components', () => {
  const names = Object.keys(wikiLibrary.components);
  for (const name of ['Card', 'Stack', 'Flex', 'Text', 'Table', 'Chart', 'Input', 'Select', 'Button', 'Checklist', 'Map', 'Survey', 'Countdown', 'Progress', 'Steps', 'Tooltip', 'MicButton', 'ActionBar']) {
   expect(names, name).to.include(name);
  }
 });

 it('should produce a JSON schema whose properties name every composable component', () => {
  const schema: LibraryJSONSchema = wikiLibrary.toJSONSchema();
  const props = schema.properties ?? {};
  for (const name of ['Card', 'Stack', 'Flex', 'Text', 'Table', 'Chart', 'Input', 'Select', 'Button', 'Checklist', 'Map', 'Survey', 'Countdown', 'Progress', 'Steps', 'Tooltip', 'MicButton', 'ActionBar']) {
   expect(Object.keys(props), name).to.include(name);
  }
 });

 it('should describe child slots as arrays accepting sub-components', () => {
  const schema: LibraryJSONSchema = wikiLibrary.toJSONSchema();
  const defs = schema.$defs ?? {};
  const stack = defs['Stack'] ?? {};
  const properties = stack['properties'] ?? {} as Record<string, unknown> | undefined;
  expect(properties).to.have.property('children');
 });
});
describe('component variants and tokens', () => {
 let parser: Parser;

 beforeEach(() => {
  parser = createParser(wikiLibrary.toJSONSchema(), WIKI_ROOT_COMPONENT);
 });

 describe('when parsing Button variants', () => {
  it('should parse Button with a variant prop in key order after action', () => {
   const result = parser.parse(
    'root = Card("t", [b])\nb = Button("delete", @Set($x, 1), "danger")',
   );
   expect(result.meta.errors).to.deep.equal([]);
   const button = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
   expect(button.typeName).to.equal('Button');
   expect(button.props['label']).to.equal('delete');
   expect(button.props['variant']).to.equal('danger');
  });

  it('should bind variant without an action prop', () => {
   const result = parser.parse('root = Card("t", [b])\nb = Button("cancel", undefined, "secondary")');
   expect(result.meta.errors).to.deep.equal([]);
   const button = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
   expect(button.typeName).to.equal('Button');
   expect(button.props['variant']).to.equal('secondary');
  });

  it('should reject an unknown variant', () => {
   const result = parser.parse('root = Card("t", [b])\nb = Button("go", undefined, "sparkly")');
   const codes = result.meta.errors.map((e) => e.code);
   expect(codes).to.include('type-mismatch');
  });
 });

 describe('when parsing Text variants', () => {
  it('should parse Text with a title variant as the second positional arg', () => {
   const result = parser.parse('root = Card("t", [x])\nx = Text("hello", "title")');
   expect(result.meta.errors).to.deep.equal([]);
   const text = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
   expect(text.typeName).to.equal('Text');
   expect(text.props['content']).to.equal('hello');
   expect(text.props['variant']).to.equal('title');
  });

  it('should parse Text with caption variant and keep plain Text untouched', () => {
   const result = parser.parse('root = Card("t", [x])\nx = Text("note", "caption")');
   expect(result.meta.errors).to.deep.equal([]);
   const text = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
   expect(text.props['variant']).to.equal('caption');
  });

  it('should reject an unknown Text variant', () => {
   const result = parser.parse('root = Card("t", [x])\nx = Text("hi", "banner")');
   const codes = result.meta.errors.map((e) => e.code);
   expect(codes).to.include('type-mismatch');
  });
 });

 describe('when parsing Stack gap tokens', () => {
  it('should accept sm/md/lg/xl gap tokens', () => {
   for (const token of ['sm', 'md', 'lg', 'xl']) {
    const result = parser.parse(`root = Card("t", [s])\ns = Stack([b], undefined, "${token}")`);
    expect(result.meta.errors, token).to.deep.equal([]);
    const stack = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
    expect(stack.typeName).to.equal('Stack');
    expect(stack.props['gap']).to.equal(token);
   }
  });

  it('should still accept a free-form css gap string', () => {
   const result = parser.parse('root = Card("t", [s])\ns = Stack([b], undefined, "0.5rem")');
   expect(result.meta.errors).to.deep.equal([]);
   const stack = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
   expect(stack.props['gap']).to.equal('0.5rem');
  });
 });

 describe('when parsing Progress', () => {
  it('should map positional args to total, current, label in key order', () => {
   const result = parser.parse('root = Card("t", [p])\np = Progress(5, 2, "steps")');
   expect(result.meta.errors).to.deep.equal([]);
   const progress = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
   expect(progress.typeName).to.equal('Progress');
   expect(progress.props['total']).to.equal(5);
   expect(progress.props['current']).to.equal(2);
   expect(progress.props['label']).to.equal('steps');
  });

  it('should keep Progress reactive when current comes from a $variable', () => {
   const result = parser.parse('$done = 2\nroot = Card("t", [p])\np = Progress(5, $done)');
   expect(result.meta.errors).to.deep.equal([]);
   const progress = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
   expect(progress.partial).to.equal(false);
  });
 });

 describe('when parsing Steps', () => {
  it('should map positional args to current, total, onBack, onNext, label in key order', () => {
   const result = parser.parse(
    '$i = 1\nroot = Card("t", [s])\ns = Steps($i, 3, @Set($i, $i - 1), @Set($i, $i + 1), "wizard")',
   );
   expect(result.meta.errors).to.deep.equal([]);
   const steps = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
   expect(steps.typeName).to.equal('Steps');
   expect(steps.props['current']).to.deep.include({ k: 'StateRef', n: '$i' });
   expect(steps.props['total']).to.equal(3);
   expect((steps.props['onBack'] as { name: string }).name).to.equal('Set');
   expect((steps.props['onNext'] as { name: string }).name).to.equal('Set');
   expect(steps.props['label']).to.equal('wizard');
  });

  it('should parse Steps with only current and total (no affordances)', () => {
   const result = parser.parse('$i = 2\nroot = Card("t", [s])\ns = Steps($i, 5)');
   expect(result.meta.errors).to.deep.equal([]);
   const steps = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
   expect(steps.typeName).to.equal('Steps');
   expect(steps.props['total']).to.equal(5);
   expect(steps.props['onBack']).to.be.undefined;
   expect(steps.props['onNext']).to.be.undefined;
  });

  it('should parse Steps with optional sixth positional stepLabels array', () => {
   const result = parser.parse(
    '$i = 1\nroot = Card("t", [s])\ns = Steps($i, 3, @Set($i, $i - 1), @Set($i, $i + 1), "routine", ["Warm-up", "Leg Swings", "Forward Bend"])',
   );
   expect(result.meta.errors).to.deep.equal([]);
   const steps = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
   expect(steps.props['stepLabels']).to.deep.equal(['Warm-up', 'Leg Swings', 'Forward Bend']);
  });
 });
});


describe('when parsing Grid and Span', () => {
 let parser: Parser;

 beforeEach(() => {
  parser = createParser(wikiLibrary.toJSONSchema(), WIKI_ROOT_COMPONENT);
 });

 it('should parse Grid with children first, then cols, then gap token', () => {
  const result = parser.parse(
   'root = Card("t", [g])\ng = Grid([s], 2, "lg")\ns = Text("cell")',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const grid = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(grid.typeName).to.equal('Grid');
  const { cols, gap, children } = grid.props;
  expect(cols).to.equal(2);
  expect(gap).to.equal('lg');
  expect(children as ElementNode[]).to.have.lengthOf(1);
 });

 it('should parse Grid without gap binding cleanly (children-first safety)', () => {
  const result = parser.parse('root = Card("t", [g])\ng = Grid([s], 2)\ns = Text("cell")');
  expect(result.meta.errors).to.deep.equal([]);
  const grid = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(grid.props['cols']).to.equal(2);
  expect(grid.props['gap']).to.be.undefined;
 });

 it('should parse the sidebar preset', () => {
  const result = parser.parse('root = Card("t", [g])\ng = Grid([s], "sidebar")\ns = Text("cell")');
  expect(result.meta.errors).to.deep.equal([]);
  const grid = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(grid.props['cols']).to.equal('sidebar');
 });

 it('should reject Grid cols outside the vocabulary (enum leaf validated by lang-core)', () => {
  // cols: z.literal([2, 3, 'sidebar']) renders a JSON-schema enum leaf, which
  // lang-core validates (unlike anyOf unions) — 7 is a parse-time type-mismatch.
  const result = parser.parse('root = Card("t", [g])\ng = Grid([s], 7)\ns = Text("cell")');
  expect(result.meta.errors.length).to.be.greaterThan(0);
 });

 it('should parse Span count-first inside Grid children', () => {
  const result = parser.parse(
   'root = Card("t", [g])\ng = Grid([sp], 2)\nsp = Span(2, [s])\ns = Text("wide")',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const grid = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  const span = (grid.props['children'] as ElementNode[])[0] as ElementNode;
  expect(span.typeName).to.equal('Span');
  expect(span.props['n']).to.equal(2);
 });

 it('should not silently mis-bind a reversed Span([children], 2) call', () => {
  // With n enum-validated (z.literal([1,2,3])), an array in the n edge is
  // pruned with the n edge invalid — the component renders as an unspanned
  // block rather than binding [children] into n. Pinned so a future schema
  // change that makes the reversed call bind silently fails loudly here.
  const result = parser.parse(
   'root = Card("t", [g])\ng = Grid([sp], 2)\nsp = Span([s], 2)\ns = Text("cell")',
  );
  const grid = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  const span = (grid.props['children'] as ElementNode[])[0] as ElementNode;
  // Either the span errors out or its n is NOT the array — never a silent bind.
  if (result.meta.errors.length === 0) {
   expect(span.props['n']).to.not.deep.equal(['cell']);
  }
 });

 it('should reject Span n outside 1..3 (enum-validated, mirroring Grid cols)', () => {
  const result = parser.parse(
   'root = Card("t", [g])\ng = Grid([sp], 2)\nsp = Span(5, [s])\ns = Text("cell")',
  );
  expect(result.meta.errors.length).to.be.greaterThan(0);
  expect(result.meta.errors[0]?.code).to.equal('type-mismatch');
 });
});

describe('when parsing Divider and SectionHeader', () => {
 let parser: Parser;

 beforeEach(() => {
  parser = createParser(wikiLibrary.toJSONSchema(), WIKI_ROOT_COMPONENT);
 });

 it('should parse Divider with no args', () => {
  const result = parser.parse('root = Card("t", [d])\nd = Divider()');
  expect(result.meta.errors).to.deep.equal([]);
  const divider = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(divider.typeName).to.equal('Divider');
 });

 it('should parse SectionHeader with title and optional trailing child', () => {
  const result = parser.parse(
   'root = Card("t", [h])\nh = SectionHeader("Workout", [x])\nx = Text("4 sets")',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const header = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(header.typeName).to.equal('SectionHeader');
  expect(header.props['title']).to.equal('Workout');
  expect(((header.props['trailing'] as ElementNode[])[0] as ElementNode).typeName).to.equal('Text');
 });

 it('should parse SectionHeader with title only', () => {
  const result = parser.parse('root = Card("t", [h])\nh = SectionHeader("Cooldown")');
  expect(result.meta.errors).to.deep.equal([]);
 });
});

describe('when parsing Badge', () => {
 let parser: Parser;

 beforeEach(() => {
  parser = createParser(wikiLibrary.toJSONSchema(), WIKI_ROOT_COMPONENT);
 });

 it('should parse Badge with a label and no variant', () => {
  const result = parser.parse('root = Card("t", [b])\nb = Badge("4 sets")');
  expect(result.meta.errors).to.deep.equal([]);
  const badge = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(badge.typeName).to.equal('Badge');
  expect(badge.props['label']).to.equal('4 sets');
  expect(badge.props['variant']).to.be.undefined;
 });

 it('should parse Badge variant as the second positional arg', () => {
  const result = parser.parse('root = Card("t", [b])\nb = Badge("wip", "danger")');
  expect(result.meta.errors).to.deep.equal([]);
  const badge = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(badge.typeName).to.equal('Badge');
  expect(badge.props['label']).to.equal('wip');
  expect(badge.props['variant']).to.equal('danger');
 });

 it('should accept the Badge variant enum and treat "default" like unset', () => {
  for (const variant of ['default', 'primary', 'secondary', 'ghost', 'danger', 'accent']) {
   const result = parser.parse(`root = Card("t", [b])\nb = Badge("x", "${variant}")`);
   expect(result.meta.errors, variant).to.deep.equal([]);
   const badge = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
   expect(badge.typeName).to.equal('Badge');
   expect(badge.props['variant']).to.equal(variant);
  }
 });


 it('should reject an unknown Badge variant', () => {
  const result = parser.parse('root = Card("t", [b])\nb = Badge("x", "sparkly")');
  const codes = result.meta.errors.map((e) => e.code);
  expect(codes).to.include('type-mismatch');
 });

 it('should parse a Badge as SectionHeader trailing content', () => {
  const result = parser.parse(
   'root = Card("t", [h])\nh = SectionHeader("Workout", [b])\nb = Badge("4 sets")',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const header = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(header.typeName).to.equal('SectionHeader');
  expect(((header.props['trailing'] as ElementNode[])[0] as ElementNode).typeName).to.equal('Badge');
 });
});

describe('when parsing Icon', () => {
 let parser: Parser;

 beforeEach(() => {
  parser = createParser(wikiLibrary.toJSONSchema(), WIKI_ROOT_COMPONENT);
 });

 it('should parse Icon with every name in the curated set', () => {
  for (const name of ICON_NAMES) {
   const result = parser.parse(`root = Card("t", [i])\ni = Icon("${name}")`);
   expect(result.meta.errors, name).to.deep.equal([]);
   const icon = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
   expect(icon.typeName, name).to.equal('Icon');
   expect(icon.props['name'], name).to.equal(name);
  }
 });

 it('should fail names outside the curated registry at parse time', () => {
  for (const bogus of ['sparkly', 'magic-wand', '/etc/passwd']) {
   const result = parser.parse(`root = Card("t", [i])\ni = Icon("${bogus}")`);
   expect(result.meta.errors, bogus).to.not.deep.equal([]);
  }
  const codes = parser
   .parse('root = Card("t", [i])\ni = Icon("sparkly")')
   .meta.errors.map((e) => e.code);
  expect(codes).to.include('type-mismatch');
 });
});

describe('when parsing Avatar', () => {
 let parser: Parser;

 beforeEach(() => {
  parser = createParser(wikiLibrary.toJSONSchema(), WIKI_ROOT_COMPONENT);
 });

 it('should parse Avatar with a src and leave initials/size unset', () => {
  const result = parser.parse('root = Card("t", [a])\na = Avatar("/uploads/sha256-AAAA")');
  expect(result.meta.errors).to.deep.equal([]);
  const avatar = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(avatar.typeName).to.equal('Avatar');
  expect(avatar.props['src']).to.equal('/uploads/sha256-AAAA');
  expect(avatar.props['initials']).to.satisfy((v: unknown) => v === undefined || v === null);
  expect(avatar.props['size']).to.satisfy((v: unknown) => v === undefined || v === null);
 });

 it('should parse an initials-only Avatar via the second positional arg', () => {
  const result = parser.parse('root = Card("t", [a])\na = Avatar(undefined, "BJ")');
  expect(result.meta.errors).to.deep.equal([]);
  const avatar = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(avatar.typeName).to.equal('Avatar');
  // The parser maps the `undefined` positional literal to null/undefined;
  // either is valid (no src means the initials fallback owns the avatar).
  expect(avatar.props['src'] == null).to.equal(true);
  expect(avatar.props['initials']).to.equal('BJ');
 });

 it('should accept every size token as the third positional arg', () => {
  for (const size of ['sm', 'md', 'lg']) {
   const result = parser.parse(`root = Card("t", [a])\na = Avatar("/uploads/x", "BJ", "${size}")`);
   expect(result.meta.errors, size).to.deep.equal([]);
   const avatar = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
   expect(avatar.typeName, size).to.equal('Avatar');
   expect(avatar.props['size'], size).to.equal(size);
  }
 });

 it('should reject an unknown Avatar size at parse time', () => {
  const result = parser.parse('root = Card("t", [a])\na = Avatar("/uploads/x", "BJ", "huge")');
  const codes = result.meta.errors.map((e) => e.code);
  expect(codes).to.include('type-mismatch');
 });

 it('should reject a non-string Avatar src', () => {
  const result = parser.parse('root = Card("t", [a])\na = Avatar(4)');
  const codes = result.meta.errors.map((e) => e.code);
  expect(codes).to.include('type-mismatch');
 });
});

describe('when parsing Skeleton', () => {
 let parser: Parser;

 beforeEach(() => {
  parser = createParser(wikiLibrary.toJSONSchema(), WIKI_ROOT_COMPONENT);
 });

 it('should parse a childless Skeleton with the kind left unset', () => {
  const result = parser.parse('root = Card("t", [a])\na = Skeleton()');
  expect(result.meta.errors).to.deep.equal([]);
  const skeleton = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(skeleton.typeName).to.equal('Skeleton');
  expect(skeleton.props['kind']).to.satisfy((v: unknown) => v === undefined || v === null);
 });

 it('should parse each contract kind as the first positional arg', () => {
  // Contract vocabulary (coordinator msg_ba028bc2c940): text, title,
  // card, circle. `circle` is the circular placeholder sized to match
  // Avatar md.
  for (const kind of ['text', 'title', 'card', 'circle']) {
   const result = parser.parse('root = Card("t", [a])\na = Skeleton("' + kind + '")');
   expect(result.meta.errors, kind).to.deep.equal([]);
   const skeleton = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
   expect(skeleton.typeName, kind).to.equal('Skeleton');
   expect(skeleton.props['kind'], kind).to.equal(kind);
  }
 });

 it('should reject an unknown Skeleton kind at parse time', () => {
  const result = parser.parse('root = Card("t", [a])\na = Skeleton("banner")');
  const codes = result.meta.errors.map((e) => e.code);
  expect(codes).to.include('type-mismatch');
 });

 it('should emit the contract vocabulary in the unknown-kind message', () => {
  // Contract msg_ba028bc2c940 names this message shape; pin the yielded
  // values so a kind-set change surfaces in review (lang-core prefixes
  // the schema path, so the real text is field "/kind" ...).
  const result = parser.parse('root = Card("t", [a])\na = Skeleton("banner")');
  const message = result.meta.errors[0]?.message ?? '';
  expect(message).to.include('expects one of ["text", "title", "card", "circle"]');
 });

 it('should reject a non-string Skeleton kind', () => {
  const result = parser.parse('root = Card("t", [a])\na = Skeleton(4)');
  const codes = result.meta.errors.map((e) => e.code);
  expect(codes).to.include('type-mismatch');
 });

 it('should parse a bound $boolean as the second positional loading prop', () => {
  const result = parser.parse(
   'root = Card("t", [a])\n$loading = true\na = Skeleton("circle", $loading)',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const skeleton = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(skeleton.typeName).to.equal('Skeleton');
  expect(skeleton.props['loading']).to.deep.include({ k: 'StateRef', n: '$loading' });
 });

 it('should keep Skeleton reactive when loading comes from a $variable via the skip-arg form', () => {
  const result = parser.parse(
   'root = Card("t", [a])\n$loading = true\na = Skeleton(undefined, $loading)',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const skeleton = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(skeleton.typeName).to.equal('Skeleton');
  expect(skeleton.props['kind']).to.satisfy((v: unknown) => v === undefined || v === null);
  expect(skeleton.props['loading']).to.deep.include({ k: 'StateRef', n: '$loading' });
 });

 it('should parse the inline children form Stack([Skeleton(...)]) via the slot union', () => {
  const result = parser.parse(
   'root = Card("t", [s])\ns = Stack([Skeleton("circle"), Skeleton("text")])',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const stack = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(stack.typeName).to.equal('Stack');
  const kids = (stack.props['children'] ?? []) as ElementNode[];
  expect(kids.map((child) => child.typeName)).to.deep.equal(['Skeleton', 'Skeleton']);
 });

 it('should parse the help-doc Skeleton example with zero errors', () => {
  // internal/syspage/embedded/help_page_apps.md ships this program as
  // the Display: Skeleton example; the help page advertises
  // parse-verified programs, so pin it in the suite.
  const result = parser.parse([
   '$loading = true',
   'placeholderHeader = Skeleton("card")',
   'placeholderTeam = Stack([Skeleton("circle"), Skeleton("text", $loading)], "horizontal", "sm")',
   'root = Card("Feed", Stack([',
   '  placeholderHeader,',
   '  Stack([Skeleton("title"), Skeleton("text")], "horizontal", "sm"),',
   '  Button("content ready", @Set($loading, false)),',
   '], undefined, "sm"))',
  ].join('\n'));
  expect(result.meta.errors).to.deep.equal([]);
 });
});

describe('when parsing List', () => {
 let parser: Parser;

 beforeEach(() => {
  parser = createParser(wikiLibrary.toJSONSchema(), WIKI_ROOT_COMPONENT);
 });

 it('should parse List with plain string items', () => {
  const result = parser.parse('root = Card("t", [l])\nl = List(["egg", "flour", "milk"])');
  expect(result.meta.errors).to.deep.equal([]);
  const list = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(list.typeName).to.equal('List');
  const items = list.props['items'] as unknown[];
  expect(items).to.deep.equal(['egg', 'flour', 'milk']);
  expect(list.props['ordered']).to.satisfy((v: unknown) => v === undefined || v === null);
 });

 it('should parse a List with inline Text children via positional binding', () => {
  const result = parser.parse('root = Card("t", [l])\nl = List([Text("egg"), "flour", Text("milk")])');
  expect(result.meta.errors).to.deep.equal([]);
  const list = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  const items = list.props['items'] as unknown[];
  expect(items).to.have.lengthOf(3);
  expect(items[1]).to.equal('flour');
 });

 it('should map the second positional arg to ordered', () => {
  const result = parser.parse('root = Card("t", [l])\nl = List(["1. preheat"], true)');
  expect(result.meta.errors).to.deep.equal([]);
  const list = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(list.typeName).to.equal('List');
  expect(list.props['ordered']).to.equal(true);
 });

 it('should accept items naming Text nodes defined earlier', () => {
  const result = parser.parse('a = Text("one")\nb = Text("two")\nl = List([a, b])\nroot = Card("t", [l])');
  expect(result.meta.errors).to.deep.equal([]);
  const list = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(list.typeName).to.equal('List');
 });

 it('should reject a non-array items value at parse time', () => {
  const result = parser.parse('root = Card("t", [l])\nl = List("egg")');
  const codes = result.meta.errors.map((e) => e.code);
  expect(codes).to.include('type-mismatch');
 });

 it('should reject a non-boolean ordered value at parse time', () => {
  const result = parser.parse('root = Card("t", [l])\nl = List(["egg"], "yes")');
  const codes = result.meta.errors.map((e) => e.code);
  expect(codes).to.include('type-mismatch');
 });

 it('should drop an unknown component as an item rather than fail the parse', () => {
  const result = parser.parse('root = Card("t", [l])\nl = List([Frobnicate, "egg"])');
  // Unknown components are dropped, never fatal — the rest renders.
  expect(result.meta.errors).to.deep.equal([]);
  const list = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  const items = list.props['items'] as unknown[];
  expect(items).to.deep.equal(['egg']);
 });
});
describe('ICON_LIBRARY', () => {
 it('should cover exactly the curated icon names', () => {
  expect([...Object.keys(ICON_LIBRARY)].sort()).to.deep.equal([...ICON_NAMES].sort());
 });

 it('should hold a non-null SVG fragment for every curated name', () => {
  for (const name of ICON_NAMES) {
   expect(ICON_LIBRARY[name], name).to.exist;
  }
 });

 it('should keep every fragment self-contained with no external references', () => {
  for (const name of ICON_NAMES) {
   const fragment = ICON_LIBRARY[name]!;
   const source = fragment.strings.join('');
   expect(source, name).to.not.match(/http|url\(/i);
  }
 });
});

describe('when parsing Card variants', () => {
 let parser: Parser;

 beforeEach(() => {
  parser = createParser(wikiLibrary.toJSONSchema(), WIKI_ROOT_COMPONENT);
 });

 it('should parse Card variant as the third positional arg', () => {
  for (const variant of ['elevated', 'outlined', 'filled', 'accent']) {
   const result = parser.parse(`root = Card("t", [x], "${variant}")\nx = Text("hi")`);
   expect(result.meta.errors, variant).to.deep.equal([]);
   expect(result.root?.props['variant']).to.equal(variant);
  }
 });

 it('should keep positional Card("title", children) binding unchanged', () => {
  const result = parser.parse('root = Card("t", [x])\nx = Text("hi")');
  expect(result.meta.errors).to.deep.equal([]);
  expect(result.root?.props['title']).to.equal('t');
  expect(result.root?.props['variant']).to.be.undefined;
 });

 it('should reject unknown Card variants', () => {
  const result = parser.parse('root = Card("t", [x], "glowing")\nx = Text("hi")');
  expect(result.meta.errors.length).to.be.greaterThan(0);
 });
});
describe('when parsing Card backgroundImage', () => {
 let parser: Parser;

 beforeEach(() => {
  parser = createParser(wikiLibrary.toJSONSchema(), WIKI_ROOT_COMPONENT);
 });

 it('should keep positional Card("title", children) binding unchanged when backgroundImage is absent', () => {
  const result = parser.parse('root = Card("t", [x])\nx = Text("hi")');
  expect(result.meta.errors).to.deep.equal([]);
  expect(result.root?.props['backgroundImage']).to.be.undefined;
 });

 it('should bind backgroundImage as the fourth positional arg after variant', () => {
  const result = parser.parse(
   'root = Card("t", [x], undefined, "/uploads/sha256-abc123?filename=bg.jpg")\nx = Text("hi")',
  );
  expect(result.meta.errors).to.deep.equal([]);
  expect(result.root?.props['backgroundImage']).to.equal('/uploads/sha256-abc123?filename=bg.jpg');
 });

 it('should bind backgroundImage after variant as the third positional arg', () => {
  const result = parser.parse(
   'root = Card("t", [x], "elevated", "https://example.com/bg.webp")\nx = Text("hi")',
  );
  expect(result.meta.errors).to.deep.equal([]);
  expect(result.root?.props['variant']).to.equal('elevated');
  expect(result.root?.props['backgroundImage']).to.equal('https://example.com/bg.webp');
 });

 it('should accept a FileStorageService uploads URL', () => {
  const result = parser.parse(
   'root = Card("t", [x], undefined, "/uploads/sha256-CU7VONBJPNC6XSXU2I3QT2WDP2ASRMHSEKJZPQEV4DI2ML6IXJBA====?filename=photo.png")\nx = Text("hi")',
  );
  expect(result.meta.errors).to.deep.equal([]);
  expect(result.root?.props['backgroundImage']).to.contain('/uploads/sha256-');
 });

 it('should skip an undefined backgroundImage cleanly', () => {
  const result = parser.parse('root = Card("t", [x], undefined, undefined)\nx = Text("hi")');
  expect(result.meta.errors).to.deep.equal([]);
  // Explicit undefined positionals arrive as null (parser substitutes before
  // schema validation treats null as absent); safeBackgroundImageUrl drops both.
  expect(result.root?.props['backgroundImage']).to.be.null;
 });

 it('should reject a non-string backgroundImage', () => {
  const result = parser.parse('root = Card("t", [x], undefined, 42)\nx = Text("hi")');
  const codes = result.meta.errors.map((e) => e.code);
  expect(codes).to.include('type-mismatch');
 });

 it('should bind variant as the third positional arg when backgroundImage is absent', () => {
  const result = parser.parse('root = Card("t", [x], "filled")\nx = Text("hi")');
  expect(result.meta.errors).to.deep.equal([]);
  expect(result.root?.props['variant']).to.equal('filled');
  expect(result.root?.props['backgroundImage']).to.be.undefined;
 });
});



describe('wiki library parsing', () => {
 let parser: Parser;

 beforeEach(() => {
  parser = createParser(wikiLibrary.toJSONSchema(), WIKI_ROOT_COMPONENT);
 });

 it('should parse the canonical pomodoro program with zero errors', () => {
  const result = parser.parse(
   '$completed = 0\nroot = Card("Pomodoro", Stack([Text("sessions: " + $completed), Button("session done", @ToAssistant("increment completed sessions"))]))',
  );
  expect(result.meta.errors).to.deep.equal([]);
  expect(result.root?.typeName).to.equal('Card');
 });

 it('should parse a Table child inside Card with zero errors', () => {
  const result = parser.parse('root = Card("t", [tbl])\ntbl = Table(["a", "b"], [[1, 2], [3, 4]])');
  expect(result.meta.errors).to.deep.equal([]);
 });

 it('should parse a Stack nested inside a Stack with zero errors', () => {
  const result = parser.parse('root = Card("t", [outer])\nouter = Stack([inner])\ninner = Stack([t])\nt = Text("x")');
  expect(result.meta.errors).to.deep.equal([]);
 });

 it('should map positional props to schema keys in key order', () => {
  const result = parser.parse('root = Card("hi", [t])\nt = Text("bye")');
  expect(result.root?.props['title'] as string).to.equal('hi');
  const text = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(text.typeName).to.equal('Text');
 });

 it('should resolve string concatenation against $variables when evaluated', () => {
  const result = parser.parse('$completed = 5\nroot = Card("x", [t])\nt = Text("sessions: " + $completed)');
  const store = createStore();
  store.initialize(result.stateDeclarations, {});
  const evaluated = evaluateRoot(result, {
   ctx: {
    getState: (name) => store.get(name),
    resolveRef: (name) => store.get(name),
   },
   library: wikiLibrary,
   store,
  });
  const text = ((evaluated?.props['children']) as ElementNode[])[0] as ElementNode;
  expect(text.typeName).to.equal('Text');
  expect(text.partial).to.equal(false);
  expect(text.props['content']).to.equal('sessions: 5');
 });

 it('should drop unknown components into meta.errors instead of throwing', () => {
  const result = parser.parse('root = Card("x", [w])\nw = Widget("y")');
  const codes = result.meta.errors.map((e) => e.code);
  expect(codes).to.include('unknown-component');
 });

 describe('when parsing Countdown components', () => {
  it('should map positional args to seconds, label, and onComplete in key order', () => {
   const result = parser.parse(
    '$holds = 0\nroot = Card("t", [c])\nc = Countdown(30, "hold", @Set($holds, $holds + 1))',
   );
   expect(result.meta.errors).to.deep.equal([]);
   const countdown = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
   expect(countdown.typeName).to.equal('Countdown');
   expect(countdown.props['seconds']).to.equal(30);
   expect(countdown.props['label']).to.equal('hold');
   expect(countdown.props['running']).to.be.undefined;
   // The action prop stays a raw call AST until evaluate/render time
   // (same boundary as a Button's plan or a @Set valueAST).
   const call = countdown.props['onComplete'] as { k: string; name: string; args: { k: string; n?: string }[] };
   expect(call.k).to.equal('Comp');
   expect(call.name).to.equal('Set');
   expect(call.args[0]).to.deep.include({ k: 'StateRef', n: '$holds' });
  });

  it('should parse Countdown with only seconds and no action', () => {
   const result = parser.parse('root = Card("t", [c])\nc = Countdown(90)');
   expect(result.meta.errors).to.deep.equal([]);
   const countdown = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
   expect(countdown.typeName).to.equal('Countdown');
   expect(countdown.props['seconds']).to.equal(90);
   expect(countdown.props['label']).to.be.undefined;
   expect(countdown.props['onComplete']).to.be.undefined;
  });

  it('should keep Countdown reactive when seconds comes from a $variable', () => {
   const result = parser.parse('$remaining = 30\nroot = Card("t", [c])\nc = Countdown($remaining)');
   expect(result.meta.errors).to.deep.equal([]);
   const countdown = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
   expect(countdown.typeName).to.equal('Countdown');
   expect(countdown.partial).to.equal(false);
  });

  it('should bind running by name when authoring the start gate', () => {
   const result = parser.parse(
    '$running = false\nroot = Card("t", [c])\nc = Countdown(30, "hold", undefined, $running)',
   );
   expect(result.meta.errors).to.deep.equal([]);
   const countdown = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
   expect(countdown.typeName).to.equal('Countdown');
   expect(countdown.partial).to.equal(false);
  });
 });
});

describe('wiki library prompt', () => {
 it('should include Query(), Mutation(), and the tool allowlist', () => {
  const prompt = generateWikiSystemPrompt();
  expect(prompt).to.include('Query(');
  expect(prompt).to.include('Mutation(');
  expect(prompt).to.include('@ToAssistant');
  expect(prompt).to.include('ReadPageOutline');
 });

 it('should derive its tools from a pinned allowlist', () => {
  expect(WIKI_TOOLS).to.have.lengthOf(30);
  expect(WIKI_TOOLS).to.include('api_v1_PageManagementService_ReadPageOutline');
  expect(WIKI_TOOLS).to.include('api_v1_PageAppStateService_MergePageAppState');
  expect(WIKI_TOOLS).to.include('api_v1_Frontmatter_MergeFrontmatter');
  expect(WIKI_TOOLS).to.include('api_v1_Frontmatter_PatchFrontmatter');
  expect(WIKI_TOOLS).to.include('api_v1_ChecklistService_AddItem');
  expect(WIKI_TOOLS).to.include('api_v1_SurveyService_SubmitResponse');
  expect(WIKI_TOOLS).to.include('api_v1_MapService_AddMarker');
  expect(WIKI_TOOLS).to.include('api_v1_SearchService_ListPagesByFrontmatter');
  expect(WIKI_TOOLS).to.include('api_v1_InventoryManagementService_ListContainerContents');
 });
});

describe('wikiBeepAction', () => {
 let parser: Parser;

 beforeEach(() => {
  parser = createParser(wikiLibrary.toJSONSchema(), WIKI_ROOT_COMPONENT);
 });

 it('should parse @Beep() inside an Action plan with zero errors', () => {
  const result = parser.parse(
   '$holds = 0\nroot = Card("t", [b])\nb = Button("go", Action([@Set($holds, $holds + 1), @Beep()]))',
  );
  expect(result.meta.errors).to.deep.equal([]);
 });

 it('should parse a bare @Beep() as its own action plan with zero errors', () => {
  const result = parser.parse('root = Card("t", [b])\nb = Button("go", @Beep())');
  expect(result.meta.errors).to.deep.equal([]);
 });

 it('should parse an optional kind argument', () => {
  const result = parser.parse('root = Card("t", [b])\nb = Button("go", @Beep("double"))');
  expect(result.meta.errors).to.deep.equal([]);
 });

 it('should reject an unknown kind value', () => {
  const result = parser.parse('root = Card("t", [b])\nb = Button("go", @Beep("clang"))');
  const codes = result.meta.errors.map((e) => e.code);
  expect(codes).to.not.be.empty;
 });

 it('should evaluate @Beep() to a custom_action step carrying the name and params', () => {
  const result = parser.parse(
   '$kind = "low"\nroot = Card("t", [b])\nb = Button("go", Action([@Set($holds, 1), @Beep($kind)]))',
  );
  const store = createStore();
  store.initialize(result.stateDeclarations, {});
  const evaluated = evaluateRoot(result, {
   ctx: {
    getState: (name) => store.get(name),
    resolveRef: (name) => store.get(name),
    actions: wikiLibrary.toJSONSchema().actions ?? {},
   },
   library: wikiLibrary,
   store,
  });
  const button = (evaluated?.props['children'] as ElementNode[])[0] as ElementNode;
  const plan = button.props['action'] as { steps: { type: string; name?: string; params?: Record<string, unknown> }[] };
  const steps = plan.steps;
  expect(steps).to.have.length(2);
  expect(steps[1]?.type).to.equal('custom_action');
  expect(steps[1]?.name).to.equal('Beep');
  expect(steps[1]?.params).to.deep.equal({ kind: 'low' });
 });

 it('should evaluate a bare @Beep() to an empty-params custom_action step', () => {
  const result = parser.parse('root = Card("t", [b])\nb = Button("go", @Beep())');
  const store = createStore();
  store.initialize(result.stateDeclarations, {});
  const evaluated = evaluateRoot(result, {
   ctx: {
    getState: (name) => store.get(name),
    resolveRef: (name) => store.get(name),
    actions: wikiLibrary.toJSONSchema().actions ?? {},
   },
   library: wikiLibrary,
   store,
  });
  const button = (evaluated?.props['children'] as ElementNode[])[0] as ElementNode;
  const plan = button.props['action'] as { steps: { type: string; name?: string; params?: Record<string, unknown> }[] };
  expect(plan.steps[0]?.type).to.equal('custom_action');
  expect(plan.steps[0]?.name).to.equal('Beep');
  expect(plan.steps[0]?.params).to.deep.equal({});
 });

 it('should list @Beep in the generated system prompt', () => {
  const prompt = generateWikiSystemPrompt();
  expect(prompt).to.include('@Beep');
 });
});

describe('wikiCallAction', () => {
 let parser: Parser;

 beforeEach(() => {
  parser = createParser(wikiLibrary.toJSONSchema(), WIKI_ROOT_COMPONENT);
 });

 describe('when parsing @Call with tool name and object args', () => {
  let evaluatedPlan: { steps: { type: string; name?: string; params?: Record<string, unknown> }[] };
  let parseErrorCount: number;

  beforeEach(() => {
   const result = parser.parse([
    'root = Card("Pantry", [b])',
    'b = Button("Mark Out", Action([@Call("api_v1_Frontmatter_PatchFrontmatter", { path: "pantry.items", match: { name: "Olive Oil" }, merge: { status: "out" } }), @Notify("Done", "success")]))',
   ].join('\n'));
   parseErrorCount = result.meta.errors.length;
   const store = createStore();
   store.initialize(result.stateDeclarations, {});
   const evaluated = evaluateRoot(result, {
    ctx: {
     getState: (name) => store.get(name),
     resolveRef: (name) => store.get(name),
     actions: wikiLibrary.toJSONSchema().actions ?? {},
    },
    library: wikiLibrary,
    store,
   });
   const button = (evaluated?.props['children'] as ElementNode[])[0] as ElementNode;
   evaluatedPlan = button.props['action'] as typeof evaluatedPlan;
  });

  it('should parse with zero errors', () => {
   expect(parseErrorCount).to.equal(0);
  });

  it('should evaluate @Call to a custom_action step with tool and nested args', () => {
   expect(evaluatedPlan.steps).to.have.lengthOf(2);
   expect(evaluatedPlan.steps[0]?.type).to.equal('custom_action');
   expect(evaluatedPlan.steps[0]?.name).to.equal('Call');
   expect(evaluatedPlan.steps[0]?.params).to.deep.equal({
    tool: 'api_v1_Frontmatter_PatchFrontmatter',
    args: {
     path: 'pantry.items',
     match: { name: 'Olive Oil' },
     merge: { status: 'out' },
    },
   });
  });

  it('should preserve subsequent steps in Action([...])', () => {
   expect(evaluatedPlan.steps[1]?.name).to.equal('Notify');
  });
 });

 describe('when @Call is used inside @Each', () => {
  let firstButtonPlan: { steps: { type: string; name?: string; params?: Record<string, unknown> }[] };

  beforeEach(() => {
   const result = parser.parse([
    'items = [{ name: "Milk" }, { name: "Eggs" }]',
    'rows = @Each(items, "item", Button("Mark " + item.name, @Call("PatchFrontmatter", { path: "pantry.items", match: { name: item.name }, merge: { status: "out" } })))',
    'root = Card("Pantry", rows)',
   ].join('\n'));
   const store = createStore();
   store.initialize(result.stateDeclarations, {});
   const evaluated = evaluateRoot(result, {
    ctx: {
     getState: (name) => store.get(name),
     resolveRef: (name) => store.get(name),
     actions: wikiLibrary.toJSONSchema().actions ?? {},
    },
    library: wikiLibrary,
    store,
   });
   const button = (evaluated?.props['children'] as ElementNode[])[0] as ElementNode;
   firstButtonPlan = button.props['action'] as typeof firstButtonPlan;
  });

  it('should substitute loop item fields into @Call args', () => {
   expect(firstButtonPlan.steps[0]?.params).to.deep.equal({
    tool: 'PatchFrontmatter',
    args: {
     path: 'pantry.items',
     match: { name: 'Milk' },
     merge: { status: 'out' },
    },
   });
  });
 });

 describe('system prompt documentation', () => {
  let prompt: string;

  beforeEach(() => {
   prompt = generateWikiSystemPrompt();
  });

  it('should include @Call with object args signature', () => {
   expect(prompt).to.include('@Call(tool: string, args?: object)');
  });
 });
});


describe('when parsing Drawer', () => {
 let parser: Parser;

 beforeEach(() => {
  parser = createParser(wikiLibrary.toJSONSchema(), WIKI_ROOT_COMPONENT);
 });

 it('should parse Drawer with open, placement, children, and onClose', () => {
  const result = parser.parse(
   '$open = false\ncontent = Text("drawer content")\ndr = Drawer($open, "right", [content], @Set($open, false))\nroot = Card("t", [dr])',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const drawer = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(drawer.typeName).to.equal('Drawer');
  expect(drawer.props['open']).to.deep.include({ k: 'StateRef', n: '$open' });
  expect(drawer.props['placement']).to.equal('right');
 });

 it('should keep Drawer reactive when open comes from a $variable', () => {
  const result = parser.parse(
   '$open = false\ncontent = Text("content")\ndr = Drawer($open, undefined, [content])\nroot = Card("t", [dr])',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const drawer = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(drawer.partial).to.equal(false);
 });

 it('should accept left, right, and bottom placements', () => {
  for (const placement of ['left', 'right', 'bottom']) {
   const result = parser.parse(
    `$open = false\ncontent = Text("c")\ndr = Drawer($open, "${placement}", [content])\nroot = Card("t", [dr])`,
   );
   expect(result.meta.errors, placement).to.deep.equal([]);
   const drawer = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
   expect(drawer.props['placement']).to.equal(placement);
  }
 });

 it('should reject unknown placement values', () => {
  const result = parser.parse(
   '$open = false\ncontent = Text("c")\ndr = Drawer($open, "top", [content])\nroot = Card("t", [dr])',
  );
  expect(result.meta.errors.length).to.be.greaterThan(0);
 });

 it('should include Drawer in the library component list', () => {
  expect(Object.keys(wikiLibrary.components)).to.include('Drawer');
 });
});

describe('when parsing Dialog', () => {
 let parser: Parser;

 beforeEach(() => {
  parser = createParser(wikiLibrary.toJSONSchema(), WIKI_ROOT_COMPONENT);
 });

 it('should parse Dialog with title, open, children, and onClose', () => {
  const result = parser.parse(
   '$open = false\ncontent = Text("Are you sure?")\ndlg = Dialog("Confirm", $open, [content], @Set($open, false))\nroot = Card("t", [dlg])',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const dlg = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(dlg.typeName).to.equal('Dialog');
  expect(dlg.props['title']).to.equal('Confirm');
  expect(dlg.props['open']).to.deep.include({ k: 'StateRef', n: '$open' });
 });

 it('should keep Dialog reactive when open comes from a $variable', () => {
  const result = parser.parse(
   '$open = false\ncontent = Text("body")\ndlg = Dialog("title", $open, [content])\nroot = Card("t", [dlg])',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const dlg = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(dlg.partial).to.equal(false);
 });

 it('should parse Dialog without a title', () => {
  const result = parser.parse(
   '$open = true\ncontent = Text("body")\ndlg = Dialog(undefined, $open, [content])\nroot = Card("t", [dlg])',
  );
  expect(result.meta.errors).to.deep.equal([]);
 });

 it('should include Dialog in the library component list', () => {
  expect(Object.keys(wikiLibrary.components)).to.include('Dialog');
 });
});

describe('when parsing Toast', () => {
 let parser: Parser;

 beforeEach(() => {
  parser = createParser(wikiLibrary.toJSONSchema(), WIKI_ROOT_COMPONENT);
 });

 it('should parse Toast with message and visible binding', () => {
  const result = parser.parse(
   '$visible = false\nt = Toast("Saved!", $visible, "success", @Set($visible, false))\nroot = Card("app", [t])',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const toast = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(toast.typeName).to.equal('Toast');
  expect(toast.props['message']).to.equal('Saved!');
  expect(toast.props['visible']).to.deep.include({ k: 'StateRef', n: '$visible' });
  expect(toast.props['kind']).to.equal('success');
 });

 it('should keep Toast reactive when visible comes from a $variable', () => {
  const result = parser.parse(
   '$visible = true\nt = Toast("msg", $visible)\nroot = Card("app", [t])',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const toast = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(toast.partial).to.equal(false);
 });

 it('should reject unknown Toast kind values', () => {
  const result = parser.parse(
   '$v = true\nt = Toast("msg", $v, "sparkle")\nroot = Card("app", [t])',
  );
  const codes = result.meta.errors.map((e) => e.code);
  expect(codes).to.include('type-mismatch');
 });

 it('should include Toast in the library component list', () => {
  expect(Object.keys(wikiLibrary.components)).to.include('Toast');
 });
});

describe('when parsing Switch', () => {
 let parser: Parser;

 beforeEach(() => {
  parser = createParser(wikiLibrary.toJSONSchema(), WIKI_ROOT_COMPONENT);
 });

 it('should parse Switch with label, checked, and onChange', () => {
  const result = parser.parse(
   '$on = false\nsw = Switch("Enable", $on, @Set($on, $value))\nroot = Card("t", [sw])',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const sw = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(sw.typeName).to.equal('Switch');
  expect(sw.props['label']).to.equal('Enable');
  expect(sw.props['checked']).to.deep.include({ k: 'StateRef', n: '$on' });
 });

 it('should keep Switch reactive when checked comes from a $variable', () => {
  const result = parser.parse(
   '$on = true\nsw = Switch("flag", $on)\nroot = Card("t", [sw])',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const sw = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(sw.partial).to.equal(false);
 });

 it('should parse Switch without a label (undefined positional arg parses cleanly)', () => {
  const result = parser.parse(
   '$on = false\nsw = Switch(undefined, $on, @Set($on, $value))\nroot = Card("t", [sw])',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const sw = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  // The parser maps the `undefined` literal to null/undefined; either is valid (no label string).
  expect(typeof sw.props['label'] === 'string' && sw.props['label'] !== '').to.equal(false);
 });

 it('should include Switch in the library component list', () => {
  expect(Object.keys(wikiLibrary.components)).to.include('Switch');
 });
});

describe('when parsing Checkbox', () => {
 let parser: Parser;

 beforeEach(() => {
  parser = createParser(wikiLibrary.toJSONSchema(), WIKI_ROOT_COMPONENT);
 });

 it('should parse Checkbox with label, checked, and onChange', () => {
  const result = parser.parse(
   '$done = false\ncb = Checkbox("Done", $done, @Set($done, $value))\nroot = Card("t", [cb])',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const cb = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(cb.typeName).to.equal('Checkbox');
  expect(cb.props['label']).to.equal('Done');
  expect(cb.props['checked']).to.deep.include({ k: 'StateRef', n: '$done' });
 });

 it('should keep Checkbox reactive when checked comes from a $variable', () => {
  const result = parser.parse(
   '$done = true\ncb = Checkbox("flag", $done)\nroot = Card("t", [cb])',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const cb = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(cb.partial).to.equal(false);
 });

 it('should parse Checkbox without a label (undefined positional arg parses cleanly)', () => {
  const result = parser.parse(
   '$done = false\ncb = Checkbox(undefined, $done, @Set($done, $value))\nroot = Card("t", [cb])',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const cb = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(typeof cb.props['label'] === 'string' && cb.props['label'] !== '').to.equal(false);
 });

 it('should include Checkbox in the library component list', () => {
  expect(Object.keys(wikiLibrary.components)).to.include('Checkbox');
 });
});

describe('when parsing Radio', () => {
 let parser: Parser;

 beforeEach(() => {
  parser = createParser(wikiLibrary.toJSONSchema(), WIKI_ROOT_COMPONENT);
 });

 it('should parse Radio with label, options, selected, and onSelect', () => {
  const result = parser.parse(
   '$pick = "a"\nr = Radio("Choose", ["a", "b"], $pick, @Set($pick, $value))\nroot = Card("t", [r])',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const r = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(r.typeName).to.equal('Radio');
  expect(r.props['label']).to.equal('Choose');
  expect(r.props['options']).to.deep.equal(['a', 'b']);
  expect(r.props['selected']).to.deep.include({ k: 'StateRef', n: '$pick' });
 });

 it('should keep Radio reactive when selected comes from a $variable', () => {
  const result = parser.parse(
   '$pick = "a"\nr = Radio("flag", ["a", "b"], $pick)\nroot = Card("t", [r])',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const r = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(r.partial).to.equal(false);
 });

 it('should parse Radio without a label (undefined positional arg parses cleanly)', () => {
  const result = parser.parse(
   '$pick = "a"\nr = Radio(undefined, ["a", "b"], $pick, @Set($pick, $value))\nroot = Card("t", [r])',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const r = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  // The parser maps the `undefined` literal to null/undefined; either is valid (no label string).
  expect(typeof r.props['label'] === 'string' && r.props['label'] !== '').to.equal(false);
 });

 it('should include Radio in the library component list', () => {
  expect(Object.keys(wikiLibrary.components)).to.include('Radio');
 });
});

describe('when parsing Slider', () => {
 let parser: Parser;

 beforeEach(() => {
  parser = createParser(wikiLibrary.toJSONSchema(), WIKI_ROOT_COMPONENT);
 });

 it('should parse Slider with label, min, max, step, value, and onChange', () => {
  const result = parser.parse(
   '$sec = 30\nsl = Slider("Hold", 5, 120, 5, $sec, @Set($sec, $value))\nroot = Card("t", [sl])',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const sl = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(sl.typeName).to.equal('Slider');
  expect(sl.props['label']).to.equal('Hold');
  expect(sl.props['min']).to.equal(5);
  expect(sl.props['max']).to.equal(120);
  expect(sl.props['step']).to.equal(5);
  expect(sl.props['value']).to.deep.include({ k: 'StateRef', n: '$sec' });
 });

 it('should keep Slider reactive when value comes from a $variable', () => {
  const result = parser.parse(
   '$sec = 30\nsl = Slider("Hold", 5, 120, 5, $sec)\nroot = Card("t", [sl])',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const sl = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(sl.partial).to.equal(false);
 });

 it('should parse Slider without a label (undefined positional arg parses cleanly)', () => {
  const result = parser.parse(
   '$sec = 30\nsl = Slider(undefined, 0, 100, 1, $sec, @Set($sec, $value))\nroot = Card("t", [sl])',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const sl = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(typeof sl.props['label'] === 'string' && sl.props['label'] !== '').to.equal(false);
 });

 it('should include Slider in the library component list', () => {
  expect(Object.keys(wikiLibrary.components)).to.include('Slider');
 });
});

describe('when parsing NumberInput', () => {
 let parser: Parser;

 beforeEach(() => {
  parser = createParser(wikiLibrary.toJSONSchema(), WIKI_ROOT_COMPONENT);
 });

 it('should parse NumberInput with label, min, max, step, value, and onChange', () => {
  const result = parser.parse(
   '$reps = 10\nnum = NumberInput("Reps", 1, 100, 1, $reps, @Set($reps, $value))\nroot = Card("t", [num])',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const num = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(num.typeName).to.equal('NumberInput');
  expect(num.props['label']).to.equal('Reps');
  expect(num.props['min']).to.equal(1);
  expect(num.props['max']).to.equal(100);
  expect(num.props['step']).to.equal(1);
  expect(num.props['value']).to.deep.include({ k: 'StateRef', n: '$reps' });
 });

 it('should keep NumberInput reactive when value comes from a $variable', () => {
  const result = parser.parse(
   '$reps = 10\nnum = NumberInput("Reps", 1, 100, 1, $reps)\nroot = Card("t", [num])',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const num = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(num.partial).to.equal(false);
 });

 it('should parse NumberInput without a label (undefined positional arg parses cleanly)', () => {
  const result = parser.parse(
   '$reps = 10\nnum = NumberInput(undefined, 1, 100, 1, $reps, @Set($reps, $value))\nroot = Card("t", [num])',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const num = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(typeof num.props['label'] === 'string' && num.props['label'] !== '').to.equal(false);
 });

 it('should include NumberInput in the library component list', () => {
  expect(Object.keys(wikiLibrary.components)).to.include('NumberInput');
 });
});

describe('when parsing Textarea', () => {
 let parser: Parser;

 beforeEach(() => {
  parser = createParser(wikiLibrary.toJSONSchema(), WIKI_ROOT_COMPONENT);
 });

 it('should parse Textarea with label, placeholder, rows, value, and onChange', () => {
  const result = parser.parse(
   '$notes = ""\nta = Textarea("Notes", "type here", 6, $notes, @Set($notes, $value))\nroot = Card("t", [ta])',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const ta = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(ta.typeName).to.equal('Textarea');
  expect(ta.props['label']).to.equal('Notes');
  expect(ta.props['placeholder']).to.equal('type here');
  expect(ta.props['rows']).to.equal(6);
  expect(ta.props['value']).to.deep.include({ k: 'StateRef', n: '$notes' });
 });

 it('should keep Textarea reactive when value comes from a $variable', () => {
  const result = parser.parse(
   '$notes = ""\nta = Textarea("Notes", undefined, undefined, $notes)\nroot = Card("t", [ta])',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const ta = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(ta.partial).to.equal(false);
 });

 it('should parse Textarea without a label (undefined positional arg parses cleanly)', () => {
  const result = parser.parse(
   '$notes = ""\nta = Textarea(undefined, undefined, undefined, $notes, @Set($notes, $value))\nroot = Card("t", [ta])',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const ta = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(typeof ta.props['label'] === 'string' && ta.props['label'] !== '').to.equal(false);
 });

 it('should include Textarea in the library component list', () => {
  expect(Object.keys(wikiLibrary.components)).to.include('Textarea');
 });
});

describe('when parsing DatePicker', () => {
 let parser: Parser;

 beforeEach(() => {
  parser = createParser(wikiLibrary.toJSONSchema(), WIKI_ROOT_COMPONENT);
 });

 it('should parse DatePicker with label, value, and onChange', () => {
  const result = parser.parse(
   '$due = "2026-01-15"\ndue = DatePicker("Due date", $due, @Set($due, $value))\nroot = Card("t", [due])',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const picker = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(picker.typeName).to.equal('DatePicker');
  expect(picker.props['label']).to.equal('Due date');
  expect(picker.props['value']).to.deep.include({ k: 'StateRef', n: '$due' });
 });

 it('should keep DatePicker reactive when value comes from a $variable', () => {
  const result = parser.parse(
   '$due = "2026-01-15"\ndue = DatePicker("Due date", $due)\nroot = Card("t", [due])',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const picker = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(picker.partial).to.equal(false);
 });

 it('should parse DatePicker without a label (undefined positional arg parses cleanly)', () => {
  const result = parser.parse(
   '$due = "2026-01-15"\ndue = DatePicker(undefined, $due, @Set($due, $value))\nroot = Card("t", [due])',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const picker = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(typeof picker.props['label'] === 'string' && picker.props['label'] !== '').to.equal(false);
 });

 it('should include DatePicker in the library component list', () => {
  expect(Object.keys(wikiLibrary.components)).to.include('DatePicker');
 });
});

describe('when parsing Tabs', () => {
 let parser: Parser;

 beforeEach(() => {
  parser = createParser(wikiLibrary.toJSONSchema(), WIKI_ROOT_COMPONENT);
 });

 it('should parse Tabs with labels first and children second', () => {
  const result = parser.parse(
   'root = Card("t", [tabs])\na = Text("panel a")\nb = Text("panel b")\ntabs = Tabs(["A", "B"], [a, b])',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const tabs = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(tabs.typeName).to.equal('Tabs');
  expect(tabs.props['labels']).to.deep.equal(['A', 'B']);
 });

 it('should parse Tabs with an active index bound to a $variable', () => {
  const result = parser.parse(
   '$tab = 0\na = Text("panel a")\nb = Text("panel b")\ntabs = Tabs(["A", "B"], [a, b], $tab, @Set($tab, $value))\nroot = Card("t", [tabs])',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const tabs = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(tabs.typeName).to.equal('Tabs');
  expect(tabs.props['active']).to.deep.include({ k: 'StateRef', n: '$tab' });
 });

 it('should keep Tabs reactive when active comes from a $variable', () => {
  const result = parser.parse(
   '$tab = 0\na = Text("panel a")\ntabs = Tabs(["A"], [a], $tab)\nroot = Card("t", [tabs])',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const tabs = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(tabs.partial).to.equal(false);
 });

 it('should parse Tabs with no active binding (defaults to first tab)', () => {
  const result = parser.parse(
   'a = Text("panel a")\nb = Text("panel b")\ntabs = Tabs(["A", "B"], [a, b])\nroot = Card("t", [tabs])',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const tabs = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(tabs.props['active']).to.be.undefined;
  expect(tabs.props['onTabChange']).to.be.undefined;
 });

 it('should include Tabs in the library component list', () => {
  expect(Object.keys(wikiLibrary.components)).to.include('Tabs');
 });
});

describe('when parsing Accordion', () => {
 let parser: Parser;

 beforeEach(() => {
  parser = createParser(wikiLibrary.toJSONSchema(), WIKI_ROOT_COMPONENT);
 });

 it('should parse Accordion with a title and children', () => {
  const result = parser.parse(
   'content = Text("body text")\nacc = Accordion("Section", [content])\nroot = Card("t", [acc])',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const accordion = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(accordion.typeName).to.equal('Accordion');
  expect(accordion.props['title']).to.equal('Section');
 });

 it('should parse multiple Accordion items in a Stack', () => {
  const result = parser.parse([
   'a = Text("body a")',
   'b = Text("body b")',
   'acc1 = Accordion("Section 1", [a])',
   'acc2 = Accordion("Section 2", [b])',
   'root = Card("App", Stack([acc1, acc2]))',
  ].join('\n'));
  expect(result.meta.errors).to.deep.equal([]);
 });

 it('should include Accordion in the library component list', () => {
  expect(Object.keys(wikiLibrary.components)).to.include('Accordion');
 });
});

describe('Tooltip component', () => {
 let parser: Parser;

 beforeEach(() => {
  parser = createParser(wikiLibrary.toJSONSchema(), WIKI_ROOT_COMPONENT);
 });

 describe('when parsing a Tooltip wrapping a Button', () => {
  let tooltipNode: ElementNode;
  let parseErrors: unknown[];

  beforeEach(() => {
   const result = parser.parse(
    'tip = Tooltip("Hold for 30 s", [Button("start")])\nroot = Card("t", [tip])',
   );
   parseErrors = result.meta.errors;
   tooltipNode = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  });

  it('should parse without errors', () => {
   expect(parseErrors).to.deep.equal([]);
  });

  it('should bind the text prop', () => {
   expect(tooltipNode.props['text']).to.equal('Hold for 30 s');
  });

  it('should bind children as an array', () => {
   expect(Array.isArray(tooltipNode.props['children'])).to.equal(true);
  });
 });

 describe('when parsing a Tooltip with no children', () => {
  let parseErrors: unknown[];

  beforeEach(() => {
   const result = parser.parse('tip = Tooltip("tip text")\nroot = Card("t", [tip])');
   parseErrors = result.meta.errors;
  });

  it('should parse without errors', () => {
   expect(parseErrors).to.deep.equal([]);
  });
 });
});

describe('createLibraryDefinition', () => {
 it('should return the wiki library with the version id', () => {
  const lib: Library = createLibraryDefinition();
  expect(lib).to.equal(wikiLibrary);
  expect(lib.id).to.equal(WIKI_LIBRARY_VERSION);
 });
});

describe('WikiPageAppCountdown', () => {
 let clock: SinonFakeTimers;

 beforeEach(() => {
  clock = useFakeTimers();
 });

 afterEach(() => {
  clock.restore();
 });

 describe('when formatting remaining time', () => {
  it('should render m:ss and h:mm:ss clamped at zero', () => {
   expect(formatRemaining(30)).to.equal('0:30');
   expect(formatRemaining(90)).to.equal('1:30');
   expect(formatRemaining(3600)).to.equal('1:00:00');
   expect(formatRemaining(0)).to.equal('0:00');
   expect(formatRemaining(-5)).to.equal('0:00');
  });
 });

 describe('when created and connected (idle default)', () => {
  let el: WikiPageAppCountdown;

  beforeEach(async () => {
   el = document.createElement('wiki-page-app-countdown') as WikiPageAppCountdown;
   el.seconds = 3;
   document.body.appendChild(el);
   await el.updateComplete;
  });

  afterEach(() => {
   el.remove();
  });

  it('should show the full duration without ticking', async () => {
   await clock.tickAsync(5000);
   expect(el.remainingSeconds).to.equal(3, 'page load must not start the timer');
   expect(el.finished).to.be.false;
  });

  it('should not dispatch any action while idle', async () => {
   let dispatched = false;
   el.addEventListener(PAGE_APP_ACTION_EVENT, () => {
    dispatched = true;
   });
   await clock.tickAsync(5000);
   expect(dispatched).to.be.false;
  });

  it('should start ticking once running flips to true and stay true at finish', async () => {
   el.running = true;
   await el.updateComplete;
   await clock.tickAsync(1000);
   expect(el.remainingSeconds).to.equal(2);

   await clock.tickAsync(2000);
   expect(el.remainingSeconds).to.equal(0);
   expect(el.finished).to.be.true;
   // Program owns the gate: the element must NOT clear it, or a lit
   // property part would never recommit a program-side true edge again.
   expect(el.running).to.be.true;
  });

  it('should pause where it stands when running flips back to false (post-finish too)', async () => {
   el.running = true;
   await el.updateComplete;
   await clock.tickAsync(3000);
   expect(el.finished).to.be.true;

   el.running = false;
   await el.updateComplete;
   expect(el.remainingSeconds).to.equal(0);

   el.running = true;
   await el.updateComplete;
   expect(el.remainingSeconds).to.equal(3, 'a fresh true edge after finish restarts from full duration');
   expect(el.finished).to.be.false;
   await clock.tickAsync(1000);
   expect(el.remainingSeconds).to.equal(2);
  });

  it('should pause a mid-run clock when running flips back to false', async () => {
   el.running = true;
   await el.updateComplete;
   await clock.tickAsync(1000);
   el.running = false;
   await el.updateComplete;

   await clock.tickAsync(5000);
   expect(el.remainingSeconds).to.equal(2, 'paused clock must freeze');

   el.running = true;
   await el.updateComplete;
   await clock.tickAsync(1000);
   expect(el.remainingSeconds).to.equal(1, 'resume must continue from the frozen value');
  });

  it('should refill the clock when seconds changes while paused', async () => {
   el.running = true;
   await el.updateComplete;
   await clock.tickAsync(2000);
   el.running = false;
   await el.updateComplete;

   el.seconds = 10;
   await el.updateComplete;
   expect(el.remainingSeconds).to.equal(10, 'new duration refills the clock');
   await clock.tickAsync(5000);
   expect(el.remainingSeconds).to.equal(10, 'refill must not start ticking while paused');
  });

  it('should keep ticking after seconds changes while running', async () => {
   el.running = true;
   await el.updateComplete;
   await clock.tickAsync(1000);
   expect(el.remainingSeconds).to.equal(2);

   el.seconds = 10;
   await el.updateComplete;
   expect(el.remainingSeconds).to.equal(10);
   await clock.tickAsync(3000);
   expect(el.remainingSeconds).to.equal(7, 'must tick from the new duration, not the old one');
  });
 });

 describe('when an onComplete plan is set', () => {
  let el: WikiPageAppCountdown;
  const detail: PageAppActionEventDetail[] = [];

  beforeEach(async () => {
   detail.length = 0;
   el = document.createElement('wiki-page-app-countdown') as WikiPageAppCountdown;
   el.seconds = 1;
   el.onComplete = { steps: [{ type: 'set', target: '$holds', valueAST: { k: 'Num', n: 1 } }] };
   document.body.appendChild(el);
   el.addEventListener(PAGE_APP_ACTION_EVENT, (event) => {
    detail.push((event as CustomEvent<PageAppActionEventDetail>).detail);
   });
   el.running = true;
   await el.updateComplete;
  });

  afterEach(() => {
   el.remove();
  });

  it('should fire a wiki-page-app-action with the plan when it hits zero', async () => {
   await clock.tickAsync(1000);
   expect(el.finished).to.be.true;
   expect(detail).to.have.length(1);
   expect(detail[0]?.plan?.steps).to.have.length(1);
   expect(detail[0]?.plan?.steps[0]?.type).to.equal('set');
   expect(detail[0]?.plan?.steps[0]?.target).to.equal('$holds');
  });

  it('should fire the action exactly once even if time keeps passing', async () => {
   await clock.tickAsync(1000);
   await clock.tickAsync(5000);
   expect(detail).to.have.length(1);
  });

  it('should fire again on a genuine restart after completion (false→true edge)', async () => {
   await clock.tickAsync(1000);
   expect(detail).to.have.length(1);

   // The program must own the edge: Pair @Set($running, false) into
   // onComplete, then a later @Set($running, true) recommits — a true
   // that was never cleared internally would never recommit.
   el.running = false;
   await el.updateComplete;
   el.running = true;
   await el.updateComplete;
   await clock.tickAsync(1000);
   expect(detail).to.have.length(2, 'a fresh started run completes and fires again');
  });
 });

 describe('when no onComplete plan is set', () => {
  let el: WikiPageAppCountdown;
  let dispatched: boolean;

  beforeEach(async () => {
   dispatched = false;
   el = document.createElement('wiki-page-app-countdown') as WikiPageAppCountdown;
   el.seconds = 1;
   document.body.appendChild(el);
   el.addEventListener(PAGE_APP_ACTION_EVENT, () => {
    dispatched = true;
   });
   el.running = true;
   await el.updateComplete;
  });

  afterEach(() => {
   el.remove();
  });

  it('should complete silently without dispatching any action', async () => {
   await clock.tickAsync(1000);
   expect(el.finished).to.be.true;
   expect(dispatched).to.be.false;
  });
 });
});

describe('when parsing Image', () => {
 let parser: Parser;

 beforeEach(() => {
  parser = createParser(wikiLibrary.toJSONSchema(), WIKI_ROOT_COMPONENT);
 });

 it('should map positional args to src, alt, width, height, fit in key order', () => {
  const result = parser.parse(
   'root = Card("t", [i])\ni = Image("/uploads/sha256-AAAA?filename=hero.png", "a hero image", 480, 320, "contain")',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const image = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(image.typeName).to.equal('Image');
  expect(image.props['src']).to.equal('/uploads/sha256-AAAA?filename=hero.png');
  expect(image.props['alt']).to.equal('a hero image');
  expect(image.props['width']).to.equal(480);
  expect(image.props['height']).to.equal(320);
  expect(image.props['fit']).to.equal('contain');
 });

 it('should parse a fully-qualified https src without dimensions', () => {
  const result = parser.parse(
   'root = Card("t", [i])\ni = Image("https://example.com/hero.jpg", "hero")',
  );
  expect(result.meta.errors).to.deep.equal([]);
  const image = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(image.typeName).to.equal('Image');
  expect(image.props['src']).to.equal('https://example.com/hero.jpg');
  expect(image.props['alt']).to.equal('hero');
  expect(image.props['width']).to.satisfy((v: unknown) => v === undefined || v === null);
  expect(image.props['height']).to.satisfy((v: unknown) => v === undefined || v === null);
  expect(image.props['fit']).to.satisfy((v: unknown) => v === undefined || v === null);
 });

 it('should reject a non-string src at parse time', () => {
  const result = parser.parse('root = Card("t", [i])\ni = Image(42, "alt")');
  const codes = result.meta.errors.map((e) => e.code);
  expect(codes).to.include('type-mismatch');
 });

 it('should accept an absent alt as a decorative image', () => {
  const result = parser.parse('root = Card("t", [i])\ni = Image("/uploads/sha256-AAAA?filename=dot.png")');
  expect(result.meta.errors).to.deep.equal([]);
  const image = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(image.typeName).to.equal('Image');
  expect(image.props['alt']).to.satisfy((v: unknown) => v === undefined || v === null);
 });

 it('should accept an explicitly empty alt for a decorative image', () => {
  const result = parser.parse('root = Card("t", [i])\ni = Image("/uploads/sha256-AAAA?filename=dot.png", "")');
  expect(result.meta.errors).to.deep.equal([]);
  const image = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  expect(image.typeName).to.equal('Image');
  expect(image.props['alt']).to.equal('');
 });

 it('should reject non-numeric width and height at parse time', () => {
  const widthBad = parser.parse('root = Card("t", [i])\ni = Image("/uploads/sha256-AAAA", "a", "wide")');
  const heightBad = parser.parse('root = Card("t", [i])\ni = Image("/uploads/sha256-AAAA", "a", 100, "tall")');
  for (const result of [widthBad, heightBad]) {
   const codes = result.meta.errors.map((e) => e.code);
   expect(codes).to.include('type-mismatch');
  }
 });

 it('should reject an out-of-vocabulary fit value at parse time', () => {
  const result = parser.parse('root = Card("t", [i])\ni = Image("/uploads/sha256-AAAA", "a", 100, 100, "stretch")');
  const codes = result.meta.errors.map((e) => e.code);
  expect(codes).to.include('type-mismatch');
 });

 it('should parse the help-doc Image example with zero errors', () => {
  // internal/syspage/embedded/help_page_apps.md ships this program as
  // the Display: Image example; the help page advertises
  // parse-verified programs, so pin it in the suite.
  const result = parser.parse([
   'hero = Image("/uploads/sha256-CU7VONBJPNC6XSXU2I3QT2WDP2ASRMHSEKJZPQEV4DI2ML6IXJBA===?filename=paprika-chicken.png", "paprika chicken fresh out of the oven", 720, 405, "cover")',
   'chefBadge = Image("https://upload.wikimedia.org/wikipedia/commons/6/6a/Chef.png", "chef mascot", 96, 96, "contain")',
   'ribbon = Image("/uploads/sha256-oBk2EDev81Ge2ce6saJlXuzvxW1gao6U0NVAXwboco6====?filename=ribbon.png")',
   'root = Card("Paprika chicken", Stack([',
   '  hero,',
   '  Stack([chefBadge, Text("as made by you")], "horizontal", "sm"),',
   '  ribbon,',
   ']))',
  ].join('\n'));
  expect(result.meta.errors).to.deep.equal([]);
 });
});

describe('interpolateMicTemplate', () => {
 describe('when template is undefined', () => {
  it('should return the transcript unchanged', () => {
   expect(interpolateMicTemplate(undefined, 'hello world')).to.equal('hello world');
  });
 });

 describe('when template is an empty string', () => {
  it('should return the transcript unchanged', () => {
   expect(interpolateMicTemplate('', 'hello world')).to.equal('hello world');
  });
 });

 describe('when template has no placeholder', () => {
  it('should return the template string as-is', () => {
   expect(interpolateMicTemplate('add note', 'hello world')).to.equal('add note');
  });
 });

 describe('when template contains the {{transcript}} placeholder once', () => {
  it('should replace the placeholder with the transcript', () => {
   expect(interpolateMicTemplate('add note: {{transcript}}', 'hello world')).to.equal('add note: hello world');
  });
 });

 describe('when template contains the {{transcript}} placeholder multiple times', () => {
  it('should replace every occurrence', () => {
   expect(interpolateMicTemplate('{{transcript}} (repeat: {{transcript}})', 'yo')).to.equal('yo (repeat: yo)');
  });
 });
});

describe('WikiPageAppMicButton', () => {
 describe('when SpeechRecognition is not available (degradation path)', () => {
  let savedSR: unknown;
  let savedWebkitSR: unknown;

  beforeEach(() => {
   const g = globalThis as Record<string, unknown>;
   savedSR = g['SpeechRecognition'];
   savedWebkitSR = g['webkitSpeechRecognition'];
   delete g['SpeechRecognition'];
   delete g['webkitSpeechRecognition'];
  });

  afterEach(() => {
   const g = globalThis as Record<string, unknown>;
   if (savedSR !== undefined) g['SpeechRecognition'] = savedSR;
   if (savedWebkitSR !== undefined) g['webkitSpeechRecognition'] = savedWebkitSR;
  });

  describe('when element is connected', () => {
   let el: WikiPageAppMicButton;

   beforeEach(async () => {
    const { fixture } = await import('@open-wc/testing');
    const { html: litHtml } = await import('lit');
    el = await fixture<WikiPageAppMicButton>(litHtml`<wiki-page-app-mic-button .label=${'Speak'}></wiki-page-app-mic-button>`);
    await el.updateComplete;
   });

   it('should render a disabled button', () => {
    const btn = el.shadowRoot?.querySelector('button');
    expect(btn?.disabled).to.equal(true);
   });

   it('should include the label text in the mic-label', () => {
    const label = el.shadowRoot?.querySelector('.mic-label');
    expect(label?.textContent?.trim()).to.include('Speak');
   });

   it('should expose the label as the accessible name', () => {
    const btn = el.shadowRoot?.querySelector('button');
    expect(btn?.getAttribute('aria-label')).to.include('Speak');
   });

   it('should render the unsupported label', () => {
    const label = el.shadowRoot?.querySelector('.mic-unsupported-label');
    expect(label).to.exist;
   });
  });
 });

 describe('when parsing MicButton in the wiki library', () => {
  let parser: ReturnType<typeof createParser>;

  beforeEach(() => {
   parser = createParser(wikiLibrary.toJSONSchema(), WIKI_ROOT_COMPONENT);
  });

  it('should parse MicButton with label as the first positional arg', () => {
   const result = parser.parse('root = Card("t", [m])\nm = MicButton("Dictate")');
   expect(result.meta.errors).to.deep.equal([]);
   const mic = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
   expect(mic.typeName).to.equal('MicButton');
   expect(mic.props['label']).to.equal('Dictate');
  });

  it('should parse MicButton with label and template', () => {
   const result = parser.parse('root = Card("t", [m])\nm = MicButton("Speak", "note: {{transcript}}")');
   expect(result.meta.errors).to.deep.equal([]);
   const mic = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
   expect(mic.props['label']).to.equal('Speak');
   expect(mic.props['template']).to.equal('note: {{transcript}}');
  });

  it('should parse MicButton with mode tap as the third positional arg', () => {
   const result = parser.parse('root = Card("t", [m])\nm = MicButton("Speak", undefined, "tap")');
   expect(result.meta.errors).to.deep.equal([]);
   const mic = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
   expect(mic.props['mode']).to.equal('tap');
  });

  it('should reject an unknown mode value', () => {
   const result = parser.parse('root = Card("t", [m])\nm = MicButton("Speak", undefined, "push")');
   const codes = result.meta.errors.map((e) => e.code);
   expect(codes).to.include('type-mismatch');
  });

  it('should include MicButton in the library component list', () => {
   expect(Object.keys(wikiLibrary.components)).to.include('MicButton');
  });
 });
});

describe('when parsing ActionBar in the wiki library', () => {
 let parser: ReturnType<typeof createParser>;

 beforeEach(() => {
  parser = createParser(wikiLibrary.toJSONSchema(), WIKI_ROOT_COMPONENT);
 });

 describe('when ActionBar has only primary', () => {
  let result: ReturnType<ReturnType<typeof createParser>['parse']>;
  let bar: ElementNode;

  beforeEach(() => {
   result = parser.parse('root = Card("t", [ab])\nab = ActionBar(p)\np = Button("Next")');
   bar = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  });

  it('should parse without errors', () => {
   expect(result.meta.errors).to.deep.equal([]);
  });

  it('should set typeName to ActionBar', () => {
   expect(bar.typeName).to.equal('ActionBar');
  });

  it('should map primary to the first positional arg', () => {
   expect((bar.props['primary'] as ElementNode).typeName).to.equal('Button');
  });

  it('should leave secondary and destructive undefined', () => {
   expect(bar.props['secondary']).to.be.undefined;
   expect(bar.props['destructive']).to.be.undefined;
  });
 });

 describe('when ActionBar has primary, secondary, and destructive', () => {
  let result: ReturnType<ReturnType<typeof createParser>['parse']>;
  let bar: ElementNode;

  beforeEach(() => {
   result = parser.parse([
    'root = Card("t", [ab])',
    'ab = ActionBar(p, [s1, s2], d)',
    'p = Button("Finish")',
    's1 = Button("Back", undefined, "ghost")',
    's2 = Button("Skip", undefined, "secondary")',
    'd = Button("Reset", undefined, "danger")',
   ].join('\n'));
   bar = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  });

  it('should parse without errors', () => {
   expect(result.meta.errors).to.deep.equal([]);
  });

  it('should map secondary array to the second positional arg', () => {
   expect(bar.props['secondary']).to.have.lengthOf(2);
  });

  it('should map destructive to the third positional arg', () => {
   expect((bar.props['destructive'] as ElementNode).typeName).to.equal('Button');
  });
 });

 describe('when ActionBar skips secondary with undefined and provides destructive', () => {
  let result: ReturnType<ReturnType<typeof createParser>['parse']>;
  let bar: ElementNode;

  beforeEach(() => {
   result = parser.parse([
    'root = Card("t", [ab])',
    'ab = ActionBar(p, undefined, d)',
    'p = Button("Save")',
    'd = Button("Delete", undefined, "danger")',
   ].join('\n'));
   bar = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  });

  it('should parse without errors', () => {
   expect(result.meta.errors).to.deep.equal([]);
  });

  it('should leave secondary null', () => {
   expect(bar.props['secondary']).to.be.null;
  });

  it('should bind destructive', () => {
   expect((bar.props['destructive'] as ElementNode).typeName).to.equal('Button');
  });
 });
});

describe('wiki-core@6 polish', () => {
 let parser: ReturnType<typeof createParser>;

 beforeEach(() => {
  parser = createParser(wikiLibrary.toJSONSchema(), WIKI_ROOT_COMPONENT);
 });

 describe('when checking the expanded Icon registry', () => {
  const newIcons = [
   'plus', 'minus', 'trash', 'edit', 'search', 'star', 'heart', 'flame',
   'trophy', 'bell', 'refresh', 'home', 'link', 'settings', 'filter', 'copy',
  ];

  it('should include all 16 new icons in ICON_NAMES', () => {
   for (const name of newIcons) {
    expect(ICON_NAMES, name).to.include(name);
   }
  });
 });

 describe('when parsing reactive disabled prop on interactive controls', () => {
  let result: ReturnType<ReturnType<typeof createParser>['parse']>;

  beforeEach(() => {
   result = parser.parse([
    '$locked = true',
    '$txt = "a"',
    '$sel = "x"',
    '$flag = false',
    '$num = 5',
    '$date = "2026-01-01"',
    'root = Card("Controls", Stack([b, inp, sel, sw, cb, rad, sl, num, ta, dp]))',
    'b = Button("Save", @Set($flag, true), "primary", $locked)',
    'inp = Input("Name", $txt, @Set($txt, $value), "placeholder", $locked)',
    'sel = Select("Pick", $sel, @Set($sel, $value), ["x", "y"], $locked)',
    'sw = Switch("Toggle", $flag, @Set($flag, $value), $locked)',
    'cb = Checkbox("Agree", $flag, @Set($flag, $value), $locked)',
    'rad = Radio("Mode", ["a", "b"], $sel, @Set($sel, $value), $locked)',
    'sl = Slider("Level", 0, 10, 1, $num, @Set($num, $value), $locked)',
    'num = NumberInput("Reps", 1, 50, 1, $num, @Set($num, $value), $locked)',
    'ta = Textarea("Notes", "type", 3, $txt, @Set($txt, $value), $locked)',
    'dp = DatePicker("Date", $date, @Set($date, $value), $locked)',
   ].join('\n'));
  });

  it('should parse all ten controls with trailing disabled binding without errors', () => {
   expect(result.meta.errors).to.deep.equal([]);
  });
 });
});

describe('wiki-core@8 flexbox layout (Stack alignment/justify/wrap and Flex)', () => {
 let parser: Parser;

 beforeEach(() => {
  parser = createParser(wikiLibrary.toJSONSchema(), WIKI_ROOT_COMPONENT);
 });

 describe('when parsing Stack with align, justify, and wrap', () => {
  let result: ReturnType<Parser['parse']>;
  let stack: ElementNode;

  beforeEach(() => {
   result = parser.parse([
    'voiceBtn = MicButton("Dictate")',
    's = Stack([voiceBtn], "horizontal", "sm", "center", "center", true)',
    'root = Card("Pantry", [s])',
   ].join('\n'));
   stack = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  });

  it('should parse with zero errors', () => {
   expect(result.meta.errors).to.deep.equal([]);
  });

  it('should bind align to center', () => {
   expect(stack.props['align']).to.equal('center');
  });

  it('should bind justify to center', () => {
   expect(stack.props['justify']).to.equal('center');
  });

  it('should bind wrap to true', () => {
   expect(stack.props['wrap']).to.be.true;
  });
 });

 describe('when parsing Stack with every valid align and justify value', () => {
  let alignResults: ReturnType<Parser['parse']>[];
  let justifyResults: ReturnType<Parser['parse']>[];

  beforeEach(() => {
   alignResults = ['start', 'center', 'end', 'stretch'].map((align) =>
    parser.parse(`root = Card("t", [s])\ns = Stack([Text("a")], "vertical", "sm", "${align}")`),
   );
   justifyResults = ['start', 'center', 'end', 'between', 'around'].map((justify) =>
    parser.parse(`root = Card("t", [s])\ns = Stack([Text("a")], "horizontal", "sm", "center", "${justify}")`),
   );
  });

  it('should accept every valid align value', () => {
   for (const res of alignResults) {
    expect(res.meta.errors).to.deep.equal([]);
   }
  });

  it('should accept every valid justify value', () => {
   for (const res of justifyResults) {
    expect(res.meta.errors).to.deep.equal([]);
   }
  });
 });

 describe('when parsing Stack with an invalid align value', () => {
  let errorCodes: string[];

  beforeEach(() => {
   const result = parser.parse('root = Card("t", [s])\ns = Stack([Text("a")], "horizontal", "sm", "middle")');
   errorCodes = result.meta.errors.map((e) => e.code);
  });

  it('should report a type-mismatch error', () => {
   expect(errorCodes).to.include('type-mismatch');
  });
 });

 describe('when parsing Stack with an invalid justify value', () => {
  let errorCodes: string[];

  beforeEach(() => {
   const result = parser.parse('root = Card("t", [s])\ns = Stack([Text("a")], "horizontal", "sm", "center", "evenly")');
   errorCodes = result.meta.errors.map((e) => e.code);
  });

  it('should report a type-mismatch error', () => {
   expect(errorCodes).to.include('type-mismatch');
  });
 });

 describe('when parsing Flex with gap, align, justify, wrap, and direction', () => {
  let result: ReturnType<Parser['parse']>;
  let flex: ElementNode;

  beforeEach(() => {
   result = parser.parse([
    'row = Flex([Text("Chicken"), Badge("Proteins")], "sm", "center", "between", true, "row")',
    'root = Card("Pantry", [row])',
   ].join('\n'));
   flex = (result.root?.props['children'] as ElementNode[])[0] as ElementNode;
  });

  it('should parse with zero errors', () => {
   expect(result.meta.errors).to.deep.equal([]);
  });

  it('should set typeName to Flex', () => {
   expect(flex.typeName).to.equal('Flex');
  });

  it('should bind gap to sm', () => {
   expect(flex.props['gap']).to.equal('sm');
  });

  it('should bind align to center', () => {
   expect(flex.props['align']).to.equal('center');
  });

  it('should bind justify to between', () => {
   expect(flex.props['justify']).to.equal('between');
  });

  it('should bind wrap to true', () => {
   expect(flex.props['wrap']).to.be.true;
  });

  it('should bind direction to row', () => {
   expect(flex.props['direction']).to.equal('row');
  });
 });

 describe('when parsing nested Flex inside Stack and Flex', () => {
  let result: ReturnType<Parser['parse']>;

  beforeEach(() => {
   result = parser.parse([
    'header = Flex([Text("Oats"), Badge("Grains")], "sm", "center", "between")',
    'actions = Flex([Button("Shop"), Button("Restocked")], "sm")',
    'root = Card("Item", Stack([header, actions], "vertical", "sm"))',
   ].join('\n'));
  });

  it('should parse with zero errors', () => {
   expect(result.meta.errors).to.deep.equal([]);
  });
 });

 describe('when parsing Flex with an invalid direction', () => {
  let errorCodes: string[];

  beforeEach(() => {
   const result = parser.parse('root = Card("t", [f])\nf = Flex([Text("a")], "sm", "center", "start", true, "diagonal")');
   errorCodes = result.meta.errors.map((e) => e.code);
  });

  it('should report a type-mismatch error', () => {
   expect(errorCodes).to.include('type-mismatch');
  });
 });
});

describe('wiki-core@10 @Navigate action and pure functions', () => {
 let parser: Parser;

 beforeEach(() => {
  parser = createParser(wikiLibrary.toJSONSchema(), WIKI_ROOT_COMPONENT);
 });

 describe('when parsing @Navigate action calls', () => {
  let viewResult: ReturnType<Parser['parse']>;
  let bareResult: ReturnType<Parser['parse']>;

  beforeEach(() => {
   viewResult = parser.parse('root = Card("t", [b])\nb = Button("Open", @Navigate("grocery_list"))');
   bareResult = parser.parse('root = Card("t", [b])\nb = Button("Focus", @Navigate("pomodoro", true))');
  });

  it('should parse @Navigate(page) with zero errors', () => {
   expect(viewResult.meta.errors).to.deep.equal([]);
  });

  it('should parse @Navigate(page, true) with zero errors', () => {
   expect(bareResult.meta.errors).to.deep.equal([]);
  });
 });

 describe('when parsing all newly registered pure functions', () => {
  let result: ReturnType<Parser['parse']>;

  beforeEach(() => {
   result = parser.parse([
    '$q = "oil"',
    'items = [{ name: "Olive Oil", cat: "Oils" }, { name: "Eggs", cat: "Proteins" }]',
    'matched = @Search(items, $q, ["name", "cat"])',
    'cats = @Concat(["All"], @Unique(items, "cat"))',
    'groups = @GroupBy(items, "cat")',
    'found = @Find(items, "name", "Eggs")',
    'top = @Slice(items, 0, 1)',
    'summary = @Join(@Pluck(matched, "name"), ", ")',
    'hasOils = @Includes(cats, "Oils")',
    'today = @Today()',
    'now = @Now()',
    'norm = @Lower(@Trim(@Upper("  Hi  ")))',
    'root = Card("Fns", [Text(summary), Text(today), Text(now), Text(norm), Text(found.name), Text(hasOils), Text(groups[0].count), Text(top[0].name)])',
   ].join('\n'));
  });

  it('should parse with zero errors', () => {
   expect(result.meta.errors).to.deep.equal([]);
  });
 });

 describe('when generating the system prompt', () => {
  let prompt: string;

  beforeEach(() => {
   prompt = generateWikiSystemPrompt();
  });

  it('should advertise @Navigate and the new pure functions', () => {
   expect(prompt).to.include('Navigate(');
   expect(prompt).to.include('@Search');
   expect(prompt).to.include('@GroupBy');
   expect(prompt).to.include('@Today');
  });
 });
});
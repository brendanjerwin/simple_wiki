/**
 * Renderer for parsed OpenUI Lang page app programs over the wiki library.
 *
 * Renders `ParseResult` trees: parses a program source string (or a merged
 * patch), evaluates `$variables` and Query()/Mutation() statements through a
 * lang-core `ToolProvider`, and maps `ElementNode.typeName` to the wiki
 * library's component render functions. Action plans (from @Set, @Reset,
 * @ToAssistant, @OpenUrl, @Run) are surfaced through a `wiki-page-app-action`
 * event so the host executes them against the wiki.
 */
import { nothing, type TemplateResult } from 'lit';
import {
 createParser,
 createQueryManager,
 createStore,
 evaluate,
 evaluateRoot,
 mergeStatements,
 isReactiveAssign,
 stripReactiveAssign,
 type ASTNode,
 type ElementNode,
 type EvaluationContext,
 type EvalContext,
 type ParseResult,
 type QueryManager,
 type Store,
 type ToolProvider,
} from '@openuidev/lang-core';
import {
 WIKI_ROOT_COMPONENT,
 wikiLibrary,
 type WikiRenderer,
} from './library.js';

/** JSON-schema shape of a registered library action (mirrors lang-core's internal FunctionSchema). */
interface LibraryActionSchema {
 description?: string;
 params: Record<string, unknown>;
}
/**
 * Library actions (`@Beep`, …) as JSON schemas, threaded into evaluation
 * contexts so `@Name(...)` action-call ASTs evaluate to `custom_action`
 * steps (lang-core drops unregistered action names instead of planning
 * them). The schema is stable, so cache it once at module scope.
 */
const librarySchema = wikiLibrary.toJSONSchema();
const libraryActions: Record<string, LibraryActionSchema> = librarySchema.actions ?? {};

/**
 * Library functions (`@Pluck`, …) wired into evaluation contexts alongside
 * their JSON-schema parameter definitions from `wikiLibrary.toJSONSchema()`.
 */
const libraryFunctions: NonNullable<EvaluationContext['functions']> = Object.fromEntries(
 Object.entries(wikiLibrary.functions ?? {}).flatMap(([name, def]) => {
  const fnSchema = librarySchema.functions?.[name];
  if (!fnSchema) return [];
  return [
   [
    name,
    {
     params: fnSchema.params,
     ...(fnSchema.returns ? { returns: fnSchema.returns } : {}),
     fn: def.fn,
    },
   ],
  ];
 }),
);

/**
 * Host-side executor for page app action plans. The host subscribes to
 * `onStateChange` so every @Set/@Reset flushes the LIVE lang-core store
 * snapshot rather than a stale persisted copy.
 */
export interface PageAppActionContext {
 /** Flush the live store snapshot (all $variable values). */
 setState(snapshot: Record<string, unknown>): void;
 /** Send the user's message to the assistant chat for the page. */
 toAssistant(message: string): void;
 /** Open a URL in a new tab. */
 openUrl(url: string): void;
 /** Invalidate and refire query results. */
 rerun(statementIds?: string[]): void;
}

/** A template plus the parse diagnostics for the rendered program. */
export interface RenderedPageApp {
 template: TemplateResult | typeof nothing;
 /** Parse/runtime errors for the program (unknown components, etc.). */
 errors: { code: string; message: string; component?: string; statementId?: string }[];
 /** $variable declarations materialized by parsing the program. */
 stateDeclarations: Record<string, unknown>;
}

/** Active parsed Query() statement with its resolved tool name and args. */
export interface ActiveQueryBinding {
 statementId: string;
 toolName: string;
 args: Record<string, unknown>;
}

/**
 * Sentinel substituted for `$value` when evaluating custom-action arguments
 * (`@Call`, `@Notify`, `@Copy`, `@Speak`, `@Navigate`, `@ToAssistant`) at
 * render time. At action execution time, the host replaces this sentinel with
 * the live control value emitted by Switch/Select/Input/Stepper/Rating/etc.
 */
export const ACTION_VALUE_SENTINEL = '\u0000__WIKI_PAGE_APP_EVENT_VALUE__\u0000';

function stringifyActionValue(inputValue: unknown): string {
 if (inputValue == null) return '';
 if (typeof inputValue === 'string') return inputValue;
 if (typeof inputValue === 'number' || typeof inputValue === 'boolean' || typeof inputValue === 'bigint') {
  return String(inputValue);
 }
 return JSON.stringify(inputValue);
}

/**
 * Recursively replace `ACTION_VALUE_SENTINEL` with the live `inputValue`.
 * Exact matches preserve the exact runtime type (boolean, number, array, etc.);
 * interpolated strings replace the sentinel substring with a scalar/JSON representation.
 */
export function substituteActionValue(value: unknown, inputValue: unknown): unknown {
 if (value === ACTION_VALUE_SENTINEL) {
  return inputValue;
 }
 if (typeof value === 'string') {
  if (!value.includes(ACTION_VALUE_SENTINEL)) return value;
  return value.replaceAll(ACTION_VALUE_SENTINEL, stringifyActionValue(inputValue));
 }
 if (Array.isArray(value)) {
  return value.map((item) => substituteActionValue(item, inputValue));
 }
 if (value != null && typeof value === 'object') {
  const out: Record<string, unknown> = {};
  for (const [key, entry] of Object.entries(value)) {
   out[key] = substituteActionValue(entry, inputValue);
  }
  return out;
 }
 return value;
}

/**
 * Renderer handle: `render(source, persistedState)` renders one program;
 * `store` is the live lang-core store (source of truth for flushes);
 * `queryManager` tracks Query()/Mutation() results (subscribe for repaints);
 * `refetch` invalidates queries; `fireMutation` runs a Mutation() statement;
 * `getActiveQueries` lists currently registered Query() calls and their args.
 */
export interface WikiPageAppRuntime {
 render(source: string, persistedState: Record<string, unknown>): RenderedPageApp;
 store: Store;
 queryManager: QueryManager;
 /** Evaluate a raw AST node (a @Set step's valueAST) against the live store. */
 evaluateStepValue(ast: unknown, extraScope?: Record<string, unknown>): unknown;
 /** Execute a declared Mutation() statement against the live store, query snapshot, and optional control `$value`. */
 fireMutation(statementId: string, inputValue?: unknown): Promise<boolean>;
 /** List active Query() statements and their resolved tool names/args. */
 getActiveQueries(): ActiveQueryBinding[];
 refetch(statementIds?: string[]): void;
}

/**
 * Merge a full page app program with a patch program. Delegates to
 * lang-core's `mergeStatements`.
 */
export function mergePageAppPatch(existing: string, patch: string, rootId?: string): string {
 return mergeStatements(existing, patch, rootId);
}

function isTemplate(value: unknown): TemplateResult | typeof nothing {
 if (value != null && typeof value === 'object' && '_$litType$' in value) {
  // eslint-disable-next-line @typescript-eslint/no-unsafe-type-assertion -- _$litType$ is lit's runtime template discriminator
  return value as TemplateResult;
 }
 return nothing;
}

function isElementNode(value: unknown): value is ElementNode {
 return (
  typeof value === 'object'
  && value !== null
  && 'type' in value
  && value.type === 'element'
  && 'typeName' in value
  && typeof value.typeName === 'string'
 );
}

/**
 * Build a page app renderer over the wiki library.
 */
export function generateWikiPageAppRenderer(
 toolProvider: ToolProvider | null,
 actionContext: PageAppActionContext,
): WikiPageAppRuntime {
 const parser = createParser(wikiLibrary.toJSONSchema(), WIKI_ROOT_COMPONENT);
 const queryManager = createQueryManager(toolProvider);
 const store = createStore();

 let lastParsedSource: string | null = null;
 let lastResult: ParseResult | null = null;
 let lastErrors: RenderedPageApp['errors'] = [];
 let lastDeclarations: Record<string, unknown> = {};

  // Build an EvaluationContext that resolves both reactive $state bindings
  // (from store) and Query()/Mutation() statement bindings (from queryManager
  // snapshot). Non-$ Query bindings compile to Ref/RuntimeRef nodes which call
  // resolveRef(), whereas $state bindings compile to StateRef nodes which check
  // extraScope then getState(). Checking the query snapshot in resolveRef ensures
  // `fm = Query(...)` resolves identically to `$fm = Query(...)`.
  const buildEvaluationContext = (
   extraScope?: Record<string, unknown>,
   includeActionValueSentinel = false,
  ): EvaluationContext => {
   const querySnapshot = queryManager.getSnapshot();
   const mergedScope = extraScope ? { ...querySnapshot, ...extraScope } : querySnapshot;
   const lookupValue = (name: string): unknown => {
    if (Object.hasOwn(mergedScope, name)) return mergedScope[name];
    const stored = store.get(name);
    if (includeActionValueSentinel && name === '$value' && stored == null) {
     return ACTION_VALUE_SENTINEL;
    }
    return stored;
   };
   return {
    getState: lookupValue,
    resolveRef: lookupValue,
    actions: libraryActions,
    functions: libraryFunctions,
    extraScope: mergedScope,
   };
  };

  // evaluate+render phase shared by render/repaint: no re-parse, no
  // re-fire of Query RPCs (evaluateQueries happens only in render()).
  const evaluateAndRender = (): RenderedPageApp => {
   if (lastResult == null) {
    return { template: nothing, errors: [], stateDeclarations: {} };
   }
   const evaluationContext = buildEvaluationContext(undefined, true);
   const evalContext: EvalContext = {
    ctx: evaluationContext,
    library: wikiLibrary,
    store,
   };
   const evaluatedRoot = evaluateRoot(lastResult, evalContext);
   return {
    template: evaluatedRoot === null ? nothing : isTemplate(renderTree(evaluatedRoot, evaluationContext)),
    errors: lastErrors,
    stateDeclarations: lastDeclarations,
   };
  };

  const render = (source: string, persistedState: Record<string, unknown>): RenderedPageApp => {
   if (source === lastParsedSource && lastResult != null) {
    // Same program: re-evaluate against current snapshots (no re-parse,
    // no Query refires). Hydration state updates still apply.
    store.initialize(lastDeclarations, persistedState ?? {});
    return evaluateAndRender();
   }

   const result = parser.parse(source);
   lastParsedSource = source;
   lastResult = result;
   store.initialize(result.stateDeclarations, persistedState ?? {});
   lastDeclarations = result.stateDeclarations;

   const evaluationContext = buildEvaluationContext();

   hydrateQueriesAndMutations(result, { queryManager, evaluationContext });

   lastErrors = [
    ...result.meta.errors.map((err) => ({
     code: err.code,
     message: err.message,
     component: err.component,
     statementId: err.statementId ?? '',
    })),
    ...collectEmptyButtonLabelDiagnostics(result.root),
   ];

   return evaluateAndRender();
  };

  return {
   render,
   store,
   queryManager,
   /**
    * Evaluate a raw AST node (e.g. a @Set step's valueAST — may be a
    * BinOp like `$n + 1`) against the live store; the host's hand-rolled
    * readStepValue can't do arithmetic.
    */
   evaluateStepValue: (ast: unknown, extraScope?: Record<string, unknown>): unknown => {
    if (ast == null || typeof ast !== 'object') return undefined;
    const evaluationContext = buildEvaluationContext(extraScope);
    // Parsed AST nodes carry no runtime discriminator beyond object-ness;
    // this value came from the parser, so the structural cast is the typed
    // boundary. eslint@typescript-eslint/no-unsafe-type-assertion is disabled
    // for this single parser-output trust point.
    // eslint-disable-next-line @typescript-eslint/no-unsafe-type-assertion -- parser-produced AST node; no runtime discriminator exists
    return evaluate(ast as ASTNode, evaluationContext);
   },
   fireMutation: async (statementId: string, inputValue?: unknown): Promise<boolean> => {
    const mn = lastResult?.mutationStatements.find((m) => m.statementId === statementId);
    if (!mn) return false;
    const extraScope = inputValue !== undefined ? { $value: inputValue } : undefined;
    const evaluationContext = buildEvaluationContext(extraScope);
    const rawArgs = mn.argsAST ? evaluate(mn.argsAST, evaluationContext) : {};
    const evaluatedArgs = isPlainArgsRecord(rawArgs) ? rawArgs : {};
    return queryManager.fireMutation(statementId, evaluatedArgs);
   },
   getActiveQueries: (): ActiveQueryBinding[] => {
    if (lastResult == null) return [];
    const active: ActiveQueryBinding[] = [];
    for (const stmt of lastResult.queryStatements) {
     const call = queryManager.getCall?.(stmt.statementId);
     if (call == null) continue;
     active.push({
      statementId: stmt.statementId,
      toolName: call.toolName,
      args: isPlainArgsRecord(call.args) ? call.args : {},
     });
    }
    return active;
   },
   refetch: (statementIds?: string[]) => {
    queryManager.invalidate(statementIds);
    actionContext.rerun(statementIds);
   },
  };
 }

function isPlainArgsRecord(value: unknown): value is Record<string, unknown> {
 return value != null && typeof value === 'object' && !Array.isArray(value);
}

/**
 * Walk an ElementNode tree (depth-first), visiting every element.
 * Descends into array-valued props and nested element props.
 */
function walkElementTree(node: unknown, visit: (el: ElementNode) => void): void {
 if (node == null) return;
 if (Array.isArray(node)) {
  for (const child of node) {
   walkElementTree(child, visit);
  }
  return;
 }
 if (!isElementNode(node)) return;
 visit(node);
 for (const value of Object.values(node.props)) {
  walkElementTree(value, visit);
 }
}

/**
 * Post-parse validation: collect diagnostics for Button elements whose
 * `label` prop is a literal empty or whitespace-only string.
 *
 * Dynamic labels ($variable, expressions) are not flagged — they may
 * evaluate to non-empty text at runtime.
 */
function collectEmptyButtonLabelDiagnostics(root: ElementNode | null): RenderedPageApp['errors'] {
 const diagnostics: RenderedPageApp['errors'] = [];

 walkElementTree(root, (el) => {
  if (el.typeName !== 'Button') return;
  const label = el.props['label'];
  if (typeof label === 'string' && label.trim() === '') {
   diagnostics.push({
    code: 'empty-button-label',
    message: 'Button has an empty label — it renders as an unlabeled rectangle. Give it visible text or remove it.',
    component: 'Button',
    statementId: el.statementId ?? '',
   });
  }
 });

 return diagnostics;
}

function hydrateQueriesAndMutations(
 result: ParseResult,
 runtime: { queryManager: QueryManager; evaluationContext: EvaluationContext },
): void {
 const { queryManager, evaluationContext } = runtime;

 const toolNameOf = (ast: ASTNode | null): string | null => {
  if (!ast) return null;
  const value = evaluate(ast, evaluationContext);
  return typeof value === 'string' ? value : null;
 };

 queryManager.registerMutations(
  result.mutationStatements.flatMap((mutation) => {
   const toolName = toolNameOf(mutation.toolAST);
   return toolName === null ? [] : [{ statementId: mutation.statementId, toolName }];
  }),
 );

 const queryNodes = result.queryStatements.flatMap((query) => {
  const toolName = toolNameOf(query.toolAST);
  if (toolName === null) return [];
  return [
   {
    statementId: query.statementId,
    toolName,
    args: query.argsAST ? evaluate(query.argsAST, evaluationContext) : {},
    defaults: query.defaultsAST ? evaluate(query.defaultsAST, evaluationContext) : null,
    deps: null,
    complete: query.complete,
   },
  ];
 });
 if (queryNodes.length > 0) {
  queryManager.evaluateQueries(queryNodes);
 }
}

/**
 * Render the evaluated root tree into a Lit template. Unknown components
 * (dropped by the parser; see `RenderedPageApp.errors`) render as nothing.
 */
export function renderTree(node: unknown, evaluationContext?: EvaluationContext): unknown {
 if (node == null) return nothing;
 if (Array.isArray(node)) return node.map((child) => renderTree(child, evaluationContext));
 if (!isElementNode(node)) return node;
 const defined = wikiLibrary.components[node.typeName]?.component;
 if (defined == null || typeof defined !== 'function') return nothing;
 // eslint-disable-next-line @typescript-eslint/no-unsafe-type-assertion -- library values are all WikiRenderer functions by construction
 const renderer = defined as WikiRenderer;
 const renderProps: Record<string, unknown> = {};
 for (const [key, value] of Object.entries(node.props)) {
  renderProps[key] = renderPropValue(value, evaluationContext ?? { getState: () => undefined, resolveRef: () => undefined });
 }
 return renderer(renderProps);
}

/**
 * Remove any lingering `ACTION_VALUE_SENTINEL` from display/form props (while
 * preserving `{ steps: [...] }` action plans intact for action dispatch).
 */
export function stripActionValueSentinel(value: unknown): unknown {
 if (value === ACTION_VALUE_SENTINEL) return undefined;
 if (typeof value === 'string') {
  return value.includes(ACTION_VALUE_SENTINEL)
   ? value.replaceAll(ACTION_VALUE_SENTINEL, '')
   : value;
 }
 if (Array.isArray(value)) {
  return value.map((item) => stripActionValueSentinel(item));
 }
 if (value != null && typeof value === 'object') {
  if ('steps' in value && Array.isArray(Reflect.get(value, 'steps'))) {
   return value;
  }
  const out: Record<string, unknown> = {};
  for (const [key, entry] of Object.entries(value)) {
   out[key] = stripActionValueSentinel(entry);
  }
  return out;
 }
 return value;
}

function renderPropValue(value: unknown, evaluationContext: EvaluationContext): unknown {
 if (value == null) return nothing;
 if (Array.isArray(value)) return value.map((v) => renderPropValue(v, evaluationContext));
 if (isElementNode(value)) return renderTree(value, evaluationContext);
 const resolved = isReactiveAssign(value)
  ? stripReactiveAssign(value, evaluationContext)
  : value;
 const cleaned = stripActionValueSentinel(resolved);
 return cleaned === undefined ? nothing : cleaned;
}

/** Convenience single-tree render for tests and static programs. */
export function renderNode(node: unknown): unknown {
 return renderTree(node);
}

export { isReactiveAssign };
export { PAGE_APP_ACTION_EVENT } from './library.js';
export type { ToolNotFoundError } from '@openuidev/lang-core';
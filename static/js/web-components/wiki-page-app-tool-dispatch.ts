/**
 * Allowlisted RPC dispatch and argument normalization for WikiPageAppHost.
 *
 * Security invariant: EVERY mutating tool (PageAppStateService, Frontmatter,
 * ChecklistService, SurveyService, MapService) unconditionally pins `page` to
 * `hostPage` and ignores any `page` key supplied in program args.
 */
import type { Client } from '@connectrpc/connect';
import { create, fromJson, type JsonObject, type JsonValue } from '@bufbuild/protobuf';
import { TimestampSchema, ValueSchema, type Timestamp } from '@bufbuild/protobuf/wkt';
import {
 type PageAppService,
 type PageAppStateService,
 DeletePageAppStateRequestSchema,
 GetPageAppRequestSchema,
 GetPageAppStateRequestSchema,
 MergePageAppStateRequestSchema,
} from '../gen/api/v1/page_app_pb.js';
import {
 type PageHistoryService,
 ListPageVersionsRequestSchema,
} from '../gen/api/v1/history_pb.js';
import {
 type SearchService,
 ListPagesByFrontmatterRequestSchema,
 SearchContentRequestSchema,
} from '../gen/api/v1/search_pb.js';
import {
 type PageManagementService,
 ReadPageOutlineRequestSchema,
 ReadPageSectionRequestSchema,
} from '../gen/api/v1/page_management_pb.js';
import {
 type Frontmatter as FrontmatterService,
 FrontmatterPatchSchema,
 GetFrontmatterRequestSchema,
 MergeFrontmatterRequestSchema,
 PatchFrontmatterRequestSchema,
 type FrontmatterPatch,
 type PatchFrontmatterRequest,
} from '../gen/api/v1/frontmatter_pb.js';
import {
 type MapService,
 AddMarkerRequestSchema,
 DeleteMarkerRequestSchema,
 GeoPointSchema,
 GetMapRequestSchema,
 ListMapElementsRequestSchema,
 MapMarkerSchema,
 MoveMarkerRequestSchema,
 UpdateMarkerRequestSchema,
 type GeoPoint,
 type MapMarker,
} from '../gen/api/v1/map_pb.js';
import {
 type ChecklistService,
 AddItemRequestSchema,
 DeleteItemRequestSchema,
 GetChecklistsRequestSchema,
 ListItemsRequestSchema,
 ReorderItemRequestSchema,
 ToggleItemRequestSchema,
 UpdateItemRequestSchema,
} from '../gen/api/v1/checklist_pb.js';
import {
 type SurveyService,
 GetSurveyRequestSchema,
 ListSurveyResponsesRequestSchema,
 SubmitSurveyResponseRequestSchema,
} from '../gen/api/v1/survey_pb.js';
import {
 type InventoryManagementService,
 FindItemLocationRequestSchema,
 ListContainerContentsRequestSchema,
} from '../gen/api/v1/inventory_pb.js';
import { qualifyToolName } from '../openui-lang/toolProvider.js';

export interface WikiPageAppToolClients {
 pageAppClient: Client<typeof PageAppService>;
 stateClient: Client<typeof PageAppStateService>;
 historyClient: Client<typeof PageHistoryService>;
 searchClient: Client<typeof SearchService>;
 pageManagementClient: Client<typeof PageManagementService>;
 frontmatterClient: Client<typeof FrontmatterService>;
 mapClient: Client<typeof MapService>;
 checklistClient: Client<typeof ChecklistService>;
 surveyClient: Client<typeof SurveyService>;
 inventoryClient: Client<typeof InventoryManagementService>;
}

const MAX_JSON_DEPTH = 16;

export function isPlainRecord(value: unknown): value is Record<string, unknown> {
 return value != null && typeof value === 'object' && !Array.isArray(value);
}

/** Convert a plain Record to a strict JsonObject recursively. */
export function plainToJsonObject(value: Record<string, unknown>): JsonObject {
 const out = jsonValueToPlain(value, new Set());
 if (out != null && typeof out === 'object' && !Array.isArray(out)) {
  // eslint-disable-next-line @typescript-eslint/no-unsafe-type-assertion -- jsonValueToPlain guarantees an object result for object input
  return out as JsonObject;
 }
 return {};
}

export function jsonValueToPlain(value: unknown, seen: Set<object>): JsonValue {
 if (value === null || typeof value === 'string' || typeof value === 'boolean') return value;
 if (typeof value === 'number') return Number.isFinite(value) ? value : null;
 if (Array.isArray(value)) {
  if (seen.has(value) || seen.size >= MAX_JSON_DEPTH) return null;
  seen.add(value);
  try {
   return value.map((v) => jsonValueToPlain(v, seen));
  } finally {
   seen.delete(value);
  }
 }
 if (typeof value === 'object') {
  if (seen.has(value) || seen.size >= MAX_JSON_DEPTH) return null;
  seen.add(value);
  try {
   const out: JsonObject = {};
   for (const [key, entry] of Object.entries(value)) {
    out[key] = jsonValueToPlain(entry, seen);
   }
   return out;
  } finally {
   seen.delete(value);
  }
 }
 return null;
}

function argPage(args: Record<string, unknown>, fallbackPage: string): string {
 const page = args['page'];
 return typeof page === 'string' && page !== '' ? page : fallbackPage;
}

function argString(args: Record<string, unknown>, camel: string, snake?: string): string {
 const direct = args[camel];
 if (typeof direct === 'string' && direct !== '') return direct;
 if (snake !== undefined) {
  const alt = args[snake];
  if (typeof alt === 'string' && alt !== '') return alt;
 }
 return '';
}

function argOptionalString(args: Record<string, unknown>, camel: string, snake?: string): string | undefined {
 if (Object.hasOwn(args, camel) && typeof args[camel] === 'string') {
  return args[camel];
 }
 if (snake !== undefined && Object.hasOwn(args, snake) && typeof args[snake] === 'string') {
  return args[snake];
 }
 return undefined;
}

function argBoolean(args: Record<string, unknown>, camel: string, snake?: string): boolean {
 const direct = args[camel];
 if (typeof direct === 'boolean') return direct;
 if (snake !== undefined) {
  const alt = args[snake];
  if (typeof alt === 'boolean') return alt;
 }
 return false;
}

function argRaw(args: Record<string, unknown>, camel: string, snake?: string): unknown {
 if (Object.hasOwn(args, camel) && args[camel] !== undefined) {
  return args[camel];
 }
 if (snake !== undefined) {
  return args[snake];
 }
 return undefined;
}

function argOptionalNumber(args: Record<string, unknown>, camel: string, snake?: string): number | undefined {
 const raw = argRaw(args, camel, snake);
 if (raw === undefined) return undefined;
 if (typeof raw !== 'number' || !Number.isFinite(raw)) {
  throw new TypeError(`Argument "${camel}" must be a finite number`);
 }
 return raw;
}

function argOptionalBigInt(args: Record<string, unknown>, camel: string, snake?: string): bigint | undefined {
 const num = argOptionalNumber(args, camel, snake);
 return num !== undefined ? BigInt(Math.trunc(num)) : undefined;
}

function argStringArray(args: Record<string, unknown>, camel: string, snake?: string): string[] {
 const raw = argRaw(args, camel, snake);
 if (!Array.isArray(raw)) return [];
 return raw.filter((item): item is string => typeof item === 'string');
}

function argOptionalTimestamp(args: Record<string, unknown>, camel: string, snake?: string): Timestamp | undefined {
 const raw = argString(args, camel, snake);
 if (raw === '') return undefined;
 return fromJson(TimestampSchema, raw);
}

function toOptionalJsonObject(raw: unknown): JsonObject | undefined {
 return isPlainRecord(raw) ? plainToJsonObject(raw) : undefined;
}

function requireOptionalPlainRecord(raw: Record<string, unknown>, fieldName: string): JsonObject | undefined {
 if (!Object.hasOwn(raw, fieldName) || raw[fieldName] === undefined) {
  return undefined;
 }
 if (!isPlainRecord(raw[fieldName])) {
  throw new Error(`PatchFrontmatter "${fieldName}" must be an object`);
 }
 return plainToJsonObject(raw[fieldName]);
}

const SHORTHAND_PATCH_KEYS = [
 'path',
 'match',
 'value',
 'merge',
 'field',
 'matchAll',
 'match_all',
 'append',
 'remove',
 'increment',
 'min',
 'max',
 'upsert',
];

function hasShorthandPatchFields(args: Record<string, unknown>): boolean {
 return SHORTHAND_PATCH_KEYS.some((key) => Object.hasOwn(args, key) && args[key] !== undefined);
}

function extractPatchFields(raw: Record<string, unknown>) {
 const match = requireOptionalPlainRecord(raw, 'match');
 const merge = requireOptionalPlainRecord(raw, 'merge');
 const hasValue = Object.hasOwn(raw, 'value') && raw['value'] !== undefined;
 const hasAppend = Object.hasOwn(raw, 'append') && raw['append'] !== undefined;
 const increment = argOptionalNumber(raw, 'increment');
 const min = argOptionalNumber(raw, 'min');
 const max = argOptionalNumber(raw, 'max');
 return {
  path: argString(raw, 'path'),
  ...(match !== undefined ? { match } : {}),
  ...(hasValue ? { value: fromJson(ValueSchema, jsonValueToPlain(raw['value'], new Set())) } : {}),
  ...(merge !== undefined ? { merge } : {}),
  field: argString(raw, 'field'),
  matchAll: argBoolean(raw, 'matchAll', 'match_all'),
  ...(hasAppend ? { append: fromJson(ValueSchema, jsonValueToPlain(raw['append'], new Set())) } : {}),
  remove: argBoolean(raw, 'remove'),
  ...(increment !== undefined ? { increment } : {}),
  ...(min !== undefined ? { min } : {}),
  ...(max !== undefined ? { max } : {}),
  upsert: argBoolean(raw, 'upsert'),
 };
}

function buildFrontmatterPatch(raw: Record<string, unknown>): FrontmatterPatch {
 return create(FrontmatterPatchSchema, extractPatchFields(raw));
}

/**
 * Build a PatchFrontmatterRequest ALWAYS pinned to `hostPage` (ignoring any
 * `page` key supplied in program args).
 */
export function buildPatchFrontmatterRequest(
 hostPage: string,
 args: Record<string, unknown>,
): PatchFrontmatterRequest {
 const expectedVersionHash = argString(args, 'expectedVersionHash', 'expected_version_hash');
 const hasPatches = Object.hasOwn(args, 'patches') && args['patches'] !== undefined;
 if (hasPatches) {
  const rawPatches = args['patches'];
  if (!Array.isArray(rawPatches) || rawPatches.length === 0) {
   throw new Error('PatchFrontmatter "patches" must be a non-empty array');
  }
  if (hasShorthandPatchFields(args)) {
   throw new Error('PatchFrontmatter cannot combine "patches" with shorthand patch fields');
  }
  const patches: FrontmatterPatch[] = [];
  for (let i = 0; i < rawPatches.length; i += 1) {
   const item: unknown = rawPatches[i];
   if (!isPlainRecord(item)) {
    throw new Error(`PatchFrontmatter patches[${i}] must be an object`);
   }
   patches.push(buildFrontmatterPatch(item));
  }
  return create(PatchFrontmatterRequestSchema, {
   page: hostPage,
   patches,
   expectedVersionHash,
  });
 }
 return create(PatchFrontmatterRequestSchema, {
  page: hostPage,
  ...extractPatchFields(args),
  expectedVersionHash,
 });
}

const SITE_WIDE_INDEX_TOOLS = new Set<string>([
 'api_v1_SearchService_SearchContent',
 'api_v1_SearchService_ListPagesByFrontmatter',
 'api_v1_InventoryManagementService_FindItemLocation',
]);

/** Returns true for multi-page index queries backed by WatchSiteChanges. */
export function isSiteWideIndexQuery(toolName: string): boolean {
 return SITE_WIDE_INDEX_TOOLS.has(qualifyToolName(toolName));
}

/** Resolve which page a per-page read Query() targets so change events invalidate matching queries. */
export function queryTargetPage(toolName: string, args: Record<string, unknown>, hostPage: string): string {
 const qualified = qualifyToolName(toolName);
 if (qualified === 'api_v1_PageAppStateService_GetPageAppState') {
  return hostPage;
 }
 if (qualified === 'api_v1_InventoryManagementService_ListContainerContents') {
  return argString(args, 'containerIdentifier', 'container_identifier') || hostPage;
 }
 return argPage(args, hostPage);
}

function buildGeoPoint(raw: Record<string, unknown>): GeoPoint {
 const posRecord = isPlainRecord(raw['position']) ? raw['position'] : raw;
 const lat = argOptionalNumber(posRecord, 'lat');
 const lon = argOptionalNumber(posRecord, 'lon');
 if (lat === undefined || lon === undefined) {
  throw new Error('Map position requires numeric "lat" and "lon"');
 }
 return create(GeoPointSchema, { lat, lon });
}

function buildMapMarker(args: Record<string, unknown>): MapMarker {
 const raw = isPlainRecord(args['marker']) ? args['marker'] : args;
 const hasPosition = isPlainRecord(raw['position']) || raw['lat'] !== undefined || raw['lon'] !== undefined;
 return create(MapMarkerSchema, {
  label: argString(raw, 'label'),
  ...(hasPosition ? { position: buildGeoPoint(raw) } : {}),
  popupMarkdown: argString(raw, 'popupMarkdown', 'popup_markdown'),
  color: argString(raw, 'color'),
  tags: argStringArray(raw, 'tags'),
 });
}

async function dispatchFrontmatterTool(
 clients: WikiPageAppToolClients,
 hostPage: string,
 qualifiedToolId: string,
 args: Record<string, unknown>,
 onPageMutated: (page: string) => void,
): Promise<unknown> {
 const page = argPage(args, hostPage);
 if (qualifiedToolId === 'api_v1_Frontmatter_GetFrontmatter') {
  return clients.frontmatterClient.getFrontmatter(create(GetFrontmatterRequestSchema, { page }));
 }
 if (qualifiedToolId === 'api_v1_Frontmatter_MergeFrontmatter') {
  const frontmatter = toOptionalJsonObject(args['frontmatter']);
  if (frontmatter === undefined) {
   throw new Error('MergeFrontmatter requires a "frontmatter" object');
  }
  const resp = await clients.frontmatterClient.mergeFrontmatter(
   create(MergeFrontmatterRequestSchema, { page: hostPage, frontmatter }),
  );
  onPageMutated(hostPage);
  return resp;
 }
 const resp = await clients.frontmatterClient.patchFrontmatter(
  buildPatchFrontmatterRequest(hostPage, args),
 );
 onPageMutated(hostPage);
 return resp;
}

function buildAddChecklistItemRequest(
 hostPage: string,
 listName: string,
 args: Record<string, unknown>,
 expectedUpdatedAt: Timestamp | undefined,
) {
 const description = argOptionalString(args, 'description');
 const due = argOptionalTimestamp(args, 'due');
 const sortOrder = argOptionalBigInt(args, 'sortOrder', 'sort_order');
 return create(AddItemRequestSchema, {
  page: hostPage,
  listName,
  text: argString(args, 'text'),
  tags: argStringArray(args, 'tags'),
  ...(description !== undefined ? { description } : {}),
  ...(due !== undefined ? { due } : {}),
  ...(sortOrder !== undefined ? { sortOrder } : {}),
  ...(expectedUpdatedAt !== undefined ? { expectedUpdatedAt } : {}),
 });
}

function buildUpdateChecklistItemRequest(
 hostPage: string,
 listName: string,
 args: Record<string, unknown>,
 expectedUpdatedAt: Timestamp | undefined,
) {
 const text = argOptionalString(args, 'text');
 const description = argOptionalString(args, 'description');
 const due = argOptionalTimestamp(args, 'due');
 return create(UpdateItemRequestSchema, {
  page: hostPage,
  listName,
  uid: argString(args, 'uid'),
  ...(text !== undefined ? { text } : {}),
  tags: argStringArray(args, 'tags'),
  ...(description !== undefined ? { description } : {}),
  ...(due !== undefined ? { due } : {}),
  ...(expectedUpdatedAt !== undefined ? { expectedUpdatedAt } : {}),
 });
}

async function dispatchChecklistMutation(
 clients: WikiPageAppToolClients,
 hostPage: string,
 qualifiedToolId: string,
 args: Record<string, unknown>,
 onPageMutated: (page: string) => void,
): Promise<unknown> {
 const listName = argString(args, 'listName', 'list_name');
 const expectedUpdatedAt = argOptionalTimestamp(args, 'expectedUpdatedAt', 'expected_updated_at');
 const expectedField = expectedUpdatedAt !== undefined ? { expectedUpdatedAt } : {};
 let resp: unknown;

 switch (qualifiedToolId) {
  case 'api_v1_ChecklistService_AddItem':
   resp = await clients.checklistClient.addItem(buildAddChecklistItemRequest(hostPage, listName, args, expectedUpdatedAt));
   break;
  case 'api_v1_ChecklistService_UpdateItem':
   resp = await clients.checklistClient.updateItem(buildUpdateChecklistItemRequest(hostPage, listName, args, expectedUpdatedAt));
   break;
  case 'api_v1_ChecklistService_ToggleItem':
   resp = await clients.checklistClient.toggleItem(
    create(ToggleItemRequestSchema, { page: hostPage, listName, uid: argString(args, 'uid'), ...expectedField }),
   );
   break;
  case 'api_v1_ChecklistService_DeleteItem':
   resp = await clients.checklistClient.deleteItem(
    create(DeleteItemRequestSchema, { page: hostPage, listName, uid: argString(args, 'uid'), ...expectedField }),
   );
   break;
  default:
   resp = await clients.checklistClient.reorderItem(
    create(ReorderItemRequestSchema, {
     page: hostPage,
     listName,
     uid: argString(args, 'uid'),
     newSortOrder: argOptionalBigInt(args, 'newSortOrder', 'new_sort_order') ?? 0n,
     ...expectedField,
    }),
   );
   break;
 }
 onPageMutated(hostPage);
 return resp;
}

async function dispatchChecklistTool(
 clients: WikiPageAppToolClients,
 hostPage: string,
 qualifiedToolId: string,
 args: Record<string, unknown>,
 onPageMutated: (page: string) => void,
): Promise<unknown> {
 const page = argPage(args, hostPage);
 if (qualifiedToolId === 'api_v1_ChecklistService_ListItems') {
  return clients.checklistClient.listItems(
   create(ListItemsRequestSchema, {
    page,
    listName: argString(args, 'listName', 'list_name'),
    pageSize: Math.trunc(argOptionalNumber(args, 'pageSize', 'page_size') ?? 0),
    pageToken: argString(args, 'pageToken', 'page_token'),
   }),
  );
 }
 if (qualifiedToolId === 'api_v1_ChecklistService_GetChecklists') {
  return clients.checklistClient.getChecklists(create(GetChecklistsRequestSchema, { page }));
 }
 return dispatchChecklistMutation(clients, hostPage, qualifiedToolId, args, onPageMutated);
}

async function dispatchSurveyTool(
 clients: WikiPageAppToolClients,
 hostPage: string,
 qualifiedToolId: string,
 args: Record<string, unknown>,
 onPageMutated: (page: string) => void,
): Promise<unknown> {
 const page = argPage(args, hostPage);
 const name = argString(args, 'name');
 if (qualifiedToolId === 'api_v1_SurveyService_GetSurvey') {
  return clients.surveyClient.getSurvey(create(GetSurveyRequestSchema, { page, name }));
 }
 if (qualifiedToolId === 'api_v1_SurveyService_ListResponses') {
  return clients.surveyClient.listResponses(create(ListSurveyResponsesRequestSchema, { page, name }));
 }
 const values = toOptionalJsonObject(args['values']);
 if (values === undefined) {
  throw new Error('SubmitResponse requires a "values" object');
 }
 const resp = await clients.surveyClient.submitResponse(
  create(SubmitSurveyResponseRequestSchema, {
   page: hostPage,
   name,
   values,
   anonymous: argBoolean(args, 'anonymous'),
  }),
 );
 onPageMutated(hostPage);
 return resp;
}

async function dispatchMapTool(
 clients: WikiPageAppToolClients,
 hostPage: string,
 qualifiedToolId: string,
 args: Record<string, unknown>,
 onPageMutated: (page: string) => void,
): Promise<unknown> {
 const page = argPage(args, hostPage);
 const mapName = argString(args, 'mapName', 'map_name');
 const expectedUpdatedAt = argOptionalTimestamp(args, 'expectedUpdatedAt', 'expected_updated_at');

 switch (qualifiedToolId) {
  case 'api_v1_MapService_ListMapElements':
   return clients.mapClient.listMapElements(create(ListMapElementsRequestSchema, { page, mapName }));
  case 'api_v1_MapService_GetMap':
   return clients.mapClient.getMap(
    create(GetMapRequestSchema, {
     page,
     mapName,
     includeMarkers: argBoolean(args, 'includeMarkers', 'include_markers'),
     includePolygons: argBoolean(args, 'includePolygons', 'include_polygons'),
     includeCircles: argBoolean(args, 'includeCircles', 'include_circles'),
     includeTracks: argBoolean(args, 'includeTracks', 'include_tracks'),
    }),
   );
  case 'api_v1_MapService_AddMarker': {
   const resp = await clients.mapClient.addMarker(
    create(AddMarkerRequestSchema, {
     page: hostPage,
     mapName,
     marker: buildMapMarker(args),
     ...(expectedUpdatedAt !== undefined ? { expectedUpdatedAt } : {}),
    }),
   );
   onPageMutated(hostPage);
   return resp;
  }
  case 'api_v1_MapService_UpdateMarker': {
   const resp = await clients.mapClient.updateMarker(
    create(UpdateMarkerRequestSchema, {
     page: hostPage,
     mapName,
     uid: argString(args, 'uid'),
     marker: buildMapMarker(args),
     ...(expectedUpdatedAt !== undefined ? { expectedUpdatedAt } : {}),
    }),
   );
   onPageMutated(hostPage);
   return resp;
  }
  case 'api_v1_MapService_MoveMarker': {
   const resp = await clients.mapClient.moveMarker(
    create(MoveMarkerRequestSchema, {
     page: hostPage,
     mapName,
     uid: argString(args, 'uid'),
     position: buildGeoPoint(args),
     ...(expectedUpdatedAt !== undefined ? { expectedUpdatedAt } : {}),
    }),
   );
   onPageMutated(hostPage);
   return resp;
  }
  default: {
   const resp = await clients.mapClient.deleteMarker(
    create(DeleteMarkerRequestSchema, {
     page: hostPage,
     mapName,
     uid: argString(args, 'uid'),
     ...(expectedUpdatedAt !== undefined ? { expectedUpdatedAt } : {}),
    }),
   );
   onPageMutated(hostPage);
   return resp;
  }
 }
}

function dispatchSearchAndInventoryTool(
 clients: WikiPageAppToolClients,
 hostPage: string,
 qualifiedToolId: string,
 args: Record<string, unknown>,
): Promise<unknown> {
 switch (qualifiedToolId) {
  case 'api_v1_SearchService_SearchContent':
   return clients.searchClient.searchContent(
    create(SearchContentRequestSchema, {
     query: argString(args, 'query'),
     frontmatterKeyIncludeFilters: argStringArray(args, 'frontmatterKeyIncludeFilters', 'frontmatter_key_include_filters'),
     frontmatterKeyExcludeFilters: argStringArray(args, 'frontmatterKeyExcludeFilters', 'frontmatter_key_exclude_filters'),
     frontmatterKeysToReturnInResults: argStringArray(args, 'frontmatterKeysToReturnInResults', 'frontmatter_keys_to_return_in_results'),
    }),
   );
  case 'api_v1_SearchService_ListPagesByFrontmatter':
   return clients.searchClient.listPagesByFrontmatter(
    create(ListPagesByFrontmatterRequestSchema, {
     matchKey: argString(args, 'matchKey', 'match_key'),
     matchValue: argString(args, 'matchValue', 'match_value'),
     sortByKey: argString(args, 'sortByKey', 'sort_by_key') || 'identifier',
     sortAscending: argBoolean(args, 'sortAscending', 'sort_ascending'),
     maxResults: Math.trunc(argOptionalNumber(args, 'maxResults', 'max_results') ?? 0),
     frontmatterKeysToReturn: argStringArray(args, 'frontmatterKeysToReturn', 'frontmatter_keys_to_return'),
     contentExcerptMaxChars: Math.trunc(argOptionalNumber(args, 'contentExcerptMaxChars', 'content_excerpt_max_chars') ?? 0),
    }),
   );
  case 'api_v1_InventoryManagementService_ListContainerContents':
   return clients.inventoryClient.listContainerContents(
    create(ListContainerContentsRequestSchema, {
     containerIdentifier: argString(args, 'containerIdentifier', 'container_identifier') || hostPage,
     recursive: argBoolean(args, 'recursive'),
     maxDepth: Math.trunc(argOptionalNumber(args, 'maxDepth', 'max_depth') ?? 0),
    }),
   );
  default:
   return clients.inventoryClient.findItemLocation(
    create(FindItemLocationRequestSchema, {
     itemIdentifier: argString(args, 'itemIdentifier', 'item_identifier'),
     includeHierarchy: argBoolean(args, 'includeHierarchy', 'include_hierarchy'),
    }),
   );
 }
}

function dispatchPageAndStateTool(
 clients: WikiPageAppToolClients,
 hostPage: string,
 qualifiedToolId: string,
 args: Record<string, unknown>,
): Promise<unknown> {
 const page = argPage(args, hostPage);
 switch (qualifiedToolId) {
  case 'api_v1_PageAppService_GetPageApp':
   return clients.pageAppClient.getPageApp(create(GetPageAppRequestSchema, { page }));
  case 'api_v1_PageAppStateService_GetPageAppState':
   return clients.stateClient.getPageAppState(create(GetPageAppStateRequestSchema, { page: hostPage }));
  case 'api_v1_PageAppStateService_MergePageAppState':
   return clients.stateClient.mergePageAppState(
    create(MergePageAppStateRequestSchema, {
     page: hostPage,
     state: toOptionalJsonObject(args['state']) ?? {},
     stateExpectedVersionHash: argString(args, 'stateExpectedVersionHash', 'state_expected_version_hash'),
    }),
   );
  case 'api_v1_PageAppStateService_DeletePageAppState':
   return clients.stateClient.deletePageAppState(
    create(DeletePageAppStateRequestSchema, {
     page: hostPage,
     stateExpectedVersionHash: argString(args, 'stateExpectedVersionHash', 'state_expected_version_hash'),
    }),
   );
  case 'api_v1_PageHistoryService_ListPageVersions':
   return clients.historyClient.listPageVersions(create(ListPageVersionsRequestSchema, { page }));
  case 'api_v1_PageManagementService_ReadPageOutline':
   return clients.pageManagementClient.readPageOutline(create(ReadPageOutlineRequestSchema, { page }));
  case 'api_v1_PageManagementService_ReadPageSection': {
   const expectedVersionHash = argOptionalString(args, 'expectedVersionHash', 'expected_version_hash');
   return clients.pageManagementClient.readPageSection(
    create(ReadPageSectionRequestSchema, {
     page,
     byteOffset: argOptionalBigInt(args, 'byteOffset', 'byte_offset') ?? 0n,
     byteLength: argOptionalBigInt(args, 'byteLength', 'byte_length') ?? 0n,
     ...(expectedVersionHash !== undefined ? { expectedVersionHash } : {}),
    }),
   );
  }
  default:
   throw new Error(`no rpc wired for allowlisted tool: ${qualifiedToolId}`);
 }
}

/** Dispatch one allowlisted qualified tool call against the wiki Connect clients. */
export async function dispatchWikiPageAppTool(
 clients: WikiPageAppToolClients,
 hostPage: string,
 qualifiedToolId: string,
 args: Record<string, unknown>,
 onPageMutated: (page: string) => void,
): Promise<unknown> {
 if (qualifiedToolId.startsWith('api_v1_Frontmatter_')) {
  return dispatchFrontmatterTool(clients, hostPage, qualifiedToolId, args, onPageMutated);
 }
 if (qualifiedToolId.startsWith('api_v1_ChecklistService_')) {
  return dispatchChecklistTool(clients, hostPage, qualifiedToolId, args, onPageMutated);
 }
 if (qualifiedToolId.startsWith('api_v1_SurveyService_')) {
  return dispatchSurveyTool(clients, hostPage, qualifiedToolId, args, onPageMutated);
 }
 if (qualifiedToolId.startsWith('api_v1_MapService_')) {
  return dispatchMapTool(clients, hostPage, qualifiedToolId, args, onPageMutated);
 }
 if (
  qualifiedToolId.startsWith('api_v1_SearchService_')
  || qualifiedToolId.startsWith('api_v1_InventoryManagementService_')
 ) {
  return dispatchSearchAndInventoryTool(clients, hostPage, qualifiedToolId, args);
 }
 return dispatchPageAndStateTool(clients, hostPage, qualifiedToolId, args);
}

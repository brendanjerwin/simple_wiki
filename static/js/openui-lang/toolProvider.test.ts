/**
 * Tests for the page app tool allowlist bridge.
 */
import { expect } from '@open-wc/testing';
import { ToolNotFoundError } from '@openuidev/lang-core';
import {
 createToolProvider,
 isToolAllowed,
 qualifyToolName,
 WIKI_TOOL_ALLOWLIST,
} from './toolProvider.js';

describe('WIKI_TOOL_ALLOWLIST', () => {
 it('should pin the allowlist to the qualified state, safe self-page mutations, and read-only ids', () => {
  expect([...WIKI_TOOL_ALLOWLIST]).to.deep.equal([
   // PageAppStateService — all unary methods (host-page-pinned)
   'api_v1_PageAppStateService_GetPageAppState',
   'api_v1_PageAppStateService_MergePageAppState',
   'api_v1_PageAppStateService_DeletePageAppState',
   // Frontmatter — safe self-page-pinned mutations
   'api_v1_Frontmatter_MergeFrontmatter',
   'api_v1_Frontmatter_PatchFrontmatter',
   // ChecklistService — safe self-page-pinned item mutations
   'api_v1_ChecklistService_AddItem',
   'api_v1_ChecklistService_UpdateItem',
   'api_v1_ChecklistService_ToggleItem',
   'api_v1_ChecklistService_DeleteItem',
   'api_v1_ChecklistService_ReorderItem',
   // SurveyService — safe self-page-pinned response submission
   'api_v1_SurveyService_SubmitResponse',
   // MapService — safe self-page-pinned marker mutations
   'api_v1_MapService_AddMarker',
   'api_v1_MapService_UpdateMarker',
   'api_v1_MapService_MoveMarker',
   'api_v1_MapService_DeleteMarker',
   // Read-only page app / page / index reads
   'api_v1_PageAppService_GetPageApp',
   'api_v1_PageHistoryService_ListPageVersions',
   'api_v1_SearchService_SearchContent',
   'api_v1_SearchService_ListPagesByFrontmatter',
   'api_v1_PageManagementService_ReadPageOutline',
   'api_v1_PageManagementService_ReadPageSection',
   'api_v1_Frontmatter_GetFrontmatter',
   'api_v1_MapService_ListMapElements',
   'api_v1_MapService_GetMap',
   'api_v1_ChecklistService_ListItems',
   'api_v1_ChecklistService_GetChecklists',
   'api_v1_SurveyService_GetSurvey',
   'api_v1_SurveyService_ListResponses',
   'api_v1_InventoryManagementService_ListContainerContents',
   'api_v1_InventoryManagementService_FindItemLocation',
  ]);
 });

 it('should not include streaming watch surfaces', () => {
  expect([...WIKI_TOOL_ALLOWLIST]).to.not.include('WatchPageAppState');
  expect([...WIKI_TOOL_ALLOWLIST]).to.not.include('WatchPageApp');
  expect([...WIKI_TOOL_ALLOWLIST]).to.not.include('WatchSiteChanges');
  expect([...WIKI_TOOL_ALLOWLIST]).to.not.include('WatchList');
  expect([...WIKI_TOOL_ALLOWLIST]).to.not.include('WatchArtifact');
 });
});

describe('qualifyToolName', () => {
 it('should map short names to qualified ids', () => {
  expect(qualifyToolName('ReadPageOutline')).to.equal('api_v1_PageManagementService_ReadPageOutline');
  expect(qualifyToolName('ReadPageSection')).to.equal('api_v1_PageManagementService_ReadPageSection');
  expect(qualifyToolName('ListItems')).to.equal('api_v1_ChecklistService_ListItems');
  expect(qualifyToolName('AddItem')).to.equal('api_v1_ChecklistService_AddItem');
  expect(qualifyToolName('ToggleItem')).to.equal('api_v1_ChecklistService_ToggleItem');
  expect(qualifyToolName('SubmitResponse')).to.equal('api_v1_SurveyService_SubmitResponse');
  expect(qualifyToolName('AddMarker')).to.equal('api_v1_MapService_AddMarker');
  expect(qualifyToolName('ListPagesByFrontmatter')).to.equal('api_v1_SearchService_ListPagesByFrontmatter');
  expect(qualifyToolName('ListContainerContents')).to.equal('api_v1_InventoryManagementService_ListContainerContents');
  expect(qualifyToolName('FindItemLocation')).to.equal('api_v1_InventoryManagementService_FindItemLocation');
  expect(qualifyToolName('MergeFrontmatter')).to.equal('api_v1_Frontmatter_MergeFrontmatter');
  expect(qualifyToolName('PatchFrontmatter')).to.equal('api_v1_Frontmatter_PatchFrontmatter');
 });

 it('should leave unknown names unchanged', () => {
  expect(qualifyToolName('Nonexistent')).to.equal('Nonexistent');
  expect(qualifyToolName('')).to.equal('');
 });
});

describe('isToolAllowed', () => {
 it('should allow every allowlisted tool in both forms', () => {
  for (const name of WIKI_TOOL_ALLOWLIST) {
   expect(isToolAllowed(name), name).to.equal(true);
  }
  expect(isToolAllowed('SearchContent')).to.equal(true);
  expect(isToolAllowed('ListPagesByFrontmatter')).to.equal(true);
  expect(isToolAllowed('ReadPageOutline')).to.equal(true);
  expect(isToolAllowed('AddItem')).to.equal(true);
  expect(isToolAllowed('DeleteItem')).to.equal(true);
  expect(isToolAllowed('SubmitResponse')).to.equal(true);
  expect(isToolAllowed('AddMarker')).to.equal(true);
 });

 it('should block destructive, admin, cross-page, and streaming wiki RPCs and unknown names', () => {
  for (const name of [
   'SetPageApp',
   'ClearPageApp',
   'UpdatePageContent',
   'ReplaceFrontmatter',
   'api_v1_Frontmatter_ReplaceFrontmatter',
   'RemoveKeyAtPath',
   'api_v1_Frontmatter_RemoveKeyAtPath',
   'DeleteItems',
   'RenameChecklist',
   'UpsertSurvey',
   'RemoveField',
   'DeleteResponse',
   'DeleteMap',
   'ReplaceMarkers',
   'CreateInventoryItem',
   'MoveInventoryItem',
   'DeletePage',
   'WatchPageApp',
   'WatchPageAppState',
   'WatchSiteChanges',
   'WatchList',
   'WatchArtifact',
   '',
   'Nonexistent',
  ]) {
   expect(isToolAllowed(name), name).to.equal(false);
  }
 });
});

describe('createToolProvider', () => {
 it('should forward allowlisted calls to the RPC bridge as qualified ids', async () => {
  const forwarded: Array<[string, Record<string, unknown>]> = [];
  const provider = createToolProvider(async (qualifiedId, args) => {
   forwarded.push([qualifiedId, args]);
   return { echo: qualifiedId };
  });

  const result = await provider.callTool('ReadPageOutline', { page: 'home' });
  expect(result).to.deep.equal({ echo: 'api_v1_PageManagementService_ReadPageOutline' });
  expect(forwarded).to.deep.equal([['api_v1_PageManagementService_ReadPageOutline', { page: 'home' }]]);
 });

 it('should reject blocked tools with lang-core ToolNotFoundError', async () => {
  const provider = createToolProvider(async (name) => ({ echo: name }));
  let rejected: unknown;
  try {
   await provider.callTool('DeletePage', {});
  } catch (err) {
   rejected = err;
  }
  expect(rejected).to.be.instanceOf(ToolNotFoundError);
  expect((rejected as ToolNotFoundError).toolName).to.equal('DeletePage');
  expect((rejected as ToolNotFoundError).availableTools).to.not.be.empty;
 });

 it('should reject streaming watch tools', async () => {
  const provider = createToolProvider(async (name) => ({ echo: name }));
  let rejected: unknown;
  try {
   await provider.callTool('WatchPageAppState', {});
  } catch (err) {
   rejected = err;
  }
  expect(rejected).to.be.instanceOf(ToolNotFoundError);
 });
});
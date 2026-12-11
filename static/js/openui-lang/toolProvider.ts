/**
 * Allowlist bridge from openui-lang Query()/Mutation()/@Call() calls to the
 * wiki's Connect services. Hard-coded and test-pinned: page app programs may
 * only reach host-page-pinned state + safe frontmatter writes plus a small
 * read-only surface; everything else resolves to tool-not-found. Tool ids are
 * the fully-qualified names the wiki MCP catalog uses.
 */
import { ToolNotFoundError, type ToolProvider } from '@openuidev/lang-core';

/**
 * The complete allowlist: all unary PageAppStateService methods, safe
 * self-page-pinned mutations (Frontmatter Merge/Patch, Checklist item ops,
 * Survey response submission, Map marker ops), and read-only wiki discovery/reads.
 * Streaming watch surfaces and destructive/admin/cross-page mutating RPCs
 * (SetPageApp, ClearPageApp, ReplaceFrontmatter, RemoveKeyAtPath, DeletePage,
 * UpdatePageContent, RenameChecklist, DeleteItems, UpsertSurvey, RemoveField,
 * DeleteResponse, DeleteMap, ReplaceMarkers, CreateInventoryItem,
 * MoveInventoryItem, ...) are not callable from programs.
 */
export const WIKI_TOOL_ALLOWLIST: readonly string[] = [
 // PageAppStateService — all unary methods (host-page-pinned)
 'api_v1_PageAppStateService_GetPageAppState',
 'api_v1_PageAppStateService_MergePageAppState',
 'api_v1_PageAppStateService_DeletePageAppState',
 // Frontmatter — safe self-page-pinned mutations (host-page-pinned, reserved namespaces blocked)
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
] as const;

/** Test seam: the short names programs may also use, mapped to qualified ids. */
const TOOL_ID_BY_SHORT_NAME: Record<string, string> = {
 GetPageAppState: 'api_v1_PageAppStateService_GetPageAppState',
 MergePageAppState: 'api_v1_PageAppStateService_MergePageAppState',
 DeletePageAppState: 'api_v1_PageAppStateService_DeletePageAppState',
 MergeFrontmatter: 'api_v1_Frontmatter_MergeFrontmatter',
 PatchFrontmatter: 'api_v1_Frontmatter_PatchFrontmatter',
 AddItem: 'api_v1_ChecklistService_AddItem',
 UpdateItem: 'api_v1_ChecklistService_UpdateItem',
 ToggleItem: 'api_v1_ChecklistService_ToggleItem',
 DeleteItem: 'api_v1_ChecklistService_DeleteItem',
 ReorderItem: 'api_v1_ChecklistService_ReorderItem',
 SubmitResponse: 'api_v1_SurveyService_SubmitResponse',
 AddMarker: 'api_v1_MapService_AddMarker',
 UpdateMarker: 'api_v1_MapService_UpdateMarker',
 MoveMarker: 'api_v1_MapService_MoveMarker',
 DeleteMarker: 'api_v1_MapService_DeleteMarker',
 GetPageApp: 'api_v1_PageAppService_GetPageApp',
 ListPageVersions: 'api_v1_PageHistoryService_ListPageVersions',
 SearchContent: 'api_v1_SearchService_SearchContent',
 ListPagesByFrontmatter: 'api_v1_SearchService_ListPagesByFrontmatter',
 ReadPageOutline: 'api_v1_PageManagementService_ReadPageOutline',
 ReadPageSection: 'api_v1_PageManagementService_ReadPageSection',
 GetFrontmatter: 'api_v1_Frontmatter_GetFrontmatter',
 ListMapElements: 'api_v1_MapService_ListMapElements',
 GetMap: 'api_v1_MapService_GetMap',
 ListItems: 'api_v1_ChecklistService_ListItems',
 GetChecklists: 'api_v1_ChecklistService_GetChecklists',
 GetSurvey: 'api_v1_SurveyService_GetSurvey',
 ListResponses: 'api_v1_SurveyService_ListResponses',
 ListContainerContents: 'api_v1_InventoryManagementService_ListContainerContents',
 FindItemLocation: 'api_v1_InventoryManagementService_FindItemLocation',
};

/**
 * Resolve a program's tool name to its qualified id. Accepts either form;
 * unknown names come back unchanged so the allowlist check rejects them.
 */
export function qualifyToolName(toolName: string): string {
 return Object.hasOwn(TOOL_ID_BY_SHORT_NAME, toolName)
  ? (TOOL_ID_BY_SHORT_NAME[toolName] ?? toolName)
  : toolName;
}

export type { ToolProvider, ToolNotFoundError };

export function isToolAllowed(toolName: string): boolean {
 return WIKI_TOOL_ALLOWLIST.includes(qualifyToolName(toolName));
}

/**
 * Build a lang-core `ToolProvider` backed by the wiki Connect clients.
 * `callRpc` receives the QUALIFIED tool id and resolves the unary call.
 */
export function createToolProvider(
 callRpc: (qualifiedToolId: string, args: Record<string, unknown>) => Promise<unknown>,
): ToolProvider {
 return {
  async callTool(toolName: string, args: Record<string, unknown>): Promise<unknown> {
   const qualified = qualifyToolName(toolName);
   if (!isToolAllowed(qualified)) {
    throw new ToolNotFoundError(toolName, [...WIKI_TOOL_ALLOWLIST]);
   }
   return callRpc(qualified, args);
  },
 };
}
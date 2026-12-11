/**
 * Unit tests for WikiPageAppHost allowlisted tool dispatch, argument building,
 * strict own-page pinning on mutations, and query watch target classification.
 */
import { expect } from '@open-wc/testing';
import { stub, type SinonStub } from 'sinon';
import {
 buildPatchFrontmatterRequest,
 dispatchWikiPageAppTool,
 isSiteWideIndexQuery,
 queryTargetPage,
 type WikiPageAppToolClients,
} from './wiki-page-app-tool-dispatch.js';

function makeStubClients(): {
 clients: WikiPageAppToolClients;
 stubs: Record<string, SinonStub>;
} {
 const stubs: Record<string, SinonStub> = {
  getPageApp: stub().resolves({}),
  getPageAppState: stub().resolves({}),
  mergePageAppState: stub().resolves({}),
  deletePageAppState: stub().resolves({}),
  listPageVersions: stub().resolves({}),
  searchContent: stub().resolves({}),
  listPagesByFrontmatter: stub().resolves({}),
  readPageOutline: stub().resolves({}),
  readPageSection: stub().resolves({}),
  getFrontmatter: stub().resolves({}),
  mergeFrontmatter: stub().resolves({}),
  patchFrontmatter: stub().resolves({}),
  listMapElements: stub().resolves({}),
  getMap: stub().resolves({}),
  addMarker: stub().resolves({}),
  updateMarker: stub().resolves({}),
  moveMarker: stub().resolves({}),
  deleteMarker: stub().resolves({}),
  listItems: stub().resolves({}),
  getChecklists: stub().resolves({}),
  addItem: stub().resolves({}),
  updateItem: stub().resolves({}),
  toggleItem: stub().resolves({}),
  deleteItem: stub().resolves({}),
  reorderItem: stub().resolves({}),
  getSurvey: stub().resolves({}),
  listResponses: stub().resolves({}),
  submitResponse: stub().resolves({}),
  listContainerContents: stub().resolves({}),
  findItemLocation: stub().resolves({}),
 };
 const clients = {
  pageAppClient: { getPageApp: stubs['getPageApp'] },
  stateClient: {
   getPageAppState: stubs['getPageAppState'],
   mergePageAppState: stubs['mergePageAppState'],
   deletePageAppState: stubs['deletePageAppState'],
  },
  historyClient: { listPageVersions: stubs['listPageVersions'] },
  searchClient: {
   searchContent: stubs['searchContent'],
   listPagesByFrontmatter: stubs['listPagesByFrontmatter'],
  },
  pageManagementClient: {
   readPageOutline: stubs['readPageOutline'],
   readPageSection: stubs['readPageSection'],
  },
  frontmatterClient: {
   getFrontmatter: stubs['getFrontmatter'],
   mergeFrontmatter: stubs['mergeFrontmatter'],
   patchFrontmatter: stubs['patchFrontmatter'],
  },
  mapClient: {
   listMapElements: stubs['listMapElements'],
   getMap: stubs['getMap'],
   addMarker: stubs['addMarker'],
   updateMarker: stubs['updateMarker'],
   moveMarker: stubs['moveMarker'],
   deleteMarker: stubs['deleteMarker'],
  },
  checklistClient: {
   listItems: stubs['listItems'],
   getChecklists: stubs['getChecklists'],
   addItem: stubs['addItem'],
   updateItem: stubs['updateItem'],
   toggleItem: stubs['toggleItem'],
   deleteItem: stubs['deleteItem'],
   reorderItem: stubs['reorderItem'],
  },
  surveyClient: {
   getSurvey: stubs['getSurvey'],
   listResponses: stubs['listResponses'],
   submitResponse: stubs['submitResponse'],
  },
  inventoryClient: {
   listContainerContents: stubs['listContainerContents'],
   findItemLocation: stubs['findItemLocation'],
  },
 } as unknown as WikiPageAppToolClients;
 return { clients, stubs };
}

describe('buildPatchFrontmatterRequest', () => {
 it('should forward append, remove, increment, min, max, upsert, and expectedVersionHash pinned to hostPage', () => {
  const req = buildPatchFrontmatterRequest('pantry_inventory', {
   page: 'attacker_page',
   path: 'pantry.items',
   match: { name: 'Butter' },
   field: 'qty',
   increment: 2,
   min: 0,
   max: 10,
   upsert: true,
   expectedVersionHash: 'sha256:abc',
  });
  expect(req.page).to.equal('pantry_inventory');
  expect(req.path).to.equal('pantry.items');
  expect(req.field).to.equal('qty');
  expect(req.increment).to.equal(2);
  expect(req.min).to.equal(0);
  expect(req.max).to.equal(10);
  expect(req.upsert).to.be.true;
  expect(req.expectedVersionHash).to.equal('sha256:abc');
 });

 it('should forward batch patches with append, remove, and expected_version_hash', () => {
  const req = buildPatchFrontmatterRequest('pantry_inventory', {
   expected_version_hash: 'sha256:batch',
   patches: [
    { path: 'pantry.items', append: { name: 'Milk', qty: 1 } },
    { path: 'pantry.items', match: { name: 'Old' }, remove: true },
   ],
  });
  expect(req.page).to.equal('pantry_inventory');
  expect(req.expectedVersionHash).to.equal('sha256:batch');
  expect(req.patches).to.have.lengthOf(2);
  expect(req.patches[0]?.append).to.exist;
  expect(req.patches[1]?.remove).to.be.true;
 });

 it('should reject combining patches with new shorthand keys like append or increment', () => {
  expect(() => buildPatchFrontmatterRequest('pantry_inventory', {
   increment: 1,
   patches: [{ path: 'a', value: 2 }],
  })).to.throw('cannot combine');
 });

 it('should reject non-numeric increment bounds', () => {
  expect(() => buildPatchFrontmatterRequest('pantry_inventory', {
   path: 'a',
   increment: 'nope',
  })).to.throw('finite number');
 });
});

describe('queryTargetPage and isSiteWideIndexQuery', () => {
 it('should classify SearchContent, ListPagesByFrontmatter, and FindItemLocation as site-wide index queries', () => {
  expect(isSiteWideIndexQuery('SearchContent')).to.be.true;
  expect(isSiteWideIndexQuery('api_v1_SearchService_ListPagesByFrontmatter')).to.be.true;
  expect(isSiteWideIndexQuery('FindItemLocation')).to.be.true;
  expect(isSiteWideIndexQuery('GetFrontmatter')).to.be.false;
  expect(isSiteWideIndexQuery('ListContainerContents')).to.be.false;
 });

 it('should resolve containerIdentifier for ListContainerContents', () => {
  expect(queryTargetPage('ListContainerContents', { containerIdentifier: 'garage_bin' }, 'workshop')).to.equal('garage_bin');
  expect(queryTargetPage('ListContainerContents', { container_identifier: 'shelf_a' }, 'workshop')).to.equal('shelf_a');
  expect(queryTargetPage('ListContainerContents', {}, 'workshop')).to.equal('workshop');
 });
});

describe('dispatchWikiPageAppTool', () => {
 let clients: WikiPageAppToolClients;
 let stubs: Record<string, SinonStub>;
 let mutatedPages: string[];

 beforeEach(() => {
  const built = makeStubClients();
  clients = built.clients;
  stubs = built.stubs;
  mutatedPages = [];
 });

 describe('when executing self-page ChecklistService mutations', () => {
  beforeEach(async () => {
   await dispatchWikiPageAppTool(clients, 'groceries', 'api_v1_ChecklistService_AddItem', {
    page: 'other_page',
    listName: 'weekly',
    text: 'Milk',
    tags: ['dairy'],
    sortOrder: 1000,
   }, (p) => mutatedPages.push(p));
   await dispatchWikiPageAppTool(clients, 'groceries', 'api_v1_ChecklistService_UpdateItem', {
    page: 'other_page',
    listName: 'weekly',
    uid: 'u1',
    text: 'Oat Milk',
   }, (p) => mutatedPages.push(p));
   await dispatchWikiPageAppTool(clients, 'groceries', 'api_v1_ChecklistService_ToggleItem', {
    page: 'other_page',
    listName: 'weekly',
    uid: 'u1',
   }, (p) => mutatedPages.push(p));
   await dispatchWikiPageAppTool(clients, 'groceries', 'api_v1_ChecklistService_ReorderItem', {
    page: 'other_page',
    listName: 'weekly',
    uid: 'u1',
    newSortOrder: 500,
   }, (p) => mutatedPages.push(p));
   await dispatchWikiPageAppTool(clients, 'groceries', 'api_v1_ChecklistService_DeleteItem', {
    page: 'other_page',
    listName: 'weekly',
    uid: 'u1',
   }, (p) => mutatedPages.push(p));
  });

  it('should pin every checklist mutation to hostPage and notify mutation listeners', () => {
   for (const key of ['addItem', 'updateItem', 'toggleItem', 'reorderItem', 'deleteItem']) {
    const req = stubs[key]?.firstCall?.args[0] as { page: string };
    expect(req.page, key).to.equal('groceries');
   }
   expect((stubs['addItem']?.firstCall?.args[0] as { sortOrder?: bigint }).sortOrder).to.equal(1000n);
   expect((stubs['reorderItem']?.firstCall?.args[0] as { newSortOrder: bigint }).newSortOrder).to.equal(500n);
   expect(mutatedPages).to.deep.equal(['groceries', 'groceries', 'groceries', 'groceries', 'groceries']);
  });
 });

 describe('when executing SurveyService and MapService self-page mutations', () => {
  beforeEach(async () => {
   await dispatchWikiPageAppTool(clients, 'trip_plan', 'api_v1_SurveyService_SubmitResponse', {
    page: 'other_page',
    name: 'dinner_poll',
    values: { choice: 'Tacos' },
    anonymous: true,
   }, (p) => mutatedPages.push(p));
   await dispatchWikiPageAppTool(clients, 'trip_plan', 'api_v1_MapService_AddMarker', {
    page: 'other_page',
    mapName: 'route',
    label: 'Camp',
    lat: 41.2,
    lon: -72.1,
    color: 'green',
   }, (p) => mutatedPages.push(p));
   await dispatchWikiPageAppTool(clients, 'trip_plan', 'api_v1_MapService_MoveMarker', {
    page: 'other_page',
    mapName: 'route',
    uid: 'm1',
    lat: 41.3,
    lon: -72.2,
   }, (p) => mutatedPages.push(p));
   await dispatchWikiPageAppTool(clients, 'trip_plan', 'api_v1_MapService_DeleteMarker', {
    page: 'other_page',
    mapName: 'route',
    uid: 'm1',
   }, (p) => mutatedPages.push(p));
  });

  it('should pin Survey and Map mutations to hostPage and build GeoPoint coordinates cleanly', () => {
   const submitReq = stubs['submitResponse']?.firstCall?.args[0] as { page: string; anonymous: boolean; values: Record<string, unknown> };
   expect(submitReq.page).to.equal('trip_plan');
   expect(submitReq.anonymous).to.be.true;
   expect(submitReq.values).to.deep.equal({ choice: 'Tacos' });

   const addReq = stubs['addMarker']?.firstCall?.args[0] as { page: string; marker: { label: string; position: { lat: number; lon: number } } };
   expect(addReq.page).to.equal('trip_plan');
   expect(addReq.marker.label).to.equal('Camp');
   expect(addReq.marker.position.lat).to.equal(41.2);
   expect(addReq.marker.position.lon).to.equal(-72.1);

   const moveReq = stubs['moveMarker']?.firstCall?.args[0] as { page: string; position: { lat: number; lon: number } };
   expect(moveReq.page).to.equal('trip_plan');
   expect(moveReq.position.lat).to.equal(41.3);

   const delReq = stubs['deleteMarker']?.firstCall?.args[0] as { page: string; uid: string };
   expect(delReq.page).to.equal('trip_plan');
   expect(delReq.uid).to.equal('m1');
   expect(mutatedPages).to.have.lengthOf(4);
  });
 });

 describe('when executing expanded discovery reads', () => {
  beforeEach(async () => {
   await dispatchWikiPageAppTool(clients, 'dashboard', 'api_v1_SearchService_SearchContent', {
    query: 'pasta',
    frontmatterKeyIncludeFilters: ['recipe'],
    frontmatterKeysToReturnInResults: ['title', 'recipe.prep_time'],
   }, () => {});
   await dispatchWikiPageAppTool(clients, 'dashboard', 'api_v1_SearchService_ListPagesByFrontmatter', {
    matchKey: 'type',
    matchValue: 'recipe',
    sortByKey: 'rating',
    sortAscending: false,
    maxResults: 20,
    frontmatterKeysToReturn: ['title', 'rating'],
    contentExcerptMaxChars: 120,
   }, () => {});
   await dispatchWikiPageAppTool(clients, 'dashboard', 'api_v1_PageManagementService_ReadPageSection', {
    page: 'notes',
    byteOffset: 100,
    byteLength: 250,
   }, () => {});
   await dispatchWikiPageAppTool(clients, 'dashboard', 'api_v1_InventoryManagementService_ListContainerContents', {
    containerIdentifier: 'shed',
    recursive: true,
    maxDepth: 2,
   }, () => {});
   await dispatchWikiPageAppTool(clients, 'dashboard', 'api_v1_InventoryManagementService_FindItemLocation', {
    itemIdentifier: 'drill',
    includeHierarchy: true,
   }, () => {});
  });

  it('should forward all Search, PageSection, and Inventory read arguments accurately', () => {
   const searchReq = stubs['searchContent']?.firstCall?.args[0] as {
    query: string;
    frontmatterKeyIncludeFilters: string[];
    frontmatterKeysToReturnInResults: string[];
   };
   expect(searchReq.query).to.equal('pasta');
   expect(searchReq.frontmatterKeyIncludeFilters).to.deep.equal(['recipe']);
   expect(searchReq.frontmatterKeysToReturnInResults).to.deep.equal(['title', 'recipe.prep_time']);

   const listReq = stubs['listPagesByFrontmatter']?.firstCall?.args[0] as {
    matchKey: string;
    matchValue: string;
    maxResults: number;
    contentExcerptMaxChars: number;
   };
   expect(listReq.matchKey).to.equal('type');
   expect(listReq.matchValue).to.equal('recipe');
   expect(listReq.maxResults).to.equal(20);
   expect(listReq.contentExcerptMaxChars).to.equal(120);

   const secReq = stubs['readPageSection']?.firstCall?.args[0] as { page: string; byteOffset: bigint; byteLength: bigint };
   expect(secReq.page).to.equal('notes');
   expect(secReq.byteOffset).to.equal(100n);
   expect(secReq.byteLength).to.equal(250n);

   const invReq = stubs['listContainerContents']?.firstCall?.args[0] as { containerIdentifier: string; recursive: boolean; maxDepth: number };
   expect(invReq.containerIdentifier).to.equal('shed');
   expect(invReq.recursive).to.be.true;
   expect(invReq.maxDepth).to.equal(2);

   const locReq = stubs['findItemLocation']?.firstCall?.args[0] as { itemIdentifier: string; includeHierarchy: boolean };
   expect(locReq.itemIdentifier).to.equal('drill');
   expect(locReq.includeHierarchy).to.be.true;
  });
 });
});

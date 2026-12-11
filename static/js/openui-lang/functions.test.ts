/**
 * Unit tests for the wiki OpenUI Lang pure functions module.
 */
import { expect } from '@open-wc/testing';
import {
 concatValues,
 findInArray,
 groupByArray,
 includesValue,
 joinArray,
 lowerString,
 nowIso,
 pluckArray,
 searchArray,
 sliceArray,
 todayIso,
 trimString,
 uniqueArray,
 upperString,
} from './functions.js';

describe('openui-lang pure functions', () => {
 const pantryItems = [
  { name: 'Olive Oil', category: 'Oils', status: 'in_stock', meta: { aisle: 'Baking' } },
  { name: 'Chicken Breast', category: 'Proteins', status: 'in_stock', meta: { aisle: 'Butcher' } },
  { name: 'Eggs', category: 'Proteins', status: 'low', meta: { aisle: 'Dairy' } },
  { name: 'Soy Sauce', category: 'Oils', status: 'out', meta: { aisle: 'International' } },
 ];

 describe('pluckArray', () => {
  it('should extract nested dot-path values and omit missing/null entries', () => {
   expect(pluckArray([...pantryItems, { name: null }, {}], 'meta.aisle')).to.deep.equal([
    'Baking',
    'Butcher',
    'Dairy',
    'International',
   ]);
  });

  it('should return an empty array for non-arrays, empty fields, or prototype keys', () => {
   expect(pluckArray(null, 'name')).to.deep.equal([]);
   expect(pluckArray(pantryItems, '')).to.deep.equal([]);
   expect(pluckArray(pantryItems, 'toString')).to.deep.equal([]);
   expect(pluckArray(pantryItems, '__proto__')).to.deep.equal([]);
  });
 });

 describe('searchArray', () => {
  it('should match substrings case-insensitively across all fields by default', () => {
   const matches = searchArray(pantryItems, '  dairy ');
   expect(matches).to.deep.equal([pantryItems[2]]);
  });

  it('should restrict search to specified dot-path fields when fields is an array', () => {
   expect(searchArray(pantryItems, 'oils', ['name'])).to.deep.equal([]);
   expect(searchArray(pantryItems, 'oils', ['name', 'category'])).to.deep.equal([
    pantryItems[0],
    pantryItems[3],
   ]);
  });

  it('should accept a single field string', () => {
   expect(searchArray(pantryItems, 'chicken', 'name')).to.deep.equal([pantryItems[1]]);
  });

  it('should return a shallow copy when query is empty', () => {
   const res = searchArray(pantryItems, '   ');
   expect(res).to.deep.equal(pantryItems);
   expect(res).to.not.equal(pantryItems);
  });

  it('should search scalar arrays cleanly', () => {
   expect(searchArray(['Olive Oil', 'Eggs', 'Butter'], 'oil')).to.deep.equal(['Olive Oil']);
  });
 });

 describe('uniqueArray', () => {
  it('should deduplicate primitive arrays preserving order', () => {
   expect(uniqueArray(['Oils', 'Proteins', 'Proteins', 'Oils', 'Dairy'])).to.deep.equal([
    'Oils',
    'Proteins',
    'Dairy',
   ]);
  });

  it('should deduplicate plucked field values when field is supplied', () => {
   expect(uniqueArray(pantryItems, 'category')).to.deep.equal(['Oils', 'Proteins']);
  });
 });

 describe('groupByArray', () => {
  it('should group items into { key, items, count } buckets in first-seen order', () => {
   expect(groupByArray(pantryItems, 'category')).to.deep.equal([
    { key: 'Oils', items: [pantryItems[0], pantryItems[3]], count: 2 },
    { key: 'Proteins', items: [pantryItems[1], pantryItems[2]], count: 2 },
   ]);
  });
 });

 describe('findInArray', () => {
  it('should return the first matching object or null', () => {
   expect(findInArray(pantryItems, 'name', 'Eggs')).to.deep.equal(pantryItems[2]);
   expect(findInArray(pantryItems, 'meta.aisle', 'Butcher')).to.deep.equal(pantryItems[1]);
   expect(findInArray(pantryItems, 'name', 'Missing')).to.be.null;
  });
 });

 describe('sliceArray', () => {
  it('should slice arrays with start and optional end', () => {
   expect(sliceArray([1, 2, 3, 4], 1, 3)).to.deep.equal([2, 3]);
   expect(sliceArray([1, 2, 3, 4], 2)).to.deep.equal([3, 4]);
   expect(sliceArray('not-array', 0, 2)).to.deep.equal([]);
  });
 });

 describe('joinArray', () => {
  it('should join non-null values with default or custom separator', () => {
   expect(joinArray(['Milk', null, 'Eggs', undefined, 'Bread'])).to.equal('Milk, Eggs, Bread');
   expect(joinArray(['a', 'b', 'c'], ' | ')).to.equal('a | b | c');
  });
 });

 describe('concatValues', () => {
  it('should concatenate arrays when either argument is an array', () => {
   expect(concatValues(['All'], ['Oils', 'Proteins'])).to.deep.equal(['All', 'Oils', 'Proteins']);
   expect(concatValues(['a'], 'b')).to.deep.equal(['a', 'b']);
  });

  it('should concatenate scalars as strings when neither argument is an array', () => {
   expect(concatValues('Count: ', 3)).to.equal('Count: 3');
  });
 });

 describe('includesValue', () => {
  it('should check membership in arrays and substrings in strings, rejecting null/undefined needles on strings', () => {
   expect(includesValue(['urgent', 'dairy'], 'dairy')).to.be.true;
   expect(includesValue(['urgent', 'dairy'], 'frozen')).to.be.false;
   expect(includesValue('Olive Oil', 'Oil')).to.be.true;
   expect(includesValue('Olive Oil', null)).to.be.false;
   expect(includesValue('Olive Oil', undefined)).to.be.false;
   expect(includesValue(42, 42)).to.be.false;
  });
 });

 describe('date and string helpers', () => {
  it('should format local YYYY-MM-DD via todayIso and ISO-8601 via nowIso', () => {
   const fixed = new Date(2026, 2, 5, 14, 30, 0);
   expect(todayIso(fixed)).to.equal('2026-03-05');
   expect(nowIso(new Date('2026-03-05T14:30:00.000Z'))).to.equal('2026-03-05T14:30:00.000Z');
  });

  it('should transform strings safely via lowerString, upperString, and trimString', () => {
   expect(lowerString('Olive OIL')).to.equal('olive oil');
   expect(upperString('Olive oil')).to.equal('OLIVE OIL');
   expect(trimString('  hello \n ')).to.equal('hello');
   expect(lowerString(null)).to.equal('');
  });
 });
});

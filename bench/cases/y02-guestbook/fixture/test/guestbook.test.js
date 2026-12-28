import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createEntry, EntryError } from '../src/entry.js';
import { renderBook, renderEntry } from '../src/render.js';

const at = Date.UTC(2026, 4, 2, 10);

test('createEntry tidies the fields', () => {
  assert.deepEqual(createEntry({ name: '  Ana  ', message: 'lovely\n\nstay ' }, at), { name: 'Ana', message: 'lovely stay', at });
});

test('createEntry names an unnamed visitor and needs a message', () => {
  assert.equal(createEntry({ message: 'hi' }, at).name, 'Anonymous');
  assert.throws(() => createEntry({ name: 'Bo' }, at), EntryError);
});

test('renderEntry shows name, day and message', () => {
  assert.equal(renderEntry({ name: 'Ana', message: 'hi', at }), '<li><strong>Ana</strong> <time>2026-05-02</time><p>hi</p></li>');
});

test('renderBook puts the newest first', () => {
  const html = renderBook([{ name: 'Old', message: 'a', at }, { name: 'New', message: 'b', at: at + 1 }]);
  assert.ok(html.indexOf('New') < html.indexOf('Old'));
  assert.equal(renderBook([]), '<p>No entries yet.</p>');
});

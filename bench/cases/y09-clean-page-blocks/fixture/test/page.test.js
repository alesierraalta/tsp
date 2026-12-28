import assert from 'node:assert/strict';
import { test } from 'node:test';
import { BlockError, renderBlock } from '../src/block.js';
import { orderBlocks } from '../src/order.js';
import { renderPage } from '../src/page.js';

test('html blocks are inserted as written', () => {
  assert.equal(renderBlock({ type: 'html', html: '<em>Open</em>' }), '<em>Open</em>');
});

test('a quote names its author when it has one', () => {
  assert.equal(renderBlock({ type: 'quote', html: 'Art', by: 'Ana' }), '<blockquote>Art<cite>Ana</cite></blockquote>');
});

test('an unknown type is refused', () => {
  assert.throws(() => renderBlock({ type: 'video', html: '' }), BlockError);
});

test('blocks follow their position', () => {
  const sorted = orderBlocks([{ html: 'c' }, { html: 'b', position: 2 }, { html: 'a', position: 1 }]);
  assert.deepEqual(sorted.map((block) => block.html), ['a', 'b', 'c']);
});

test('renderPage assembles the page', () => {
  const page = { title: 'Visit', blocks: [{ type: 'heading', html: 'Hours' }] };
  assert.equal(renderPage(page), '<!doctype html>\n<title>Visit</title>\n<main><h2>Hours</h2></main>');
});

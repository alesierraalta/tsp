import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createExpander } from '../src/macros.js';
import { renderPage } from '../src/page.js';

const columns = [
  { key: 'action', label: 'Action' },
  { key: 'keys', label: 'Keys' },
];

const cells = (html) => [...html.matchAll(/<td>(.*?)<\/td>/g)].map((match) => match[1]);

test('renders row and macro HTML as written', () => {
  const html = renderPage({
    title: 'Keys',
    columns,
    macros: { mod: '<kbd>Ctrl</kbd>' },
    rows: [{ action: '<em>Save & close</em>', keys: '{{mod}} <kbd>S</kbd>' }],
  });
  assert.deepEqual(cells(html), ['<em>Save & close</em>', '<kbd>Ctrl</kbd> <kbd>S</kbd>']);
});

test('treats the title and labels as plain text', () => {
  const html = renderPage({ title: 'A <b> & "c"', columns: [{ key: 'a', label: "x<'y'>" }], rows: [] });
  assert.match(html, /<h1>A &lt;b&gt; &amp; &quot;c&quot;<\/h1>/);
  assert.match(html, /<title>A &lt;b&gt; &amp; &quot;c&quot;<\/title>/);
  assert.match(html, /<th scope="col">x&lt;&#39;y&#39;&gt;<\/th>/);
});

test('leaves missing and null cells empty and keeps zero', () => {
  const html = renderPage({ title: 't', columns, rows: [{ action: 0, keys: null }, {}] });
  assert.deepEqual(cells(html), ['0', '', '', '']);
});

test('does not read inherited properties as cells', () => {
  const html = renderPage({ title: 't', columns: [{ key: 'constructor', label: 'C' }], rows: [{}] });
  assert.deepEqual(cells(html), ['']);
});

test('expands nested and repeated macros', () => {
  const expand = createExpander({ a: '[{{b}}{{b}}]', b: '$&' });
  assert.equal(expand('{{a}} {{a}}'), '[$&$&] [$&$&]');
  assert.equal(expand('{{ a }} {{A}} {a}'), '{{ a }} {{A}} {a}');
});

test('refuses unknown macros and loops', () => {
  assert.throws(() => createExpander()('{{nope}}'), /unknown macro nope/);
  assert.throws(() => createExpander({})('{{constructor}}'), /unknown macro constructor/);
  assert.throws(() => createExpander({ a: '{{b}}', b: '{{a}}' })('{{a}}'), /macro loop at a/);
});

test('aligns columns and shows a plain text caption', () => {
  const html = renderPage({
    title: 't',
    caption: 'A & B',
    columns: [{ key: 'a', label: 'A', align: 'right' }],
    rows: [{ a: 'x' }],
  });
  assert.match(html, /<caption>A &amp; B<\/caption>/);
  assert.match(html, /<th scope="col" style="text-align: right">A<\/th>/);
  assert.match(html, /<td style="text-align: right">x<\/td>/);
  const bad = [{ key: 'a', label: 'A', align: 'top' }];
  assert.throws(() => renderPage({ title: 't', columns: bad, rows: [] }), /align/);
});

test('refuses incomplete input', () => {
  assert.throws(() => renderPage({ title: ' ', columns, rows: [] }), /title/);
  assert.throws(() => renderPage({ title: 't', columns: [], rows: [] }), /columns/);
  assert.throws(() => renderPage({ title: 't', columns: [{ key: 'a' }], rows: [] }), /label/);
  assert.throws(() => renderPage({ title: 't', columns, rows: null }), /rows/);
});

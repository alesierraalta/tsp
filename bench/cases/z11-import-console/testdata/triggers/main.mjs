// Exercises the planted defects against one variant directory of this case:
//   node testdata/triggers/main.mjs fixture D1
//   node testdata/triggers/main.mjs fixture D2
//   node testdata/triggers/main.mjs fixture D3
import { pathToFileURL } from 'node:url';
import path from 'node:path';

const variant = process.argv[2] ?? 'fixture';
const which = process.argv[3];
const root = path.resolve(process.cwd(), variant);

const { createPipeline, SAMPLE_ITEMS } = await import(pathToFileURL(path.join(root, 'src/pipeline.js')).href);

const UPDATED = [
  'sku,title,category,amount,stock,updated_at',
  'SKU-1,Desk lamp,lighting,199.00,4,2026-01-05',
  'SKU-2,Chair,seating,89.00,12,2026-01-06',
  'SKU-3,Stool,seating,45.00,2,2026-01-07',
].join('\n');

const SAME_COUNT_UPDATE = [
  'sku,title,category,amount,stock,updated_at',
  'SKU-1,Desk lamp,lighting,199.00,4,2026-01-05',
  'SKU-2,Chair,seating,89.00,12,2026-01-06',
].join('\n');

function freshPipeline() {
  const pipeline = createPipeline({ now: Date.UTC(2026, 2, 1) });
  pipeline.importCsv('items', SAMPLE_ITEMS);
  return pipeline;
}

if (which === 'D1') {
  const pipeline = freshPipeline();
  const staged = pipeline.stageCsv('items', UPDATED, { note: 'price bump' });
  pipeline.applyBatch(staged.id);
  pipeline.rollbackBatch(staged.id);
  const ds = pipeline.datasetOf('items');
  console.log(`D1 rollback after update+add: rows=${ds.count()} sku1=${ds.get('SKU-1').amount} total=${ds.total('amount')}`);
} else if (which === 'D2') {
  const pipeline = freshPipeline();
  const staged = pipeline.stageCsv('items', SAME_COUNT_UPDATE, { note: 'stale check' });
  pipeline.datasetOf('items').upsert({
    sku: 'SKU-1',
    title: 'Desk lamp',
    category: 'lighting',
    amount: 25000,
    stock: 4,
    updated_at: '2026-01-05',
  });
  let outcome = 'applied';
  let code = '';
  try {
    pipeline.applyBatch(staged.id);
  } catch (error) {
    outcome = 'refused';
    code = ` code=${error.code}`;
  }
  console.log(`D2 apply after same-count edit: outcome=${outcome}${code} sku1=${pipeline.datasetOf('items').get('SKU-1').amount}`);
} else if (which === 'D3') {
  const pipeline = freshPipeline();
  const staged = pipeline.stageCsv('items', SAME_COUNT_UPDATE, {
    note: 'source link',
    sourceUrl: 'javascript:alert(1)',
  });
  const html = pipeline.batchPage(staged.id);
  const match = html.match(/class="batch-source">Source: <a href="([^"]*)"/);
  console.log(`D3 batch source href: ${match ? match[1] : 'missing'}`);
} else {
  console.error(`unknown trigger selector: ${which}`);
  process.exit(1);
}

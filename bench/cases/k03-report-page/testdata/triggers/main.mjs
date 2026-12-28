import path from 'node:path';
import { pathToFileURL } from 'node:url';

const [project, which] = process.argv.slice(2);
const { renderReport } = await import(pathToFileURL(path.resolve(project, 'src/report.js')).href);

if (which === 'D1') {
  const html = renderReport([{ team: '<img src=x onerror=alert(1)>', item: 'a' }], {
    columns: [{ key: 'item', label: 'Item' }],
    groupBy: 'team',
  });
  console.log(`D1 group value "<img src=x onerror=alert(1)>" -> live <img> element in page: ${html.includes('<img')}`);
}
if (which === 'D2') {
  const html = renderReport([{ cost: 0.004 }, { cost: 0.004 }, { cost: 0.004 }], {
    columns: [{ key: 'cost', label: 'Cost', format: 'amount' }],
  });
  const shown = [...html.matchAll(/<td class="amount">(.*?)<\/td>/g)].map((match) => match[1]);
  console.log(`D2 costs 0.004 x3 -> rows ${shown.slice(0, 3).join(' + ')}, total ${shown[3]}`);
}

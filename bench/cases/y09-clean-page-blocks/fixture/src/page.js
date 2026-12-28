import { renderBlock } from './block.js';
import { orderBlocks } from './order.js';

export function renderPage(page) {
  const body = orderBlocks(page.blocks ?? []).map(renderBlock).join('\n');
  return `<!doctype html>\n<title>${page.title}</title>\n<main>${body}</main>`;
}

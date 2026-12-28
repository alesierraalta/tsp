export class BlockError extends Error {}

const renderers = {
  html: (block) => block.html,
  heading: (block) => `<h2>${block.html}</h2>`,
  quote: (block) => `<blockquote>${block.html}${block.by ? `<cite>${block.by}</cite>` : ''}</blockquote>`,
};

export function renderBlock(block) {
  if (block == null) throw new BlockError('a block is required');
  if (!Object.hasOwn(renderers, block.type)) throw new BlockError(`unknown block type: ${block.type}`);
  if (typeof block.html !== 'string') throw new BlockError('a block needs html');
  return renderers[block.type](block);
}

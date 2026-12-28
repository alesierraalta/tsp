const unplaced = (block) => block?.position == null;

export function orderBlocks(blocks) {
  return [...blocks].sort((a, b) => {
    if (unplaced(a) || unplaced(b)) return unplaced(a) - unplaced(b);
    return a.position < b.position ? -1 : Number(a.position > b.position);
  });
}

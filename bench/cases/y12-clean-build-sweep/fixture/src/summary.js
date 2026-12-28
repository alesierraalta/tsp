export function summary(names, dryRun) {
  const noun = names.length === 1 ? 'file' : 'files';
  return `${dryRun ? 'would remove' : 'removed'} ${names.length} ${noun}`;
}

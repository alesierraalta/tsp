const ID = /^[a-z0-9][a-z0-9-]*$/;

function isObject(value) {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

export function parseManifest(text) {
  let data;
  try {
    data = JSON.parse(text);
  } catch {
    throw new Error('manifest is not valid JSON');
  }
  if (!isObject(data)) throw new Error('manifest must be an object');
  const { id, extends: parent = null, tokens = {}, files = [] } = data;
  if (typeof id !== 'string' || !ID.test(id)) throw new Error('invalid theme id');
  if (parent !== null && (typeof parent !== 'string' || !ID.test(parent))) {
    throw new Error('invalid parent id');
  }
  if (!isObject(tokens)) throw new Error('tokens must be an object');
  for (const [name, value] of Object.entries(tokens)) {
    if (typeof value !== 'string' && typeof value !== 'number') {
      throw new Error(`token ${name} must be a string or a number`);
    }
  }
  if (!Array.isArray(files)) throw new Error('files must be a list');
  for (const file of files) {
    if (!isObject(file) || typeof file.path !== 'string' || file.path === '') {
      throw new Error('every file needs a path');
    }
    if (typeof file.content !== 'string') throw new Error(`file ${file.path} has no content`);
  }
  return { id, extends: parent, tokens, files };
}

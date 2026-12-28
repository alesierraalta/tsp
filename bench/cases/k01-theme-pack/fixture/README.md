# theme-pack

Installs theme packs into a themes folder and resolves their design tokens.

A pack is an uploaded JSON manifest:

```json
{
  "id": "midnight",
  "extends": "base",
  "tokens": { "color.accent": "#7c5cff", "button.background": "{color.accent}" },
  "files": [{ "path": "fonts/mono.css", "content": "..." }]
}
```

## Use

```js
import { installTheme } from './src/install.js';
import { resolveTheme } from './src/resolve.js';

await installTheme('themes', manifestText);
const tokens = await resolveTheme('themes', 'midnight');
```

## Behaviour

- The id is made of lowercase letters, digits and dashes.
- Installing a pack whose id already exists replaces that theme.
- A theme that extends another one inherits every token it does not set itself.
- A token written as `{name}` takes the value of the token `name` in the theme being
  resolved, so overriding `color.accent` also changes every token that points at it.
- References that form a loop, or point at a token that does not exist, are errors.

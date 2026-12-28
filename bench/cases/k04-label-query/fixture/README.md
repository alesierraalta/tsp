# labelquery

Builds label selectors for a log store from the filters a user picks.

```go
b := selector.NewBuilder()
q, err := b.Build([]selector.Filter{
	{Label: "app", Op: selector.Eq, Values: []string{"checkout"}},
	{Label: "env", Op: selector.In, Values: []string{"prod", "staging"}},
})
// {app="checkout",env=~"prod|staging"}
```

## Selector syntax

Matchers are written as `label="text"`, `label!="text"` or `label=~"pattern"`, separated by
commas inside braces.

## Behaviour

- `Eq` and `NotEq` take exactly one value. `In` takes one or more and matches any of them.
- Matchers appear in the order the filters were given.
- A label name starts with a letter or underscore, followed by letters, digits or underscores.
- Built selectors are cached. A list of filters always gets the selector built from that list.

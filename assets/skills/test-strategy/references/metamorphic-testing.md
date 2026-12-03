# Metamorphic relations: how it runs

Use this when the `Technique decisions` table applies `metamorphic` to a promise: no oracle gives the correct output
for an arbitrary input (a ranking, a report, an aggregation, model output), but the contract states a relation that
must hold between two related inputs. When a direct oracle exists, test the output directly and record `metamorphic`
as `not-applicable` with that reason.

## 1. Take each relation from the contract

A relation is written in the plan's `## Metamorphic relations` table, one row per relation, with its
`Source in the contract` cell: the README line, the spec section, the issue comment that states it. Typical shapes:

| Shape | Example the contract might state |
|---|---|
| narrowing | adding a filter never returns an item the search without it would not |
| permutation | reordering the input does not change the total |
| inverse | decoding what was encoded returns the input |
| scaling | doubling every quantity doubles the cost |

A relation that only describes today's behaviour is a guessed rule, not a relation: if no line of the contract states it
and no reader of the contract would accept it, do not use it.

## 2. Generate pairs and check the relation

For each relation, generate source inputs, derive the follow-up input the relation is about, run both, and check the
relation. Use the project's property tooling when it has one (fast-check, Hypothesis, rapid); a project with none copies
`assets/metamorphic-driver.mjs` (dependency-free, Node) next to the probe:

```js
checkRelation({
  relation: 'adding a filter never returns an item the unfiltered search would not',
  generate: (rand) => ({ items: randomItems(rand), query: pick(rand, words), filters: {} }),
  follow: (source, rand) => ({ ...source, filters: { inStock: true } }),
  run: (input) => search(input.items, input.query, input.filters),
  holds: (wide, narrow) => narrow.every((id) => wide.includes(id)),
  smaller: function* (input) { /* the same input with one item removed, for each item */ },
});
```

Inputs are drawn from a fixed **seed**, so a break reproduces. Record the relation, the seed, the number of pairs and
the result in the table.

## 3. Pin the break

A broken relation answers the pair that broke it, **shrunk** to the smallest source the `smaller` generator could reach
while the relation still fails. Pin that pair as an ordinary test: both calls with literal inputs, and the relation
asserted between their outputs. The test names the relation, so a reader sees which promise it guards. A relation that
held over every pair adds no test; the table row records it held.

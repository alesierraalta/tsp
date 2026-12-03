# Model-based stateful testing: how it runs

Use this when the `Technique decisions` table applies `model-based` to a promise: state changes over a sequence of
operations, and the state a caller can see after each operation follows from the written rules. Hand-picked examples
miss a defect that only a particular sequence reaches (the third retry, an undo after a removal that emptied a line, a
reopen after a partial release); generated sequences reach it, and shrinking turns it into an example a person reads.

## 1. Write the model from the contract

The model is a small object that holds what the contract says the state is, and one function per operation that
says what the call answers and how the state moves. It is **written from the contract**: the README, the issue, the
spec the plan quotes. Never from the code under test and never from its current output; a model that copies the
code proves the copy. Prefer the simplest model the rules allow: an undo contract is a stack of previous states, not a
reimplementation of the undo log.

When the contract does not say what one operation answers in some state, that promise is an `open-question` in the
plan, not a model branch: leave the operation out of the generated set until the operator answers.

## 2. Drive the real code with generated sequences

Use the project's own stateful tooling when it already has one: fast-check `fc.commands` / `fc.modelRun`
(JavaScript), Hypothesis `RuleBasedStateMachine` (Python), `pgregory.net/rapid` state machines (Go). Do not add a
dependency only for this; a project with none copies `assets/model-driver.mjs` (dependency-free, Node) next to the
probe, or writes the same loop by hand in its language:

1. Draw each operation and its arguments from a small domain (a few keys, quantities 0..3) with a fixed **seed**, so
   a failure reproduces.
2. Apply every step to the model and to the real object, and compare both the answer and the observable state after
   **every** step, not only at the end.
3. Keep preconditions the contract states as `pre(model, args)`: a call the contract forbids is never generated.

Report the seed, the number of sequences and their length in the Execution log, so "found nothing" has a size.

## 3. Shrink, then pin an ordinary example test

A failing sequence is **shrunk** before anyone reads it: drop steps and simplify arguments while it still fails, until
no step can go. The driver does this; with a library, use its shrinker. Then pin the shrunk sequence as an
**ordinary example test**, with literal calls in order and the contract's expected value asserted, so it runs in the
suite without the generator, names the defect in its title, and goes red on the code and green on the fix. Record it
as a finding with that test, like any other.

```js
test('undoing the removal of a whole line restores every unit', () => {
  const cart = createCart();
  add(cart, 'a', 2);
  remove(cart, 'a', 2);
  undo(cart);
  assert.equal(quantity(cart, 'a'), 2);
});
```

## 4. A run that finds nothing leaves no test

Generated exploration is a probe, not a suite addition. When every sequence agrees with the model, the run records
the exploration (seed, runs, length, operations covered) as evidence, adds no finding, and **leaves no test**: no
property test to babysit and no example pinning a behaviour nobody found broken. A correct implementation of the same
shape is the control that proves this.

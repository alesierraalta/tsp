// A dependency-free model-based driver. Generated sequences of operations run against the real code and against a
// model written from the contract; the two are compared after every step, and a failing sequence is shrunk to the
// shortest one that still fails. Prefer the project's own stateful tooling when it has one (fast-check commands,
// Hypothesis RuleBasedStateMachine, Go rapid); copy this file next to the test that uses it when it has none.
//
// explore({ init, ops, observe, runs, length, seed }) answers null when every sequence agreed, or
// { seed, steps, failure, text } for the shortest failing sequence found:
//   init()               -> { model, real }, both fresh
//   ops[i].name          -> the operation's name, used only to print the sequence
//   ops[i].args(rand)    -> the arguments of one call; rand() is a seeded number in [0, 1)
//   ops[i].pre(model, a) -> optional: false when the contract forbids the call in this state
//   ops[i].model(m, a)   -> what the contract says the call answers, applied to the model
//   ops[i].real(r, a)    -> what the code answers, applied to the real object
//   observe.model / observe.real -> the state a caller can see, compared after every step

export function explore({ init, ops, observe, runs = 200, length = 10, seed = 1 }) {
  const drawn = new Set();
  for (let run = 0; run < runs; run++) {
    const steps = generate(init, ops, random(seed + run), length);
    for (const step of steps) for (const a of step.args) if (typeof a === 'string') drawn.add(a);
    if (replay(init, ops, observe, steps)) {
      const shortest = shrink(init, ops, observe, steps, [...drawn].sort());
      return { seed: seed + run, steps: shortest, failure: replay(init, ops, observe, shortest), text: shortest.map(describe) };
    }
  }
  return null;
}

// random is mulberry32: small, seeded, and the same on every runtime, so a failure reproduces from its seed.
function random(seed) {
  let a = seed >>> 0;
  return () => {
    a = (a + 0x6d2b79f5) >>> 0;
    let t = a;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

// generate draws a sequence the contract allows, keeping a model so every precondition is judged in its own state.
function generate(init, ops, rand, length) {
  const { model } = init();
  const steps = [];
  for (let tries = 0; steps.length < length && tries < length * 10; tries++) {
    const op = ops[Math.floor(rand() * ops.length)];
    const args = op.args(rand);
    if (op.pre && !op.pre(model, args)) continue;
    op.model(model, args);
    steps.push({ op: op.name, args });
  }
  return steps;
}

// replay runs a sequence on fresh objects and answers the first step where code and model disagree, or null. A
// sequence a shrink made illegal (a precondition no longer holds) answers null: it says nothing about the code.
function replay(init, ops, observe, steps) {
  const { model, real } = init();
  for (let i = 0; i < steps.length; i++) {
    const op = ops.find((o) => o.name === steps[i].op);
    const args = steps[i].args;
    if (op.pre && !op.pre(model, args)) return null;
    const expected = { answer: op.model(model, args), state: observe.model(model) };
    const actual = { answer: op.real(real, args), state: observe.real(real) };
    if (JSON.stringify(expected) !== JSON.stringify(actual)) return { step: i, expected, actual };
  }
  return null;
}

// shrink removes steps and simplifies arguments for as long as the sequence keeps failing, so what is pinned is the
// fewest operations with the smallest values that still show the defect.
function shrink(init, ops, observe, steps, strings) {
  const fails = (candidate) => replay(init, ops, observe, candidate) !== null;
  let best = steps;
  for (let changed = true; changed; ) {
    changed = false;
    for (let i = 0; i < best.length; i++) {
      const candidate = best.filter((_, j) => j !== i);
      if (fails(candidate)) {
        best = candidate;
        changed = true;
        i--;
      }
    }
    for (const candidate of simpler(best, strings)) {
      if (fails(candidate)) {
        best = candidate;
        changed = true;
        break;
      }
    }
  }
  return best;
}

// simpler proposes argument simplifications: a number toward 0, a string toward the smallest string any generated
// sequence drew. Every occurrence of a value moves together first, because a value usually links steps (the quantity
// added is the quantity removed); then each occurrence alone. A shrunk sequence then reads as written by hand.
function* simpler(steps, strings) {
  const values = [...new Set(steps.flatMap((s) => s.args.filter((a) => typeof a === 'number' || typeof a === 'string')))];
  const smaller = (value) =>
    typeof value === 'number'
      ? [...new Set([0, 1, 2, Math.trunc(value / 2), value - 1])].filter((v) => v >= 0 && v < value).sort((a, b) => a - b)
      : strings.filter((s) => s < value);
  for (const value of values) {
    for (const v of smaller(value)) {
      yield steps.map((s) => ({ ...s, args: s.args.map((a) => (a === value ? v : a)) }));
    }
  }
  for (let i = 0; i < steps.length; i++) {
    for (let k = 0; k < steps[i].args.length; k++) {
      for (const v of smaller(steps[i].args[k])) {
        yield steps.map((s, j) => (j === i ? { ...s, args: s.args.map((a, m) => (m === k ? v : a)) } : s));
      }
    }
  }
}

function describe(step) {
  return `${step.op}(${step.args.map((a) => JSON.stringify(a)).join(', ')})`;
}

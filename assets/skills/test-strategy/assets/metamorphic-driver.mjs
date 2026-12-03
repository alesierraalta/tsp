// A dependency-free metamorphic driver, for code with no known correct answer for one input but a relation that must
// hold between two: a stricter filter never returns more, reordering the input does not change a total, encoding then
// decoding returns the input. The relation comes from the written contract, never from what the code does today.
// Copy this file next to the test that uses it; projects with property tooling (fast-check, Hypothesis, rapid) can
// write the same loop there.
//
// checkRelation({ relation, generate, follow, run, holds, smaller, runs, seed }) answers null when the relation held
// for every generated pair, or { seed, relation, source, follow, sourceOutput, followOutput } for the smallest pair
// found that breaks it:
//   relation               -> the relation in words, as the contract states it; it is printed with the break
//   generate(rand)         -> a source input; rand() is a seeded number in [0, 1)
//   follow(source, rand)   -> the related input the relation is about
//   run(input)             -> the output of the code under test
//   holds(sourceOut, followOut, source, follow) -> whether the relation holds for this pair
//   smaller(input)         -> optional generator of smaller source inputs, used to shrink a break

export function checkRelation({ relation, generate, follow, run, holds, smaller, runs = 300, seed = 1 }) {
  for (let i = 0; i < runs; i++) {
    const rand = random(seed + i);
    const source = generate(rand);
    // The follow-up transformation is drawn once and replayed on every shrunk source, so the pair stays the same
    // kind of pair while it gets smaller.
    const draw = rand();
    const pairFor = (s) => ({ source: s, follow: follow(s, constant(draw)) });
    const breaks = (s) => {
      const pair = pairFor(s);
      return !holds(run(pair.source), run(pair.follow), pair.source, pair.follow);
    };
    if (breaks(source)) {
      const shrunk = shrink(source, breaks, smaller);
      const pair = pairFor(shrunk);
      return { seed: seed + i, relation, source: pair.source, follow: pair.follow, sourceOutput: run(pair.source), followOutput: run(pair.follow) };
    }
  }
  return null;
}

// shrink keeps taking the first smaller source that still breaks the relation, so what is pinned is the least input
// that shows the defect.
function shrink(source, breaks, smaller) {
  if (!smaller) return source;
  let best = source;
  for (let changed = true; changed; ) {
    changed = false;
    for (const candidate of smaller(best)) {
      if (breaks(candidate)) {
        best = candidate;
        changed = true;
        break;
      }
    }
  }
  return best;
}

// random is mulberry32: small, seeded, and the same on every runtime, so a break reproduces from its seed.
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

function constant(value) {
  return () => value;
}

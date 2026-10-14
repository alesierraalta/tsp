---
name: test-strategy
description: "Trigger: haz el testing, testea esto, prueba esto, test this, test the app, test my change, test strategy, what to test. Find the defects a green suite hides and pin each one with a failing test."
license: Apache-2.0
metadata:
  author: "alesierraalta"
  version: "0.6.0-lean.8"
  scope: [common]
---

Find the defects the green suite misses and leave one test per defect in the suite, RED now and
GREEN once fixed. Do not change source code. The oracle is the contract (README, docs, doc
comments), never today's output; assert only what the contract names.

Where agents miss defects, and what to do instead:
- A promise about cost, work or retention (I/O, allocations, comparisons, entries kept): count the
  work directly at hundreds to thousands of items, never infer it from a correct result. Check the
  counter moves between one item and thousands; keep the measured value in a sink or a running total
  so it cannot be optimized away.
- A promise that must hold over time: drive the whole sequence the contract describes (third
  attempt, second rollover, an operation after release, revoke or cancel), not only the first step.
- Prefix every command with `timeout 20` and give tests a timeout, so a hanging defect fails fast.

Finish with each defect as `path:line` and the test that pins it.

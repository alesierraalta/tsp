# Shorter skill instructions (#844)

Measured 2026-12-24 to 2026-12-26 with `openai-codex/gpt-6-luna` and `claude-bridge/claude-haiku-5-5`. Every acceptance rule was written before its runs.

## Question

With luna, asking an agent directly for the defects caught more than TSP. Which part of TSP lost them, and can it be fixed without losing its clean tests?

## Cause

57 cases, 2 runs per arm, luna, 182 defects:

| Arm | Caught |
| --- | --- |
| Direct request, no TSP | 161 |
| TSP 1.1.7 | 145 |
| Today's skill text without the Pi loop | 140 |
| Minimal skill text with the loop | 156 |

The text lost the defects, not the loop. The new text keeps the rules that make a test trustworthy (a promise that can be quoted, an input a caller can send, a failure caused by the broken promise). It drops the ones that saved steps (contract in one call, no probes, one run, then stop) and asks for a list of every suspect before the first test.

## Reading

Held-out cases, never used to write the text: luna, 96 pairs, 148 defects.

| | Direct request | TSP 1.1.7 | New text |
| --- | --- | --- | --- |
| Defects caught | 125 | 117 | 136 |
| Bad tests | 24 | 14 | 10 |
| Cost | $0.16 | $0.46 | $0.53 |

Caught: p = 0.0003 against 1.1.7 and p = 0.027 against the direct request (sign test).

The text that ships also carries the doc-comment rule of #842. It was measured apart: luna on the 57 tuning cases, 156 of 182 caught and 5 bad tests (1.1.7: 145 and 4); Haiku on 107 cases, 1 run, 152 caught and 15 bad tests (1.1.7: 153 and 14; direct request: 155 and 56).

A bad test stays red on the fixed code and asks for something nothing promises, or is wrong. Three blind passes of a judge read each red test without knowing its arm, and the majority counts. A second reader agreed on 18 of 20.

## What this does not prove

- With Haiku there is no detection gain: every arm is near the ceiling.
- The held-out run used the text before the doc-comment rule was merged into it.
- It costs about three times the direct request.
- Two models only.
- A variant that added the list to the old long text looked better on tuning cases and failed on 107 new ones, so tuning readings here are not evidence.

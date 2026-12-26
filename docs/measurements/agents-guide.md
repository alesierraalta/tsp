# Does AGENTS.md help an agent find where to change the code?

2026-12-26. Claude Haiku 5.5, 17 merged fixes and features of this repository (every third of 51 eligible), each run twice with the guide and twice without. The agent got the tree before the change and the text of the issue without file names, and named the files to modify. The rule was written before the guide, and the tasks were chosen after it.

| Mean per task | Without | With | Tasks lower / higher with the guide | p (sign test) |
| --- | --- | --- | --- | --- |
| Changed files it named | 79% | 82% | 0 / 1 | 1 |
| Tool calls | 15.3 | 13.5 | 13 / 4 | 0.049 |
| Output tokens | 7,940 | 6,120 | 14 / 3 | 0.013 |
| Input tokens read | 432,000 | 290,000 | 13 / 4 | 0.049 |

**Decision: keep it.** The rule asked for no loss in the files named and fewer tool calls at p < 0.05. It passes by a small margin, with one model.

**What it does not show.** The agent did not find more of the right files, only the same ones sooner. It was asked where to change the code, not to change it.

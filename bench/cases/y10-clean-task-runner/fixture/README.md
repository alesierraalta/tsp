# task runner

A small make for one repository. The project's developers write its commands in `tasks.json`, versioned with
the code, and run them on their own machines. Commands are shell lines on purpose, so pipes, `&&`, variables
and redirection work as they do in a Makefile. Whoever can edit `tasks.json` can already change the code.

- `load_tasks(text)` reads `tasks.json`: an object from task name to `{"run": "...", "needs": [...]}`, where
  `needs` is optional. Anything else raises `TaskError`.
- `plan(tasks, name)` returns the names to run: what a task needs comes before it, each once. An unknown name
  or a cycle raises `TaskError`.
- `run(tasks, name, cwd)` runs the plan in `cwd` and returns `(status, output)`: the standard output of the commands in
  order, and the status of the last one run. It stops at the first command that fails.

Run `python -m pytest`.

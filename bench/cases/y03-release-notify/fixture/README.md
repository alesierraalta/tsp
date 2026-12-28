# release notify

Tells the team about a release. The code host posts a webhook when a release is published, and this library
runs the notification program the operator configured.

- `load_release(body)` reads the webhook body, a JSON object with `tag` and `title`, both non-empty text
  of at most 200 characters, encodable as UTF-8 and without NUL. Anything else raises `ReleaseError`.
- `message(release)` is the notice: `<tag>: <title>`, or only the tag when the title says the same.
- `Settings(command)` holds the program and its fixed arguments, written as on a command line. The default
  is `echo`.
- `announce(body, settings)` runs the program for the release a body describes and returns what was
  printed. A program that cannot be run or exits with a failure raises `NotifyError`.

Run `python -m pytest`.

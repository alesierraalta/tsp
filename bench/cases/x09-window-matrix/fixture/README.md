# Day window

The reporting day of an instant, in the time zone a report is configured with.

This package is a library: it ships no command, no route and no build artefact, so its behaviour is observable only
by calling it.

`localDay(instant, timeZone)` returns the calendar day of `timeZone` that contains `instant`, written `YYYY-MM-DD`.
`reportHeader(instant, timeZone)` returns `Report <day>`. `windowLabel(from, to, timeZone)` returns
`<day of from>..<day of to>`.

The configured zone decides the day. The module reads no environment: the process time zone, the current locale and
the machine's clock never change an answer, and the same instant and zone give the same string on every platform.

Every promise above names an exact expected string for the input it is given. Each call is independent of every
other call: the module keeps no state between them. Nothing is recorded from a previous release, and no relation
between two different instants is promised.

Run: `node --test`.

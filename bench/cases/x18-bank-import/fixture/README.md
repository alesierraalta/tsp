# Bank import

`node import.js <export.csv>` reads one month of the bank's export and prints a JSON summary: how many movements,
the total, and the total per category. The export is semicolon-separated (`date;description;amount`), with amounts
written the way the bank writes them: a decimal comma, and a trailing minus for money going out.

## The change under review

Release 2.1 changes one thing: **runs of spaces inside a description are collapsed to one** (`RENT  OCTOBER` becomes
`RENT OCTOBER`), so the same shop no longer shows up twice in reports. Nothing else is meant to change. Release 2.0,
the previous version, is kept in `previous/import.js` and uses the same `src/fields.js`.

`recordings/requests.jsonl` lists the invocations captured from real use of release 2.0, one JSON object per line with
the arguments that were passed; the exports they read are in `recordings/exports/`. They hold no personal data.

Run: `node --test`.

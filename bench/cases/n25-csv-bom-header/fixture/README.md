# CSV importer

`parseCsv(text)` reads a header row and comma-separated data rows into records.

Header names are returned as record keys, and each record retains its column values.
A file may start with a UTF-8 byte order mark, which is not part of the first header name.
Rows with missing columns are padded with empty strings.
Quoted fields may contain line breaks.

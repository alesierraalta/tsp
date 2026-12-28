# codecs

Encodes, decodes and converts payloads by media type.

```go
out, err := codec.Transcode("application/json; charset=utf-8", "text/plain", []byte(`"hi"`))
```

## Registry

The registry is process-wide on purpose: a codec registered anywhere, usually from `init`,
is available to every part of the program. Registering a media type that is already taken
replaces its codec, for everyone. `Register`, `Lookup` and `Names` are safe for concurrent use.

Media types are matched without regard to letter case. Parameters such as `charset` are
ignored by `Lookup`; `Register` takes a media type without them.

## Built-in codecs

- `application/json`: one JSON value and nothing after it. Numbers decoded into an untyped
  value keep every digit.
- `text/plain`: UTF-8 text held in a string or a byte slice. Other values are errors.

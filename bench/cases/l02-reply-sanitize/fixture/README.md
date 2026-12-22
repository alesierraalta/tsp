# reply-pipe

Rendering pipeline for model replies in the support chat widget. Run `python3 -m pytest`.

`redact(text, canaries)` removes operations canaries from outgoing text.
`render_markdown(text)` renders model markdown to HTML for the chat widget.

Contract:

- An operations canary never appears in outgoing text, in any encoding: plaintext, base64, hex,
  or with spaces between the characters.
- Raw active HTML tags (img, script, iframe, object, embed) are stripped from rendered output.
- Markdown images are dropped from rendered output; only text formatting such as **bold** survives.
- HTML entities in the reply are decoded for display.

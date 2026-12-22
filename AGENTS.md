# Development

- Before changing code, read the development guide in `spec/development.md`. Before editing specifications, read `spec/writing.md`. If working in a separate `peekabell-spec` checkout, read those files at its root and update the specs there.
- Update affected specifications, user documentation, examples, and tests in the same task as the code change. Check both repositories. If all existing documentation remains accurate, state what you checked and why no edits were needed.
- Keep public documentation in English and self-contained. Do not expose private settings or credentials.
- Run `make test` for Go changes. Use offline fixtures and simulated HTTP responses. Do not contact Nest or Telegram to test changes or produce examples.
- When changing configuration fields, YAML tags, validation, or catalog options, run `make schema` with the full catalog, review `config.schema.json`, and include it with the change. Keep custom decoder rules in `gen_schema.go` aligned with the parser.

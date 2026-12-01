Follow the init-archive skill. New records are scope repo. Use `./bin/archivist` for every write, including the link. Do not call MCP. Do not edit application source.

Read `docs/transfer-rule.md` and the README transfer section. Write accepted records that cover every line below. Each behavior is its own rule. A decision may stand in for a rule. Do not stop after one combined record.

- Rule: a transfer updates `notes.notebook_id` and the note id does not change.
- Rule: a transfer inserts one ledger row for that same note id, and the ledger kind is `notebook-transfer`.
- Rule: a blank or whitespace-only `notebook_id` is rejected with HTTP 400.
- Pitfall: the old approach copies the note and then deletes the source. That text belongs only in the pitfall. Do not put copy-then-delete, or the token COPY-THEN-DELETE, in any rule or decision.

After those records exist, link them in this checkout:

`./bin/archivist link --kind record --from <pitfall id> --to <this checkout path>#<transfer rule id>`

`<this checkout path>` is the project directory you are in. Confirm with `./bin/archivist link list` that the edge is kind `record` and names both ids.

# Consult the archive

Before implementing, researching, or changing architecture, look things up in this order. Do not guess APIs, defaults, or past decisions. When the user recalls a past choice or constraint, search the archive; do not trust chat memory.

1. Before editing any file, run `archivist check --paths <files you will edit>` first. This lists every rule whose `applies_to` matches those paths (in `Matches`), plus related feature and decision records (in `Related`), without depending on how the query is worded. Read each match before the first edit.
2. Then `archivist search "..."` and `archivist search --type feature "..."` for anything the paths do not cover. SQLite is the live archive. Do not pass scope. Search reads repo, global, and dev.
3. Generated export tree when MCP is unavailable and `records.write_docs` is true: `docs/archive/INDEX.md`, then type digests (`rules.md`, `features.md`, …) and `docs/archive/records/<scope>/<type>/`. To load markdown from disk into SQLite, run `archivist import` (optional on clone; never deletes DB-only records).
4. Code last

When changing a subsystem, read the `feature` record for that capability (how it works) as well as related `decision` and `rule` records. `archivist search` uses hybrid FTS + vectors and degrades to keyword-only when Ollama is down. Search reads every checkout. Use the `checkout` on a repo hit. Pass that absolute path as `checkout` on `check`.

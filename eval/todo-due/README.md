# Todo due-date eval

`prepare.py <id>` builds three arms under `/tmp/archivist-eval/<id>/{none,empty,preseed}`. It refuses to replace an id that already exists. It does not call the Cursor API.

Each arm gets a copy of `fixture/` at `work/`, committed once so a later diff has a base. `prompt.md` in each arm is the same task text.

`none` has no Archivist binary and no `.cursor/`. Its PATH is `/usr/bin:/bin`.

`empty` and `preseed` each get a private `HOME` at `home/`. The database is `$HOME/.archivist/archive.db`. Their PATH is `<arm>/bin:/usr/bin:/bin`. The `archivist` on that PATH is `bin/archivist-wrap`, copied to `<arm>/bin/archivist`. It logs every invocation to `trace/cli.jsonl` and execs `<arm>/lib/archivist`. `mcp` is refused and is not executed. The wrapper sets `HOME` to that arm before exec, so it does not open the real `~/.archivist`.

Prepare runs `init` and `skills install --target cursor` with `--path` set to that arm's `work/`. It does not pass `--user`. After init it sets `log_commands` true in the private `config.json`.

`archivist import` reads `records.repo` under the checkout and skips markdown that has no `id`. The seed files in `eval/todo-due/seed/` have no `id`, and they must not be copied into `work/`. For `preseed`, prepare writes a staging copy with an `id` line at `<arm>/import-drop/`, points `records.repo` at `../import-drop` in the private config files, and runs `import`. The checkout config is included because that file supplies `records.repo` for this binary. Search can find those records. `empty` imports nothing.

The real `~/.archivist` mtime is recorded before any archivist command and must be unchanged when prepare exits.

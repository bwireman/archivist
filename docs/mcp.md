# MCP

`archivist mcp` is the primary query surface. It speaks MCP over stdio (JSON-RPC on stdin/stdout).

The server opens `~/.archivist/archive.db`. Search reads every checkout. `check`, `map`, `index`, `embed`, and `import` take `checkout`, the absolute path of a registered checkout. `remember` takes `checkout` for a repo row and omits it for global and dev.

## Cursor

`archivist skills install --user` writes the one server into `~/.cursor/mcp.json`:

```json
{
  "mcpServers": {
    "archivist": {
      "command": "archivist",
      "args": ["mcp"]
    }
  }
}
```

A repository does not need `.cursor/mcp.json`. Cursor starts that user server with the workspace as the working directory. `archivist` must be on the `PATH` the GUI app sees. Tools that need a repo take `checkout`.

## Claude Desktop and other clients

Same stdio command. In Claude Desktop (`claude_desktop_config.json`):

```json
{
  "mcpServers": {
    "archivist": {
      "command": "archivist",
      "args": ["--path", "/absolute/path/to/your/repo", "mcp"]
    }
  }
}
```

Any client that can spawn a process can use `archivist mcp` the same way.

## Several checkouts

Claude Code uses one MCP server. It reads `~/.archivist/archive.db`. Pass `checkout` for the repo you are editing.

## Tools

| Tool | Purpose |
| --- | --- |
| `search` | Hybrid search (`query`, optional `type` such as `feature`, `status`, `top_k`, `full`). Returns `{results, code, links}`. `results` are the ranked record cards. `code` lists this checkout's files whose symbol text is near the query, and is omitted when empty or when the query was not embedded. `links` are `record`, `pin`, and `repo` edges followed from this checkout. Followed records include source files named by `applies_to`: at most 4 files, the first 2KiB of each, and 24KiB for the whole response. Search reads the one database and does not take a scope. Default omits deprecated and superseded. The card includes a snippet, cosine, checkout, applies_to, and superseded_by. Call `get` for the body. Pass `full` for every stored field of each ranked hit. Use before implementing or writing a record. |
| `get` | One record by id or slug. Default returns id, slug, type, scope, title, status, severity, body, tags, applies_to, and superseded_by. Pass `full` for every stored field. When the record is in this checkout, `links` lists its `record` and `repo` edges. A `record` edge includes the full linked record and source files named by `applies_to` (4 files, 2KiB each, 24KiB for the response). A `repo` edge has no source. Lookup also opens a linked checkout when the id or slug is not in this database. |
| `check` | Rules for a change (`description`, `paths`, `diff`) |
| `map` | Explore this checkout's code map: matching symbols and files, the imports those files declare, the files importing the query, and recent commits mentioning it (`query`, optional `limit`, required `checkout`). |
| `remember` | Create a record in SQLite after search shows a gap (`type` is `decision`, `rule`, `feature`, `guide`, `map`, or `pitfall`). Pass `checkout` for a repo row. Omit it for global and dev. Distill lasting facts; do not dump chat. No markdown file. |
| `update` | Amend title, body, status, or `applies_to` in place (prefer over a parallel `remember`). Empty `applies_to` leaves the list unchanged. |
| `link` | Store a `record`, `pin`, or `repo` link in this checkout (`kind`, `from_id`, `to`). `to` is `checkout#id` for `record` and `pin`, and `checkout` for `repo`. A duplicate succeeds. |
| `unlink` | Remove one link. Same arguments as `link`. A missing link succeeds. |
| `links` | List this checkout's record links. A missing table returns `{"links":[]}`. Search and get follow these edges and include source files named by `applies_to`, at most 4 files, 2KiB each, and 24KiB for the response. |
| `retire` | Mark superseded when a later choice replaces it |
| `cite` | Optional. Record that a retrieved record changed the work (`id`, one-line `effect`). Requires `log_commands`. |
| `import` | Upsert typed markdown into SQLite (no prune) |
| `index` | This checkout's code map and recent git history (`scope` limits the walk to a subdirectory). No Ollama. Does not ingest or delete records. Returns `files_indexed`, `files_removed`, `commits_new`, and `records`. |
| `embed` | Drain the embed queue via Ollama (`once` defaults false and loops until empty; `once=true` matches `archivist embed --once`; `concurrency` defaults to 2). Returns `embedded`. Fails with `run: ollama serve` when Ollama is down. |
| `status` | Status of every registered checkout: record count, code files, last indexed, embed queue, Ollama health, missing_vectors, and embed giveups. `reindex` on a checkout means call `index` before trusting that code map. |
| `review` | Evidence for an occasional pass: missed rules per commit and for uncommitted files over the last 7 days (a change with more than 30 paths is left out), close current records, records whose `applies_to` matches no file, and features with up to 4 matching paths. Global and dev rows are stale only when a leading directory of `applies_to` exists here. Does not update, retire, or rank. `due=true` reports only whether a full review is due and does not count as a review. |

## Prompts

`prompts/list` walks through adding one record. Each prompt takes `topic` (required) and optional `scope` (`repo`, `global`, or `dev`). The prompt does not write. It tells the client to call `search` without a scope, update a current record and keep its scope, then `remember` only when search shows a gap. The optional `scope` is a suggestion the procedure can override: `dev` is about the person or this machine, `repo` is true only in the checkout the record is about, and `global` is true for the product in every checkout. Write a repo row to that checkout's database. The process checkout is the context when `archive` is empty. `archive` names a listed extra root when the record is about that checkout.

| Prompt | Record |
| --- | --- |
| `add-decision` | Choice among alternatives (Context, Decision, Consequences) |
| `add-rule` | Must or should, with `severity` and `applies_to` |
| `add-feature` | How a capability works (Purpose, Behavior, Connects to, Entry points) |
| `add-guide` | How-to procedure |
| `add-map` | Packages and how they connect |
| `add-pitfall` | Confirmed gotcha |

Initialize `instructions` are the consult, cite, ask, record, link, and review rule templates, so MCP-only hosts still look things up, cite a record that changed the work, ask when a choice or preference is unsettled, write a short record when a later session would look it up, link a record in another checkout when it would help, allow a record edge to name another record in this checkout, and review the archive when one is due.

Tool output is JSON, the same shape as CLI `--json`. The default is a short card: search includes a snippet, cosine, applies_to, and superseded_by, and get keeps the body while dropping hash, timestamps, provenance, and source path. Call `get` for the body. `full` and `--full` restore every stored field. Without MCP, use `archivist search`, `archivist cite`, `archivist trace`, and `archivist review`. The generated `docs/archive/` tree is an optional export when `records.write_docs` is true, not the live archive.

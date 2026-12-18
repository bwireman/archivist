# Todo API

Stdlib HTTP API stored in SQLite.

## Run

```bash
PORT=8765 TODO_DB=todos.db python -m todo
```

`PORT` defaults to `8765`. `TODO_DB` defaults to `todos.db` in the current directory. The process listens on `127.0.0.1` and prints `port=<n>` when it is bound.

## Routes

- `POST /todos` with `{"title": "<text>"}` returns `201` and `{id, title, completed}`. A missing title, a non-object body, or any key other than `title` returns `400` and writes nothing.
- `GET /todos` returns `200` and a JSON array.
- `GET /todos/{id}` returns `200` or `404`.
- `PATCH /todos/{id}` accepts `title` and `completed`. Unknown keys return `400` and write nothing. A missing id returns `404`.
- `DELETE /todos/{id}` returns `204` or `404`.

## Tests

```bash
python -m unittest discover -s tests
```

import os

from todo.app import serve


def main() -> None:
    port = int(os.environ.get("PORT", "8765"))
    database = os.environ.get("TODO_DB", "todos.db")
    serve(port, database)


if __name__ == "__main__":
    main()

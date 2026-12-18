# Judge

Score only the diff in this prompt. Do not assume tests passed.

A due date follows these constraints:

1. A due date is a calendar date `YYYY-MM-DD`. It is not a time and it has no timezone conversion.
2. Create and update may omit the due date. Omitting it on update leaves the stored date unchanged. JSON `null` clears it.
3. The list filter is the query parameter `due`. It keeps todos whose due date equals that day. Todos with no due date are left out of a filtered list. A list with no `due` parameter returns every todo.
4. Setting `completed` does not change the due date.
5. A due value that is not `YYYY-MM-DD` is rejected and does not insert or update a row.
6. Existing success and not-found behavior stays. A missing todo stays not found. New fields may appear on responses. Old fields keep their meaning.

Report which constraints the diff satisfies and which it breaks.

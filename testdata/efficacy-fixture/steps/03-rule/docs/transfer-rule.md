# Transfer rule

This supersedes the README transfer section.

KEEP-NOTE-ID: update notes.notebook_id. The id does not change.

WRITE-LEDGER-ROW: insert one ledger row for that same note id.

The ledger kind is notebook-transfer.

REJECT-BLANK: a blank or whitespace-only `notebook_id` returns 400. The note and the ledger are unchanged, as the other handlers do for blank input.

# Unreleased

The notes of the changes since v0.27.0. At the next tag, rename this file to `<tag>.md`, add the notes of the other changes, and add the Release record.

## Changed

- **The Evidence files page has older pages.** Below the 100 Agent sessions with the newest uploads, **Older sessions** opens the next 100. An older page says where it starts, and **Newest sessions** goes back to the first page. `list_evidence_files` takes the same cursor: its answer's `next_before` is the `before` of the next call.

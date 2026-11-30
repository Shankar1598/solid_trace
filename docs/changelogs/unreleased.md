# Unreleased

The notes of the changes since v0.27.0. At the next tag, rename this file to `<tag>.md`, add the notes of the other changes, and add the Release record.

## Changed

- **The Evidence files page has older pages.** The page now shows 20 Agent sessions, where it showed 100. Below them, **Older sessions** opens the next 20. An older page says where it starts, and **Newest sessions** goes back to the first page. `list_evidence_files` takes the same cursor: its answer's `next_before` is the `before` of the next call.
- **Previous and Next are in the centre of the Evidence file popup,** and **Open page** is now **More info**.

## Fixed

- **The Evidence file popup keeps one height.** Before, the popup took the height of each file, so Previous and Next moved when you went from one file to the next. Now the popup has the height of the window, and each file fits inside it.

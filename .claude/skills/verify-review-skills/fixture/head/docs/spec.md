# Step paging-01: keyset paging

Add `page(records, limit, before=None)` to `pager.py`. It gives one page of the records, newest first, and the cursor of the next page.

- A page has at most `limit` records. `limit` must be an integer of 1 or more. Any other value raises `ValueError`.
- The first page has `before=None`. Each later page takes the cursor that the page before it gave.
- Across all pages, each record shows exactly once, in the order of `newest_first`.
- The cursor is `None` on the last page.

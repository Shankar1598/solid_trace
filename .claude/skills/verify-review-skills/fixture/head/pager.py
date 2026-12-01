"""Paging over records, newest first. Each record is a dict with an integer "id"."""


def newest_first(records):
    """Gives the records sorted by id, the newest (highest id) first."""
    return sorted(records, key=lambda r: r["id"], reverse=True)


def page(records, limit, before=None):
    """Gives one page of at most limit records, newest first, and the cursor of the next page.

    before is the cursor that the page before gave, or None for the first page.
    """
    rows = newest_first(records)
    if before is not None:
        rows = [r for r in rows if r["id"] <= before]
    shown = rows[:limit]
    cursor = shown[-1]["id"] if len(rows) > limit else None
    return shown, cursor

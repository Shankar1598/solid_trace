"""Paging over records, newest first. Each record is a dict with an integer "id"."""


def newest_first(records):
    """Gives the records sorted by id, the newest (highest id) first."""
    return sorted(records, key=lambda r: r["id"], reverse=True)

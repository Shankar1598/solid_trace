# Unreleased

The notes of the changes since v0.25.1. At the next tag, rename this file to `<tag>.md`, add the notes of the other changes, and add the Release record.

## Added

- **The Monitor status Integration over MCP.** `list_integrations` also gives the Organization's Monitor status Integration. The new tool `set_monitor_status_integration` chooses it, as Settings → Organization → Monitor status does. It takes a Slack, PagerDuty or email Integration, or `null` for None. Any member can use it.

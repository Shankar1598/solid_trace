# Unreleased

The notes of the next release, for the changes since v0.25.1 on this file. At the tag, rename this file to `<tag>.md`, add the notes of the other changes, and add its Release record.

## Added

- **The Monitor status Integration over MCP.** `list_integrations` also answers the Organization's Monitor status Integration, and the new tool `set_monitor_status_integration` chooses it, as Settings → Organization → Monitor status does: a Slack, PagerDuty or email Integration, or None with `null`. Any member can.

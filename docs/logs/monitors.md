# Monitors

A Monitor runs a Query, or for a Threshold monitor a SQL query, on one of your Organization's Projects every few minutes and tells its Integrations what it finds. Any member of the Organization can make, change, turn off, run and delete Monitors, from Monitors in the sidebar or from Create monitor beside a chart in the Logs explorer.

There are two kinds:

- A **Threshold monitor** compares a number with a threshold, such as "more than 50 errors in the last 5 minutes". It is **firing** while the number passes the threshold and **ok** otherwise.
- A **Match monitor** sends a message when new Logs match its Query, such as "any Log from billing with level fatal".

A Monitor's Query can't name a [Dashboard filter](query-language.md#dashboard-filters), such as `$service`: only a Dashboard's Charts fill filters in, so saving refuses it.

## Threshold monitors

The Query must end in a `summarize` with one number per row, or in `count`:

```
where level == "error"
| summarize count() by service
```

The number can be any aggregate, or arithmetic over aggregates such as an error rate. Saving checks the Query with EventStore and runs it once, so a Query that doesn't give one number per row, or that EventStore can't run, is refused with the reason. A Query grouped by a time bin is refused too: each bin would become a group that fires and resolves as the bins roll over.

You pick:

- **Run every:** 1 to 1,440 minutes.
- **Over the last:** the range each run reads, 1 minute to 7 days.
- **Compare:** the value, or the change from a Baseline. See Comparing the change, below.
- **The operator and threshold:** `>`, `>=`, `<` or `<=` a number.
- **Notify by group:** see Groups, below.
- **Alert on no data:** see No data, below.

The New page shows the Query over the last 24 hours with the threshold drawn as a line, and the groups that would fire now.

### Windows and the 60 s lag

A run at time T reads the Logs from T minus the range minus 60 seconds up to T minus 60 seconds. Logs reach the explorer a few seconds after they arrive, once Log processing has handled them. The 60 seconds keep a run from reading the newest Logs before they are all there, which would make a count look low.

### Groups

Each row of the table is a **group**, named by its columns other than the number, such as `service=api, level=error`. With **notify by group** on, each group fires and resolves on its own, and each gets its own message. With it off, all rows make one group, and the worst number decides: the largest for `>` and `>=`, the smallest for `<` and `<=`.

A group moves from ok to firing, and back:

- **ok to firing** sends a firing message.
- **firing to ok** sends a resolved message.
- A group that stays firing sends nothing more, however many runs it stays firing for.
- A firing group with no row in a run is back to ok, and sends a resolved message that says so.

### No data

When the table has no rows, nothing fires: no Logs means no number to compare. Turn on **alert on no data** to have an empty table fire the Monitor instead, as one group. It resolves when the table has rows again. With notify by group on, a group that loses its row is ok; only a wholly empty table counts as no data.

### Too many groups

EventStore answers at most 10,000 rows. A run whose table was cut there can't compare every group, and each run would see a different part. That run is an error, and it changes no state. Group by fewer columns, or filter the Logs before the `summarize`.

### Comparing the change

A Threshold monitor can compare each group's **change** instead of its value, for "errors doubled" or "traffic halved" without knowing what normal is. The group's **Baseline** is its number over an earlier range of the same length: the range just before the one the run reads, or the same range 1 day or 1 week earlier. Its change is `(number − Baseline) / |Baseline| × 100`.

You pick, instead of an operator and a number:

- **The direction:** **rises by**, **falls by** or **changes by** (either way).
- **The threshold:** a percent greater than 0. A group fires when its change is at least that much: `rises by 50` fires at +50% or more, `falls by 50` at −50% or less, and `changes by 50` at either.
- **The Baseline:** **the range just before**, to catch sudden changes within minutes; **1 day earlier**, so daily cycles don't fire the Monitor; or **1 week earlier**, so weekday and weekend patterns don't either.
- **A minimum**, optional, to keep small numbers quiet. A group is compared only when the larger of its number and its Baseline, by size, is at least the minimum; below that it's ok. So with a minimum of 10, 2 to 4 is not a 100% rise, while 1,000 to 0 still falls. With no minimum every group is compared.

Saving refuses two Baselines, with the reason beside the Baseline on the form and as the error over MCP:

- **1 day earlier with a range over 1 day**, since the two ranges would overlap. 1 week earlier never does, as no range is longer than a week.
- **A Baseline older than the Project's Log Retention** keeps (the Project's own, else the instance's default): the range plus how far back the Baseline is, such as 7 days and 15 minutes for 15 minutes 1 week earlier. Its Baseline would have no Logs, so every group would rise from 0. If Retention is lowered after the Monitor is saved, each run is an error that says so, changes no state and sends nothing, until the Baseline or the Retention changes.

The rules:

- **A Baseline of 0.** A number above 0 from a Baseline of 0 is the biggest rise there is, so it fires any rises or changes Monitor. A number below 0 is the biggest fall. 0 then and 0 now is no change. Messages say "up from 0" rather than a percent.
- **Negative numbers** divide by the Baseline's size, so −100 to −50 is up 50%.
- **A row now with none in the Baseline** has a Baseline of 0, so a group that has just appeared rises from 0.
- **A row in the Baseline with none now** is no row, so the group is ok, as when comparing the value. This means **falls doesn't catch a group that stops sending**: its row is gone, not 0. To catch that, use alert on no data, or a Query without groups, whose count drops to 0 rather than disappearing.
- **Notify by group off:** each row's change is worked out by its group columns, and the worst change makes the one group: the largest for rises, the smallest for falls, and the largest either way for changes. Choosing the worst number first would compare the wrong rows.
- **Alert on no data** looks only at the current range's table.

Each run runs the Query twice: over its range, then over the Baseline range, the current range shifted back by its own length, by 1 day or by 1 week. Both share the run's 30 seconds: the Baseline's Query gets what's left. Either one failing, timing out or being cut at 10,000 rows makes the run an error that changes no state. Two Queries roughly double what a Monitor reads, so keep that in mind when picking its interval.

The form's preview charts the Query over the last 24 hours twice, on one chart with no threshold line: **Now**, and **Baseline**, the same Query over 24 hours as far back as the Baseline is (one range back for the range just before, else 1 day or 1 week), moved forward onto the same hours. Under it, the groups that would fire now are listed with their number, Baseline and change. Console reads them as a run does, over both ranges with the same rules, and the list follows edits to the direction, threshold, Baseline and minimum before you save. A percent of 0 or less, a minimum of 0 or less, or a Baseline saving would refuse lists nothing: the list says what saving would refuse instead. With a range of 1 day or more, each bin is as long as the chart's 24 hours or longer, so the chart has only a point or two.

A Monitor's page shows each group's last value, Baseline and change in their own columns, such as 120, 60 and +100%, and Run now over MCP lists each group's change.

### SQL

A Threshold monitor can run a [SQL query](sql.md) in place of a Query, on installs where SQL queries are on. Use a Query when you can. Use SQL when the Monitor needs a join, a subquery, a window, or a read of the `events` or `spans` tables. On the Monitor form, a Threshold monitor has the **Builder | Query | SQL** switch. SQL opens the Logs explorer's SQL editor, with the readable SQL of the Query to start from. Picking Match goes back to the Query. Picking Threshold again goes back to the SQL. Over the MCP server, `create_monitor` and `update_monitor` take `sql` in place of `query`, never both. `get_monitor` and `list_monitors` give each Monitor's `language`, `query` or `sql`, and the Monitor's page and the list of Monitors show it.

The rules:

- **The SQL is ClickHouse SQL** over the Project's `logs`, `events` and `spans` tables. It runs as the Project's SQL user, with the same limits as in the Logs explorer, so it can't read another Project or change data.
- **EventStore sets the range outside the SQL.** Each run reads the Monitor's range, ending 60 seconds before the run, as for a Query. Do not write a time condition in the SQL.
- **The table is the group columns and one number column.** The columns other than the number name each group, as for a Query. Groups, notify by group, alert on no data and the Notifications are the same.
- **Each read stops after 10 seconds**, less than the SQL user's 30-second limit. A timeout is a failed run.
- **More than 10,000 rows** is an error, as for a Query, and changes no state.
- **Compare the value or the change.** Comparing the change, each run reads the SQL a second time, over the Baseline's range, with the same Baseline rules as a Query. The two reads stop after 10 seconds each, so they stay inside the run's 30 seconds. A group with no row in the Baseline rises from 0.
- **Preview before you save.** The form lists the groups a run now would find, with no chart: the SQL reads one range, so it has no time bins. `run_monitor` with `preview` true reads what a run now would and gives each group's number, Baseline and change, and whether it would fire. It saves nothing and tells no Integration.
- **Saving runs the SQL once.** SQL that does not run is refused with ClickHouse's message. A table without exactly one number column is refused. A Match monitor can't use SQL: a match in SQL is a count with the threshold `> 0`.
- **While SQL queries are off,** saving or previewing a Threshold monitor with SQL is refused, and each run of a saved one fails with the reason. You can still rename it, turn it off or delete it. Its form shows the SQL read-only, with "SQL queries are off on this install".

Example: Sidekiq jobs that wait too long, by region and queue, but not in a region where Sidekiq restarted in the Monitor's range. With a range of 10 minutes, the operator `>` and the threshold 30, each region and queue whose longest wait is more than 30 seconds fires, except in a region that restarted in the last 10 minutes:

```sql
SELECT jobs.region_code, jobs.queue, max(jobs.wait_seconds) AS longest_wait
FROM (
  SELECT attributes.region_code.:String AS region_code, attributes.queue.:String AS queue,
         attributes.wait_seconds.:Float64 AS wait_seconds
  FROM logs
  WHERE service = 'sidekiq' AND attributes.wait_seconds.:Float64 IS NOT NULL
) AS jobs
LEFT ANTI JOIN (
  SELECT DISTINCT attributes.region_code.:String AS region_code
  FROM logs
  WHERE service = 'sidekiq' AND message LIKE 'Booting Sidekiq%'
) AS restarted ON jobs.region_code = restarted.region_code
GROUP BY jobs.region_code, jobs.queue
```

## Match monitors

A Match monitor's Query returns Logs: filters only, with no `summarize`. Saving it starts it from the Logs arriving after the save. Each run then reads the Logs that arrived since the last run, in the order they were stored, so a Log that arrives late, with an old time, is still read once.

When Logs match, one message lists the newest 10, says how many more there are, and links to them in the explorer.

### The re-arm after timeouts

A run stops after 30 seconds. A Match monitor that falls far behind, after an EventStore outage say, may need longer than that to read what arrived since its last run. After 3 such timeouts in a row it starts again from the Logs arriving now and skips the ones in between. That run shows as an error that says Logs were skipped, and the next message says when. Any successful run starts the count again.

Turning a Match monitor off and on again also starts it from the Logs arriving now, so it doesn't report what arrived while it was off.

## Runs

A scheduler checks every minute and runs each Monitor that is on and due. A Monitor runs within a minute of being saved, then every interval. One run of a Monitor goes at a time: Run now, on the Monitor's page, runs it at once and shows what it found, unless a scheduled run is going right then.

When EventStore is down, times out or refuses the Query, the run is an error: it changes no state, sends nothing, and the Monitor runs again at the next tick. A firing Monitor whose last run failed still shows as Firing, with the failure beside it.

**A Threshold run is held while the Project's Logs are not complete.** This is so while Log processing is more than a minute behind. It is also so for some minutes after EventStore was down, while the senders send the Logs that they kept. That hold is as long as ingest was down, at least 1 minute and at most 10. A held run compares nothing, changes no state and sends nothing. The Monitor runs again at the next tick. So a restart does not fire **alert on no data** or a "too few" threshold on Logs that are still on their way. The run history shows each held run with its reason, such as "Waiting for Log processing: it is 5 minutes behind". While its runs are held, the Monitor's page says "Held since" and the time. A Monitor with no firing group shows as Held. A firing Monitor stays Firing. Turning a Monitor off or on clears "Held since", and its next held run sets it again. A hold never compares on part of the Logs, however long it lasts. A Match monitor is never held. It reads each Log in the first run after Log ingest stores the Log's batch. The form's preview is never held either.

A Monitor's page shows each group's state and its last 100 runs.

**Turning a Monitor off** stops its runs. **Deleting** it removes it and its runs. Either one resolves each firing group, so a PagerDuty incident it opened is closed. Changing a Threshold monitor into a Match monitor does the same, and so does switching it between comparing the value and the change, since its groups' firing meant something else; the resolve says why, and comparing the change, it gives each group's change at its last run, with links to the ranges that run read unless the Monitor was saved after it. Changing the direction, threshold, Baseline, minimum or range resolves nothing: the next run decides. Turned back on, a group still past the threshold fires again.

**Unticking an Integration** on a Monitor's form sends that Integration a resolve for each firing group, so its PagerDuty incident is closed too. The groups stay firing for the Integrations still ticked.

## Notifications

A Monitor tells the Integrations you pick on its form. Messages go through the same outbox as Issue notifications: a message reaches an Integration about 10 seconds after the run, and each Integration gets at most one message a minute, so a resolve can follow its firing message by about a minute. The messages about one group go in order. If one fails, the ones after it wait, so a resolve never arrives before its firing message. A failed message is retried every minute for 6 hours.

Every message links to the explorer with the Monitor's Query: over the range the run read, or for a Match message over the Logs it found.

A Monitor comparing the change says the number, its Baseline and the change: "count_ was 120 over the last 15 minutes, up 100% from 60 the 15 minutes before", or "from 60 1 day earlier" and "1 week earlier" for those Baselines. A resolve gives the change it came back to, and adds "no longer a rise of 50% or more". Its fields are Value, Baseline, Change and Threshold ("rises 50%"), and Slack and email also link to the Baseline range.

### Slack

A Block Kit message: the title ("Firing: Checkout errors (service=api)" or "Resolved: …"), what the run saw ("count_ was 120 over the last 15 minutes, above the threshold of 100"), the Project, group, value, threshold and range, and a button to the explorer, with a second button, Open the Baseline, when comparing the change. A Match message lists the Logs.

### PagerDuty

Firing sends a `trigger` event and resolved sends a `resolve` event, with the same dedup key, so the resolve closes the incident the trigger opened. A trigger keeps one link, to the current range; comparing the change, its custom details also give the Baseline and the change. The keys are:

- `solid-trace-monitor-<id>` for a Monitor with one group
- `solid-trace-monitor-<id>-<group>` for a group, where the group is its columns as JSON, or a SHA-256 of them when the key would pass PagerDuty's 255 characters

A Match message is a `trigger` on `solid-trace-monitor-<id>-matched`, so repeated matches join one open incident, and a Match monitor changed to a Threshold monitor doesn't fire into it. A Match monitor never resolves it: resolve it in PagerDuty.

Events go to PagerDuty's Events API v2, `https://events.pagerduty.com/v2/enqueue`. Set `PAGERDUTY_EVENTS_URL` to send them elsewhere, such as a local stub in development. Plain `http` works there too.

### Email

An email to the Integration's recipients, with the subject "[SolidTrace] " and the message's title, and the same text, fields and link.

### When Monitors do not run

A Monitor is **not running** from its first failed run, or from the start of a hold that lasts 10 minutes. A shorter hold does not make it not running. A run that compares makes it run again. The Monitors list shows "Not running since" and the time beside each Monitor that is on and not running.

An admin of an Organization can choose one **Monitor status Integration** in Settings → Organization → Monitor status: a Slack, PagerDuty or email Integration, or None. The Factory provider is not in the list, as a message about Monitors that do not run must not start a Run. Deleting the chosen Integration sets the setting to None. Each Monitor's own Integrations get none of these messages. Over MCP, `list_integrations` answers the choice and `set_monitor_status_integration` changes it ([The MCP server](../mcp.md)).

Every minute, Console checks the Monitors of each Organization that has a Monitor status Integration:

- The Monitors that are on, are not running for 2 minutes or more, and were not told to this Integration go into one "not running" message. Each Monitor has its name, Project, since when, why (the last run's error, or why its runs are held) and a link. When every Monitor that is on stops, as in a restart, the message says "All 30 Monitors are not running" and gives the first error one time.
- The Monitors that were told and now run again, or were turned off, go into one "running again" message. It says how many are still not running.

The check is at second 30 of each minute, half a minute after the Monitors' runs start. So the Monitors that stop at one tick go into one message. During a restart that takes some minutes, the team gets one message about 2 and a half minutes after the first failed run, and one about half a minute after the runs compare again. These messages go through the same outbox, with the same rate limit and retries. "Running again" never goes before the "not running" that it follows.

- **Turned off and on.** A told Monitor that is turned off goes into the next "running again" as turned off. A told Monitor that is turned on again before that check stays not running until a run compares.
- **Deleted.** A deleted Monitor leaves the set with no message. When the last told Monitor is deleted, a "running again" says that it was deleted.
- **A changed setting.** When another Integration is chosen, it gets a "not running" for the Monitors that still do not run. The Integration chosen before gets no more messages. With None, Console forgets which Monitors were told.
- **A message that was not delivered.** When a "not running" message is skipped, refused, or fails for 6 hours, its Monitors were not told. So a new "not running" goes while they still do not run. A "running again" about only such Monitors is skipped, as the team was never told that they stopped.
- **PagerDuty.** Both kinds use the dedup key `solid-trace-monitors-not-running-<Organization id>`. A "running again" resolves the incident when no told Monitor is still not running. While some are, it sends no event, and the row is skipped.
- **Slack.** A message lists as many whole Monitor lines as fit, then "and N more". Mail and PagerDuty list at most 100 Monitors.

## Known limits

- **No message during a hold.** A held run sends nothing, also when the Logs it waits for would make it fire. A problem that starts during a hold is sent once the Logs are complete.
- **SQL Monitors hold on the Logs only.** A SQL Monitor that reads `events` or `spans` does not wait for Event processing or Span processing.
- **A turned-off Integration hears nothing.** Turning an Integration off stops every message to it, resolves too, so a PagerDuty incident a Monitor opened stays open: resolve it in PagerDuty. An Integration ticked while a group is firing gets no firing message for it, only the resolve.
- **A Match link may miss a Log sent late.** The link in a Match message starts a minute before the run's starting point, or at the oldest Log it lists if that is older. A Log stored late, with a time older than that and not among the 10 listed, falls outside the link, though the message counts it.

# frozen_string_literal: true

module McpTools
  # An Organization's Overview, the sections its Overview page shows.
  class GetOverview < Base
    description "Answers an Organization's Overview over today, the last 7 or the last 30 whole UTC days: " \
                "band, the Logs and bytes received (decoded, and as sent), kept by Log processing and stored by " \
                "ClickHouse of the range's days, with the compression ratio (kept over stored bytes of only the days that have Source counts and are still stored), unreadable Logs, " \
                "Logs the Agent Project's key filtered out as not of a Captured repository, " \
                "Logs the Log transform dropped and requests turned away as overloaded; " \
                "rates, Logs, bytes and requests a second, each an average and the busiest second, by arrival time; " \
                "ingest_counts, when counting began; source_counts, when counting what was kept began; daily, each UTC day's Logs received by series (a Project each, " \
                "the eighth by creation on folded into Other), bytes received and stored, and Logs a second, average " \
                "and peak; projects, each Project's Logs and bytes received, kept and stored, ratio, Logs filtered out, share of the bytes " \
                "received, Logs a second, Retention, oldest day and Logs kept of every day, and when its last Log " \
                "arrived (stale when over an hour ago); spans, the Spans of traces received (by arrival) and stored (by " \
                "their own day), with their bytes, in total and for each Project that has any, with its trace Retention; sources, by_logs the Services and files that sent the most " \
                "Logs and by_bytes those that kept the most bytes, each with its Project, Logs kept, bytes, Logs " \
                "dropped by the Log transform and share; " \
                "health, each Project's oldest Log batch waiting for Log processing and its Log reads' median and " \
                "95th percentile over the last 24 hours, the slowest reads, Monitors whose last run failed, Firing " \
                "Monitors, and the range's new Issues and Events, each with a status of ok, warning or error; " \
                "other_tools, what the range's volume, scaled to 30 days from the seconds it has had so far, would cost a month in USD at Datadog's, " \
                "Better Stack's and Axiom's list prices (before discounts, an estimate) at each Project's Retention, " \
                "apm, what its Spans would cost at Datadog APM's (one APM host taken per Project that sent Spans, " \
                "every Span indexed at its trace Retention; null with no Spans), " \
                "and GCP's internet egress for the bytes on the wire, with each pricing page and the date checked; " \
                "storage, for an instance admin only and the whole install's, every Organization's: Logs' and Spans' local disk use " \
                "against the disk limit, free disk, bucket bytes, the local disk at steady state (each Project's " \
                "last 7 days' average a day of Logs and of Spans, each kept for its Retention, or local_cache_hours with a bucket), whether that " \
                "stays under the limit, and if not about how many days until the limit at the last 7 days' growth, and the old Parquet files kept and the day Retention deletes the " \
                "last of them; " \
                "event_store says whether EventStore answered; when it didn't, " \
                "its sections are null."
    read_only!
    takes_organization
    argument :range, { type: "string", enum: Overview::RANGES.keys, description: "today (the default), 7d or 30d." }

    def run
      overview = Overview.new(organization: organization, user: user, range: arguments[:range])
      json(overview.to_h, link: links.overview(organization, overview.range_name))
    end
  end
end

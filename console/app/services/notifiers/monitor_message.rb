# frozen_string_literal: true

require "digest"

module Notifiers
  module MonitorMessage
    # PagerDuty takes dedup keys of at most this many characters.
    MAX_DEDUP_KEY = 255
    MAX_LOG_LINE = 300

    OPERATOR_WORDS = { ">" => "above", ">=" => "at or above", "<" => "below", "<=" => "at or below" }.freeze
    CHANGE_WORDS = { "rises" => "a rise", "falls" => "a fall", "changes" => "a change" }.freeze
    BASELINE_WORDS = { "day" => "1 day earlier", "week" => "1 week earlier" }.freeze
    COMPARED = { "value" => "the value", "change" => "the change from a Baseline" }.freeze

    class << self
      def build(row)
        payload = row.payload || {}
        monitor = row.monitor ? about(row.monitor) : payload.fetch("monitor")
        case row.kind
        when IntegrationNotification::MONITOR_FIRING then firing(monitor, row.group_key, payload)
        when IntegrationNotification::MONITOR_RESOLVED then resolved(monitor, row.group_key, payload)
        when IntegrationNotification::MONITOR_MATCHED then matched(monitor, payload)
        else raise ArgumentError, "Unknown Monitor notification kind: #{row.kind.inspect}"
        end
      end

      def about(monitor)
        {
          "id" => monitor.id, "name" => monitor.name, "language" => monitor.language, "query" => monitor.query,
          "range_minutes" => monitor.range_minutes, "project" => monitor.project.name,
          "project_slug" => monitor.project.slug, "organization_slug" => monitor.organization.slug,
        }
      end

      def dedup_key(monitor_id, group_key, max_bytes: nil)
        base = "solid-trace-monitor-#{monitor_id}"
        return base if group_key.blank?

        key = "#{base}-#{group_key}"
        fits = key.length <= MAX_DEDUP_KEY && (max_bytes.nil? || key.bytesize <= max_bytes)
        fits ? key : "#{base}-#{Digest::SHA256.hexdigest(group_key)}"
      end

      def matched_dedup_key(monitor_id)
        "solid-trace-monitor-#{monitor_id}-matched"
      end

      def group_text(group_key)
        MonitorState.group_of(group_key).map { |name, value| "#{name}=#{value.nil? ? 'null' : value}" }.join(", ")
      end

      def number(value)
        return "no data" if value.nil?

        value = value.to_f
        value == value.round ? value.round.to_s : value.round(4).to_s
      end

      def reading_text(value, baseline)
        return number(value) if value.nil? || baseline.nil?

        "#{number(value)} (baseline #{number(baseline)}, #{change_text(value, baseline)})"
      end

      def change_text(value, baseline)
        change = LogMonitor.change(value, baseline)
        from_zero_text(change) || "#{'+' if change.positive?}#{number(change.round(1))}%"
      end

      def from_zero_text(change)
        "#{change.positive? ? 'up' : 'down'} from 0" if change.infinite?
      end

      private

      def firing(monitor, group_key, payload)
        range = range_text(monitor, payload)
        text = if payload["value"].nil?
          "No data over the last #{range}."
        elsif change?(payload)
          "#{value_text(payload)} over the last #{range}, #{from_baseline_text(monitor, payload)}."
        else
          "#{value_text(payload)} over the last #{range}, #{threshold_text(payload)}."
        end
        threshold_message(monitor, group_key, payload, title: "Firing", text: text, severity: "error", action: "trigger")
      end

      def resolved(monitor, group_key, payload)
        range = range_text(monitor, payload)
        text = if payload["kind_changed"]
          "The Monitor was changed to match Logs, so it no longer compares a number with the threshold."
        elsif payload["compare_changed"]
          now, before = change?(payload) ? %w[value change] : %w[change value]
          "The Monitor now compares #{COMPARED.fetch(now)} instead of #{COMPARED.fetch(before)}, so its groups start again."
        elsif payload["turned_off"]
          "The Monitor was turned off, so it no longer checks the threshold."
        elsif payload["deleted"]
          "The Monitor was deleted, so it no longer checks the threshold."
        elsif payload["unlinked"]
          "This Integration was unlinked from the Monitor, so it hears no more about it."
        elsif payload["no_data"] && payload["value"].nil?
          "There is data again over the last #{range}."
        elsif payload["no_data"]
          reading = value_text(payload)
          reading += ", #{from_baseline_text(monitor, payload)}" if change?(payload)
          "There is data again over the last #{range}: #{reading}, not #{threshold_text(payload)}."
        elsif payload["value"].nil?
          "No rows#{' for this group' if group_key.present?} over the last #{range}, so it is back to ok."
        elsif change?(payload)
          "#{value_text(payload)} over the last #{range}, #{from_baseline_text(monitor, payload)}, " \
            "no longer #{threshold_text(payload)}."
        else
          "#{value_text(payload)} over the last #{range}, no longer #{threshold_text(payload)}."
        end
        threshold_message(monitor, group_key, payload, title: "Resolved", text: text, severity: "info", action: "resolve")
      end

      def change?(payload)
        payload["compare"] == "change"
      end

      def from_baseline_text(monitor, payload)
        value, baseline = payload["value"].to_f, payload["baseline"].to_f
        change = LogMonitor.change(value, baseline)
        from = "from #{number(baseline)}"
        how = if change.zero? then "no change #{from}"
        elsif change.finite? then "#{change.positive? ? 'up' : 'down'} #{number(change.abs.round(1))}% #{from}"
        else from_zero_text(change)
        end
        "#{how} #{baseline_range_text(monitor, payload)}"
      end

      def baseline_range_text(monitor, payload)
        BASELINE_WORDS.fetch(payload["baseline_setting"]) { "the #{range_text(monitor, payload)} before" }
      end

      def value_text(payload)
        "#{payload['column'] || 'the value'} was #{number(payload['value'])}"
      end

      def threshold_text(payload)
        threshold = number(payload["threshold"])
        if change?(payload)
          "#{CHANGE_WORDS.fetch(payload['operator'], 'a change')} of #{threshold}% or more"
        else
          "#{OPERATOR_WORDS.fetch(payload['operator'], payload['operator'])} the threshold of #{threshold}"
        end
      end

      def range_text(monitor, payload)
        from, to = payload.values_at("from", "to").map { |value| Time.iso8601(value.to_s) rescue nil }
        span(from && to ? ((to - from) / 60).round : monitor["range_minutes"].to_i)
      end

      def threshold_message(monitor, group_key, payload, title:, text:, severity:, action:)
        group = group_text(group_key)
        fields = [ [ "Project", monitor["project"] ] ]
        fields << [ "Group", group ] if group.present?
        fields << [ "Value", number(payload["value"]) ]
        if change?(payload)
          fields << [ "Baseline", number(payload["baseline"]) ]
          known = !payload["value"].nil? && !payload["baseline"].nil?
          fields << [ "Change", known ? change_text(payload["value"].to_f, payload["baseline"].to_f) : "no data" ]
          fields << [ "Threshold", "#{payload['operator']} #{number(payload['threshold'])}%" ]
        else
          fields << [ "Threshold", "#{payload['operator']} #{number(payload['threshold'])}" ]
        end
        fields << [ "Range", "last #{range_text(monitor, payload)}" ]
        baseline_link = explorer_url(monitor, payload["baseline_from"], payload["baseline_to"]) if payload["baseline_from"]

        Message.new(
          title: [ "#{title}: #{monitor['name']}", group.presence && "(#{group})" ].compact.join(" "),
          text: text,
          fields: fields,
          lines: [],
          link: explorer_url(monitor, payload["from"], payload["to"]),
          baseline_link: baseline_link,
          severity: severity,
          dedup_key: dedup_key(monitor["id"], group_key),
          action: action
        )
      end

      def matched(monitor, payload)
        logs = Array(payload["logs"])
        total = payload["total"].to_i
        lines = logs.map { |log| log_line(log) }

        text = "#{total} #{'Log'.pluralize(total)} matched since the last run."
        if payload["logs_skipped_at"].present?
          text += " Some Logs were not checked: runs timed out #{MonitorEvaluation::TIMEOUTS_BEFORE_SKIPPING} " \
            "times in a row, so the Monitor started again from the Logs ingested at #{time(payload['logs_skipped_at'])}."
        end

        Message.new(
          title: "#{monitor['name']}: #{total} #{'Log'.pluralize(total)} matched",
          text: text,
          fields: [ [ "Project", monitor["project"] ], [ "Matched", total.to_s ] ],
          lines: lines,
          more: [ total - logs.size, 0 ].max,
          link: explorer_url(monitor, payload["from"], payload["to"]),
          severity: "warning",
          dedup_key: matched_dedup_key(monitor["id"]),
          action: "trigger"
        )
      end

      def log_line(log)
        message = log["message"].to_s.squish.truncate(MAX_LOG_LINE)
        [ time(log["time"]), log["level"]&.upcase, log["service"], message ].compact_blank.join(" ")
      end

      def time(value)
        Time.iso8601(value.to_s).utc.strftime("%Y-%m-%d %H:%M:%S UTC")
      rescue ArgumentError
        value.to_s
      end

      def span(minutes)
        if (minutes % 1440).zero? then "#{minutes / 1440} #{'day'.pluralize(minutes / 1440)}"
        elsif (minutes % 60).zero? then "#{minutes / 60} #{'hour'.pluralize(minutes / 60)}"
        else "#{minutes} #{'minute'.pluralize(minutes)}"
        end
      end

      def explorer_url(monitor, from, to)
        text = monitor["language"] == "sql" ? { mode: "sql", sql: monitor["query"] } : { mode: "query", q: monitor["query"] }
        params = { org_slug: monitor["organization_slug"], **PublicUrls.link_options, **text }
        params.merge!(from: from, to: to) if from.present? && to.present?
        Rails.application.routes.url_helpers.project_logs_url(monitor["project_slug"], **params)
      end
    end
  end
end

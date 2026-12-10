# frozen_string_literal: true

module IntegrationNotification
  ISSUE_CREATED = "issue_created"
  THRESHOLD_REACHED = "threshold_reached"
  ASSIGNMENT_CHANGED = "assignment_changed"
  MONITOR_FIRING = "monitor_firing"
  MONITOR_RESOLVED = "monitor_resolved"
  MONITOR_MATCHED = "monitor_matched"
  MONITOR_KINDS = [ MONITOR_FIRING, MONITOR_RESOLVED, MONITOR_MATCHED ].freeze
  MONITORS_NOT_RUNNING = "monitors_not_running"
  MONITORS_RUNNING_AGAIN = "monitors_running_again"
  MONITOR_STATUS_KINDS = [ MONITORS_NOT_RUNNING, MONITORS_RUNNING_AGAIN ].freeze
  MESSAGE_KINDS = (MONITOR_KINDS + MONITOR_STATUS_KINDS).freeze

  NOT_RUNNING_AFTER = 2.minutes
  UNDELIVERED_LOOKBACK = 1.day
  NEVER_TOLD = "Never told that these Monitors were not running"

  INITIAL_DELAY = 10.seconds

  ROWS_PER_WRITE = 1_000

  RATE_LIMIT_WINDOW = 1.minute

  RULES = {
    issue_received_event: {
      ISSUE_CREATED => ->(integration, _issue, context) {
        context[:newly_created] && integration.notify_on_new_issue
      },
    },
    event_threshold_check: {
      THRESHOLD_REACHED => ->(integration, issue, _context) {
        integration.notify_on_event_threshold && event_threshold_reached?(integration, issue)
      },
    },
    issue_assignment_changed: {
      ASSIGNMENT_CHANGED => ->(integration, _issue, _context) { integration.notify_on_assignment },
    },
  }.freeze

  BATCHED_KINDS = [ ISSUE_CREATED ].freeze

  ADAPTERS = {
    "slack" => "Notifiers::SlackNotifier",
    "pagerduty" => "Notifiers::PagerdutyNotifier",
    "email" => "Notifiers::EmailNotifier",
    "factory" => "Notifiers::FactoryNotifier",
  }.freeze

  class << self
    def issue_received_event(issue, newly_created:)
      apply_rules(:issue_received_event, issue, newly_created: newly_created)
    end

    def check_event_threshold(issue)
      apply_rules(:event_threshold_check, issue)
    end

    def issue_assignment_changed(issue, previous_assignee_id:, new_assignee_id:)
      apply_rules(
        :issue_assignment_changed,
        issue,
        previous_assignee_id: previous_assignee_id,
        new_assignee_id: new_assignee_id
      )
    end

    def monitor_changed(monitor, kind:, group_key:, payload:, integrations: monitor.integrations)
      schedule_ticks(monitor_changes(monitor, [ [ kind, group_key, payload ] ], integrations: integrations))
    end

    def monitor_changes(monitor, changes, integrations: monitor.integrations)
      unknown = changes.map(&:first).find { |kind| !MONITOR_KINDS.include?(kind) }
      raise ArgumentError, "Unknown Monitor notification kind: #{unknown.inspect}" if unknown
      return [] if changes.empty?

      integrations = integrations.active.to_a
      about = Notifiers::MonitorMessage.about(monitor)
      now = Time.current
      rows = changes.flat_map do |kind, group_key, payload|
        payload = payload.merge("monitor" => about)
        integrations.map do |integration|
          { integration_id: integration.id, monitor_id: monitor.id, group_key: group_key, kind: kind,
            payload: payload, status: :pending, created_at: now, updated_at: now }
        end
      end
      rows.each_slice(ROWS_PER_WRITE) { |slice| Notification.insert_all!(slice) }
      integrations
    end

    def schedule_ticks(integrations)
      integrations.uniq.each { |integration| schedule_tick(integration, wait: INITIAL_DELAY) }
    end

    def monitor_status(organization, now = Time.current)
      integration = ApplicationRecord.transaction do
        current = Integration.find_by(id: Organization.where(id: organization.id).select(:monitor_status_integration_id))
        next current if current && !current.active

        tell_monitor_status(organization, current, now) if current
        forget_other_marks(organization.monitors, current)
        current
      end
      return unless integration&.active

      schedule_ticks([ integration ]) if Notification.deliverable.where(integration: integration, kind: MONITOR_STATUS_KINDS).exists?
    end

    def monitor_deleted(monitor)
      organization = monitor.organization
      integration = organization.monitor_status_integration
      return unless integration&.active

      told = organization.monitors.where(not_running_told_integration_id: integration.id)
      return unless told.exists?(id: monitor.id) && !told.where.not(id: monitor.id).exists?

      enabled = organization.monitors.enabled.where.not(id: monitor.id).count
      status_row(integration, MONITORS_RUNNING_AGAIN, Notifiers::MonitorStatusMessage.facts(organization,
        enabled: enabled, all: false, monitors: [ listed(monitor, left: Notifiers::MonitorStatusMessage::DELETED) ]))
      schedule_ticks([ integration ])
    end

    def deliver_pending(integration_id)
      row_ids = Notification.pending_for(integration_id, Time.current).pluck(:id)
      return if row_ids.empty?

      integration = Integration.find_by(id: integration_id)
      return Notification.mark_rows(row_ids, :skipped, "Integration missing") if integration.nil?
      return Notification.mark_rows(row_ids, :skipped, "Integration inactive") unless integration.active

      window_opens_at = rate_limit_window_opens_at(integration)
      if window_opens_at
        schedule_tick(integration, wait_until: window_opens_at)
        return
      end

      deliver_rows(integration, row_ids)

      if Notification.deliverable.where(integration: integration).exists?
        schedule_tick(integration, wait: RATE_LIMIT_WINDOW)
      end
    end

    private

    def apply_rules(trigger, issue, **context)
      due = []
      issue.project.organization.integrations.active.find_each do |integration|
        RULES.fetch(trigger).each do |kind, applies|
          due << [ integration, kind ] if applies.call(integration, issue, context)
        end
      rescue EventStore::Unavailable
        raise
      rescue StandardError => e
        Rails.logger.error("Integration notification rules failed for #{integration.provider}: #{e.message}")
      end

      due.each do |integration, kind|
        record(integration, kind, issue, context)
      rescue StandardError => e
        Rails.logger.error("Integration notification failed for #{integration.provider}: #{e.message}")
      end
    end

    def record(integration, kind, issue, context)
      Notification.enqueue!(
        integration: integration,
        issue: issue,
        kind: kind,
        payload: context.except(:newly_created).stringify_keys
      )
      schedule_tick(integration, wait: INITIAL_DELAY)
    end

    def tell_monitor_status(organization, integration, now)
      monitors = organization.monitors
      forget_undelivered(integration, monitors)
      told = monitors.where(not_running_told_integration_id: integration.id)
      # where.not leaves out NULL, so the Monitors told to none are asked for apart.
      untold = monitors.where(not_running_told_integration_id: nil)
        .or(monitors.where.not(not_running_told_integration_id: integration.id))
      stopped = untold.enabled.where(not_running_since: ..(now - NOT_RUNNING_AFTER))
        .includes(:project).order(:not_running_since, :id).to_a
      back = told.where(not_running_since: nil).or(told.where.not(disabled_at: nil)).includes(:project).order(:name, :id).to_a

      LogMonitor.where(id: stopped.map(&:id)).update_all(not_running_told_integration_id: integration.id)
      LogMonitor.where(id: back.map(&:id)).update_all(not_running_told_integration_id: nil)
      LogMonitor.where(id: back.map(&:id)).where.not(disabled_at: nil).update_all(not_running_since: nil)
      enabled = monitors.enabled.count

      if stopped.any?
        status_row(integration, MONITORS_NOT_RUNNING, Notifiers::MonitorStatusMessage.facts(organization,
          enabled: enabled, all: enabled > 1 && stopped.size == enabled,
          monitors: stopped.map { |monitor| listed(monitor, not_running: true) }))
      end
      if back.any?
        left = Notifiers::MonitorStatusMessage::TURNED_OFF
        status_row(integration, MONITORS_RUNNING_AGAIN, Notifiers::MonitorStatusMessage.facts(organization,
          enabled: enabled, all: enabled > 1 && back.size == enabled && back.all?(&:enabled?),
          still_not_running: monitors.enabled.where(not_running_told_integration_id: integration.id).count,
          monitors: back.map { |monitor| listed(monitor, left: (left unless monitor.enabled?)) }))
      end
    end

    def forget_undelivered(integration, monitors)
      told = monitors.where(not_running_told_integration_id: integration.id).pluck(:id)
      return if told.empty?

      rows = Notification.where(integration: integration, kind: MONITORS_NOT_RUNNING,
        created_at: UNDELIVERED_LOOKBACK.ago..).order(:created_at, :id).to_a
      undelivered = Notification.undelivered.where(id: rows.map(&:id)).pluck(:id).to_set
      newest = {}
      rows.each { |row| Notifiers::MonitorStatusMessage.read(row.payload).monitors.each { |m| newest[m.id] = row.id } }
      lost = told.select { |id| undelivered.include?(newest[id]) }
      LogMonitor.where(id: lost).update_all(not_running_told_integration_id: nil) if lost.any?
    end

    def forget_other_marks(monitors, integration)
      others = monitors.where.not(not_running_told_integration_id: nil)
      others = others.where.not(not_running_told_integration_id: integration.id) if integration
      others.where.not(disabled_at: nil).update_all(not_running_since: nil, not_running_told_integration_id: nil)
      others.update_all(not_running_told_integration_id: nil)
    end

    def status_row(integration, kind, facts)
      Notification.create!(integration: integration, kind: kind, payload: Notifiers::MonitorStatusMessage.payload(facts),
        status: :pending)
    end

    def listed(monitor, not_running: false, left: nil)
      facts = { id: monitor.id, name: monitor.name, project: monitor.project.name, left: left }
      if not_running
        held = monitor.runs.first&.held_reason if monitor.last_error.blank?
        facts.merge!(since: monitor.not_running_since.utc.iso8601, error: monitor.last_error.presence || (held && "Held: #{held}"))
      end
      Notifiers::MonitorStatusMessage::Listed.new(**facts)
    end

    def schedule_tick(integration, **timing)
      IntegrationNotificationProcessorJob.set(**timing).perform_later(integration.id)
    end

    def rate_limit_window_opens_at(integration)
      last_sent_at = Notification.where(integration: integration, status: :sent).maximum(:sent_at)
      return unless last_sent_at

      opens_at = last_sent_at + RATE_LIMIT_WINDOW
      opens_at if Time.current < opens_at
    end

    def deliver_rows(integration, row_ids)
      deliver_issue_rows(integration, row_ids)
      deliver_monitor_rows(integration, row_ids)
    end

    def deliver_issue_rows(integration, row_ids)
      rows = Notification.where(id: row_ids).where.not(issue_id: nil).includes(issue: { project: :organization })
        .order(:created_at).to_a

      rows_without_issue, rows = rows.partition { |row| row.issue.nil? }
      Notification.mark_rows(rows_without_issue.map(&:id), :skipped, "Issue missing") if rows_without_issue.any?
      Notification.mark_rows(rows.map(&:id), :processing)

      rows.group_by(&:kind).each do |kind, kind_rows|
        if BATCHED_KINDS.include?(kind) && !integration.factory?
          deliver_message(integration, kind, kind_rows, kind_rows.map(&:issue))
        else
          kind_rows.each { |row| deliver_message(integration, kind, [ row ], [ row.issue ], row.payload) }
        end
      end
    end

    def deliver_monitor_rows(integration, row_ids)
      rows = Notification.where(id: row_ids, issue_id: nil)
        .includes(monitor: [ :organization, :project ]).order(:created_at, :id).to_a

      rows_without_monitor, rows = rows.partition do |row|
        MONITOR_STATUS_KINDS.exclude?(row.kind) && row.monitor.nil? && row.payload&.dig("monitor").nil?
      end
      Notification.mark_rows(rows_without_monitor.map(&:id), :skipped, "Monitor missing") if rows_without_monitor.any?

      rows.group_by { |row| [ row.monitor_id, row.group_key ] }.each_value do |chain|
        chain.each do |row|
          next Notification.mark_rows([ row.id ], :skipped, NEVER_TOLD) if never_told?(integration, row)

          Notification.mark_rows([ row.id ], :processing)
          break unless deliver_monitor_message(integration, row)
        end
      end
    end

    def never_told?(integration, row)
      return false unless row.kind == MONITORS_RUNNING_AGAIN

      ids = Notifiers::MonitorStatusMessage.read(row.payload).monitors.map(&:id)
      earlier = Notification.where(integration: integration, kind: MONITORS_NOT_RUNNING,
        created_at: UNDELIVERED_LOOKBACK.ago..).where(id: ...row.id).order(:id).to_a
      newest = {}
      earlier.each { |r| Notifiers::MonitorStatusMessage.read(r.payload).monitors.each { |m| newest[m.id] = r.id } }
      undelivered = Notification.undelivered.where(id: newest.values).pluck(:id).to_set
      ids.any? && ids.all? { |id| undelivered.include?(newest[id]) }
    end

    def deliver_monitor_message(integration, row)
      message = if MONITOR_STATUS_KINDS.include?(row.kind)
        Notifiers::MonitorStatusMessage.build(row)
      else
        Notifiers::MonitorMessage.build(row)
      end
      adapter_for(integration).new(integration, kind: row.kind, message: message, **row_of(integration, [ row ])).call
      Notification.mark_rows([ row.id ], :sent)
      true
    rescue Notifiers::NotConfigured, Notifiers::Skipped => e
      Notification.mark_rows([ row.id ], :skipped, e.message)
      true
    rescue Notifiers::Refused => e
      Notification.mark_rows([ row.id ], :refused, e.message)
      true
    rescue StandardError => e
      Rails.logger.warn("Integration notification to #{integration.provider} failed: #{e.message}")
      Notification.mark_rows([ row.id ], :failed, e.message)
      false
    end

    def deliver_message(integration, kind, rows, issues, payload = {})
      row_ids = rows.map(&:id)
      adapter_for(integration).new(integration, kind: kind, issues: issues, **assignee_names(issues.first, payload),
                                   **row_of(integration, rows)).call
      Notification.mark_rows(row_ids, :sent)
    rescue Notifiers::NotConfigured, Notifiers::Skipped => e
      Notification.mark_rows(row_ids, :skipped, e.message)
    rescue Notifiers::Refused => e
      Notification.mark_rows(row_ids, :refused, e.message)
    rescue StandardError => e
      Rails.logger.warn("Integration notification to #{integration.provider} failed: #{e.message}")
      Notification.mark_rows(row_ids, :failed, e.message)
    end

    def adapter_for(integration)
      ADAPTERS.fetch(integration.provider).constantize
    end

    def row_of(integration, rows)
      integration.factory? ? { notification: rows.sole } : {}
    end

    def assignee_names(issue, context)
      context = context.symbolize_keys
      return {} unless context.key?(:previous_assignee_id) || context.key?(:new_assignee_id)

      members = issue.project.organization.all_organization_users
      {
        previous_assignee_name: member_name(members, context[:previous_assignee_id]),
        new_assignee_name: member_name(members, context[:new_assignee_id]),
      }
    end

    def member_name(members, organization_user_id)
      return unless organization_user_id

      members.find_by(id: organization_user_id)&.user&.name
    end

    def event_threshold_reached?(integration, issue)
      window_start = integration.time_window_minutes.minutes.ago
      return false if threshold_reached_since?(integration, issue, window_start)

      issue.events.newer_than(window_start).count! >= integration.event_threshold
    end

    def threshold_reached_since?(integration, issue, window_start)
      Notification.exists?(integration: integration, issue: issue, kind: THRESHOLD_REACHED, created_at: window_start..)
    end
  end
end

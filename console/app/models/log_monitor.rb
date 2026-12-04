# frozen_string_literal: true

# The class is LogMonitor because Ruby's standard library already has a
# Monitor; its model name, table and foreign keys are Monitor's.
class LogMonitor < ApplicationRecord
  self.table_name = "monitors"

  OPERATORS = %w[> >= < <=].freeze
  CHANGE_OPERATORS = %w[rises falls changes].freeze
  BASELINES = %w[previous day week].freeze
  BASELINE_OFFSETS = { "day" => 1.day, "week" => 1.week }.freeze
  MAX_INTERVAL_MINUTES = 24 * 60
  MAX_RANGE_MINUTES = 7 * 24 * 60
  SCHEDULE_SLACK = 30.seconds
  RUN_TIMEOUT_SECONDS = 30
  SQL_READ_TIMEOUT_SECONDS = 10
  SQL_QUERIES_OFF = "SQL queries are off on this install"
  MAX_TEXT_LENGTH = 20_000
  PROCESSING_LAG = 60.seconds
  HOLD_MEANS_NOT_RUNNING_AFTER = 10.minutes

  def self.model_name
    @model_name ||= ActiveModel::Name.new(self, nil, "Monitor")
  end

  enum :kind, { threshold: "threshold", match: "match" }, prefix: true, validate: true
  enum :compare, { value: "value", change: "change" }, prefix: true, validate: true
  enum :language, { query: "query", sql: "sql" }, prefix: true, validate: true

  belongs_to :organization
  belongs_to :project
  has_many :monitor_integrations, foreign_key: :monitor_id, inverse_of: :monitor, dependent: :delete_all
  has_many :integrations, through: :monitor_integrations, dependent: :destroy
  has_many :states, class_name: "MonitorState", foreign_key: :monitor_id, inverse_of: :monitor, dependent: :delete_all
  has_many :runs, -> { order(ran_at: :desc, id: :desc) }, class_name: "MonitorRun", foreign_key: :monitor_id,
    inverse_of: :monitor, dependent: :delete_all

  scope :enabled, -> { where(disabled_at: nil) }
  scope :due, ->(now) { enabled.where(next_run_at: nil).or(enabled.where(next_run_at: ..(now + SCHEDULE_SLACK))) }

  validates :name, presence: true, length: { maximum: 200 }
  validates :query, presence: true, length: { maximum: MAX_TEXT_LENGTH }, unless: :language_sql?
  validate :sql_given, if: :language_sql?
  validate :sql_for_threshold_only, if: :language_sql?
  validates :interval_minutes, numericality: { only_integer: true, in: 1..MAX_INTERVAL_MINUTES }
  validates :range_minutes, numericality: { only_integer: true, in: 1..MAX_RANGE_MINUTES }
  validates :operator, inclusion: { in: OPERATORS, message: "must be >, >=, < or <=" }, if: :compares_the_value?
  validates :threshold, numericality: true, if: :compares_the_value?
  validates :operator, inclusion: { in: CHANGE_OPERATORS, message: "must be rises, falls or changes" }, if: :compares_the_change?
  validates :threshold, numericality: { greater_than: 0, message: "must be a percent greater than 0" }, if: :compares_the_change?
  validates :baseline, inclusion: { in: BASELINES, message: "must be previous, day or week" }, if: :compares_the_change?
  validates :minimum, numericality: { greater_than: 0 }, allow_nil: true, if: :compares_the_change?
  validate :baseline_apart_from_the_range, if: :compares_the_change?
  validate :baseline_within_retention, if: :baseline_check_needed?
  validate :project_of_the_organization

  before_validation :forget_the_baseline, unless: :compares_the_change?
  validate :query_runs_as_its_kind, if: :query_check_needed?

  before_save :run_at_the_next_tick, if: :schedule_changed?
  before_save :forget_the_hold, if: :hold_out_of_date?
  before_save :forget_not_running, if: :not_running_out_of_date?
  after_update :resolve_groups_on_change, if: :stopped_checking_the_threshold?
  before_destroy :resolve_groups_on_delete, prepend: true
  before_destroy :tell_monitor_status_on_delete

  RULE_FIELDS = %i[compare operator threshold baseline minimum].freeze

  def rule_problems
    valid?(:preview)
    fields = threshold.nil? ? RULE_FIELDS - [ :threshold ] : RULE_FIELDS
    fields.flat_map { |field| errors.full_messages_for(field) }
  end

  def enabled?
    disabled_at.nil?
  end

  # Validating may check the Query with EventStore, which can take as long
  # as a run, so it happens before the transaction opens: on SQLite a write
  # transaction holds the database's write lock, and every other writer
  # would wait on EventStore too.
  def save_with(attributes, integration_ids: nil)
    linked = organization_integrations(integration_ids) unless integration_ids.nil?
    assign_attributes(attributes)
    if linked == :foreign
      errors.add(:integrations, "must belong to the Monitor's Organization")
      return false
    end
    return false unless valid?

    LogMonitor.transaction do
      next false unless save(validate: false)

      self.integrations = linked unless linked.nil?
      true
    end
  end

  def text_name
    language_sql? ? "SQL" : "Query"
  end

  def text_attribute
    language_sql? ? :sql : :query
  end

  def due?(now)
    enabled? && (next_run_at.nil? || next_run_at <= now + SCHEDULE_SLACK)
  end

  def compares_the_change?
    kind_threshold? && compare_change?
  end

  def compares_the_value?
    kind_threshold? && !compare_change?
  end

  def breached?(value, baseline = nil)
    return value.public_send(operator, threshold) unless compares_the_change?
    return false if below_minimum?(value, baseline)

    change = LogMonitor.change(value, baseline)
    case operator
    when "rises" then change >= threshold
    when "falls" then change <= -threshold
    else change.abs >= threshold
    end
  end

  def below_minimum?(value, baseline)
    compares_the_change? && !minimum.nil? && [ value.abs, baseline.abs ].max < minimum
  end

  def self.change(value, baseline)
    return (value <=> 0) * Float::INFINITY if baseline.zero? && !value.zero?
    return 0.0 if baseline.zero?

    (value - baseline).fdiv(baseline.abs) * 100
  end

  def self.change_fact(value, baseline)
    return if value.nil? || baseline.nil?

    change = change(value, baseline)
    change if change.finite?
  end

  def worse(a, b)
    case operator
    when "<", "<=", "falls" then [ a, b ].min
    when "changes" then [ a, b ].max_by(&:abs)
    else [ a, b ].max
    end
  end

  def window(now, range_minutes: self.range_minutes)
    to = now - PROCESSING_LAG
    [ to - range_minutes.minutes, to ]
  end

  def baseline_window(now, range_minutes: self.range_minutes, baseline: self.baseline)
    offset = baseline_offset(range_minutes: range_minutes, baseline: baseline)
    window(now, range_minutes: range_minutes).map { |at| at - offset }
  end

  def baseline_offset(range_minutes: self.range_minutes, baseline: self.baseline)
    BASELINE_OFFSETS.fetch(baseline) { range_minutes.minutes }
  end

  def baseline_past_retention
    retention = project.log_retention_days || InstanceSetting.current.default_log_retention_days
    reach = range_minutes.minutes + baseline_offset
    return if reach <= retention.days

    "reaches #{LogMonitor.duration_text(reach)} back, past the Project's Log Retention of " \
      "#{retention} #{'day'.pluralize(retention)}, so it would have no Logs to compare with: choose a nearer " \
      "Baseline or a shorter range, or keep the Project's Logs longer"
  end

  def self.duration_text(duration)
    minutes = (duration / 60).round
    parts = { "day" => minutes / 1440, "hour" => minutes % 1440 / 60, "minute" => minutes % 60 }
    parts.filter_map { |unit, n| "#{n} #{unit.pluralize(n)}" if n.positive? }.to_sentence
  end

  def arm?
    kind_match? && (new_record? || ingest_cursor.nil? || will_save_change_to_project_id? ||
      will_save_change_to_kind? || turned_on?)
  end

  def arm(cursor, now)
    self.ingest_cursor = cursor
    self.ingest_cursor_at = now
    self.timeouts_in_a_row = 0
  end

  def resolve_groups_for(integration)
    send_resolved("unlinked", integrations: Integration.where(id: integration.id))
  end

  private

  def organization_integrations(ids)
    ids = ids.map(&:to_i).uniq
    found = organization.integrations.where(id: ids).to_a
    found.size == ids.size ? found : :foreign
  end

  def project_of_the_organization
    return unless project && organization

    errors.add(:project, "must belong to the Monitor's Organization") unless project.organization_id == organization_id
  end

  def query_check_needed?
    return false if validation_context == :preview
    return false if errors.include?(:query) || errors.include?(:sql) || errors.include?(:project) || project.nil? || kind.nil?

    new_record? || will_save_change_to_query? || will_save_change_to_language? || will_save_change_to_kind? ||
      will_save_change_to_project_id? || (kind_threshold? && will_save_change_to_range_minutes?) || turned_on?
  end

  def sql_given
    if query.blank? then errors.add(:sql, :blank)
    elsif query.length > MAX_TEXT_LENGTH then errors.add(:sql, :too_long, count: MAX_TEXT_LENGTH)
    end
  end

  def sql_for_threshold_only
    errors.add(:sql, "is for Threshold monitors only") if kind_match?
  end

  def baseline_apart_from_the_range
    return unless baseline == "day" && range_minutes.is_a?(Integer) && range_minutes > 1440

    errors.add(:baseline, "can't be 1 day earlier with a range over 1 day, as the two ranges would overlap: " \
      "choose 1 week earlier, or a range of at most 1 day")
  end

  def baseline_check_needed?
    return false unless compares_the_change? && project && BASELINES.include?(baseline)
    return false unless range_minutes.is_a?(Integer) && errors.exclude?(:range_minutes)

    new_record? || will_save_change_to_baseline? || will_save_change_to_range_minutes? ||
      will_save_change_to_compare? || will_save_change_to_kind? || will_save_change_to_project_id? || turned_on?
  end

  def baseline_within_retention
    problem = baseline_past_retention
    errors.add(:baseline, problem) if problem
  end

  def query_runs_as_its_kind
    MonitorQueryCheck.call(self)
  end

  def turned_on?
    persisted? && will_save_change_to_disabled_at? && disabled_at.nil?
  end

  def schedule_changed?
    will_save_change_to_interval_minutes? || turned_on?
  end

  def run_at_the_next_tick
    self.next_run_at = nil
  end

  def hold_out_of_date?
    will_save_change_to_disabled_at? || will_save_change_to_project_id? || will_save_change_to_query? ||
      will_save_change_to_language? || will_save_change_to_kind?
  end

  def forget_the_hold
    self.held_since = nil
  end

  def not_running_out_of_date?
    will_save_change_to_disabled_at? && not_running_told_integration_id.nil?
  end

  def forget_not_running
    self.not_running_since = nil
  end

  def tell_monitor_status_on_delete
    IntegrationNotification.monitor_deleted(self)
  end

  def forget_the_baseline
    self.baseline = nil
    self.minimum = nil
    self.compare = "value" if kind_match?
  end

  def stopped_checking_the_threshold?
    no_longer_a_threshold_monitor? || turned_off? || switched_compare?
  end

  def switched_compare?
    kind_threshold? && saved_change_to_compare?
  end

  def no_longer_a_threshold_monitor?
    saved_change_to_kind? && kind_before_last_save == "threshold"
  end

  def turned_off?
    saved_change_to_disabled_at? && disabled_at_before_last_save.nil?
  end

  def resolve_groups_on_change
    reason = if no_longer_a_threshold_monitor? then "kind_changed"
    elsif turned_off? then "turned_off"
    else "compare_changed"
    end
    resolve_groups(reason, was: saved_changes.transform_values(&:first))
  end

  def resolve_groups_on_delete
    resolve_groups("deleted")
  end

  def resolve_groups(reason, was: {})
    send_resolved(reason, integrations: integrations, was: was)
    states.delete_all
  end

  def send_resolved(reason, integrations:, was: {})
    was = attributes.merge(was)
    change = was["compare"] == "change"
    facts = { "operator" => was["operator"], "threshold" => was["threshold"], reason => true }
    facts.merge!("compare" => "change", "baseline_setting" => was["baseline"]).merge!(last_ranges(was)) if change
    changes = states.reload.select(&:status_firing?).map do |state|
      payload = facts.merge("value" => state.last_value)
      if change
        payload.merge!("baseline" => state.last_baseline,
          "change" => LogMonitor.change_fact(state.last_value, state.last_baseline))
      end
      [ IntegrationNotification::MONITOR_RESOLVED, state.group_key, payload ]
    end
    IntegrationNotification.schedule_ticks(IntegrationNotification.monitor_changes(self, changes, integrations: integrations))
  end

  def last_ranges(was)
    ran_at = runs.where(status: "ok").pick(:ran_at)
    return {} unless ran_at && ran_at >= was["updated_at"]

    now = window(ran_at, range_minutes: was["range_minutes"])
    before = baseline_window(ran_at, range_minutes: was["range_minutes"], baseline: was["baseline"])
    %w[from to baseline_from baseline_to].zip([ *now, *before ].map { |at| at.utc.iso8601 }).to_h
  end
end

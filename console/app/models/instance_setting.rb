# frozen_string_literal: true

class InstanceSetting < ApplicationRecord
  ID = 1

  EDITABLE = %i[sql_queries_enabled default_log_retention_days default_trace_retention_days log_all_reads
                log_mcp_reads send_console_issues trace_console logs_text_match_budget_mb logs_read_threads
                local_cache_hours console_url ingest_url dispatcher_url dispatcher_webhook_url
                redaction_patterns].freeze

  REDACTION_DEFAULTS = "Anthropic API keys and Claude OAuth tokens (sk-ant-…), Bitbucket access tokens and app " \
                       "passwords, and Atlassian API tokens"

  SQL_QUERIES_DESCRIPTION = <<~TEXT
    SQL queries let every member of every Organization run ClickHouse SQL from the Logs explorer and the MCP server.
    Each runs as its Project's read-only database user, which sees only that Project's logs, events and spans tables.
    The database refuses the rest: other Projects, other tables, system tables, files, URLs, the bucket and any change.
    A query stops after 10 seconds or 1 GiB of memory, and can't raise its limits.
    So turning them on lets any member:
      - read every Log, Event and Span of their own Organization's Projects
      - slow ingest down for up to 10 seconds a query
    They are on by default. Turn them off if you don't trust every member of every Organization not to slow the install down.
  TEXT

  belongs_to :meta_organization, class_name: "Organization", optional: true

  encrypts :smtp_password

  validates :sql_queries_enabled, inclusion: { in: [ true, false ] }
  validates :sign_up_open, inclusion: { in: [ true, false ] }
  validates :log_all_reads, inclusion: { in: [ true, false ] }
  validates :log_mcp_reads, inclusion: { in: [ true, false ] }
  validates :send_console_issues, inclusion: { in: [ true, false ] }
  validates :trace_console, inclusion: { in: [ true, false ] }
  validates :default_log_retention_days, numericality: { only_integer: true, greater_than: 0 }
  validates :default_trace_retention_days, numericality: { only_integer: true, greater_than: 0 }
  validates :logs_text_match_budget_mb, numericality: { only_integer: true, greater_than_or_equal_to: 0 }
  # ClickHouse's max_threads for each tagged Log read; 0 sets none, so
  # ClickHouse's default of one per CPU core applies. EventStore reads it on
  # each request that reads Logs (event_store/handler/logs_budget.go), and
  # takes a value out of this range as 0 (storage.MaxLogReadThreads).
  validates :logs_read_threads, numericality: { only_integer: true, in: 0..64 }
  validates :local_cache_hours, numericality: { only_integer: true, in: 0..720 }

  normalizes :console_url, :ingest_url, with: ->(value) { PublicUrls.clean(value) }
  validate -> { url_problem(:console_url, path: false) }, if: -> { console_url.present? }
  validate -> { url_problem(:ingest_url, path: true) }, if: -> { ingest_url.present? }
  normalizes :dispatcher_url, with: ->(value) { PublicUrls.clean(value) }
  validate -> { url_problem(:dispatcher_url, path: true) }, if: -> { dispatcher_url.present? }
  normalizes :dispatcher_webhook_url, with: ->(value) { PublicUrls.clean(value) }
  validate -> { url_problem(:dispatcher_webhook_url, path: true) }, if: -> { dispatcher_webhook_url.present? }
  validate :console_url_keeps_https_mode, on: :editable,
    if: -> { console_url.present? && will_save_change_to_console_url? && errors[:console_url].empty? }

  LOCAL_CACHE_HOURS_WARNING = "Logs older than this are read from the bucket, which is slower than local disk; " \
                              "lowering it moves more of the recent Logs there within a minute or two. Raising it " \
                              "keeps more on local disk, which counts toward the disk limit; parts already in the " \
                              "bucket stay there. ClickHouse recomputes every part's move time in the background, " \
                              "reading each part's time column from the bucket, so change it rarely."

  normalizes :redaction_patterns, apply_to_nil: true,
    with: ->(patterns) { Array(patterns).map { |p| p.to_s.chomp("\r") }.reject(&:blank?) }
  validate :redaction_patterns_pass_the_check, if: -> { will_save_change_to_redaction_patterns? && redaction_patterns.any? }

  after_save { ConsoleSentry.reset }

  normalizes :smtp_address, :smtp_username, :mail_from, with: ->(value) { value.strip.presence }
  validates :smtp_port, numericality: { only_integer: true, in: 1..65_535 }
  validates :mail_from, presence: true, if: -> { smtp_address.present? }
  validate :mail_from_is_an_address, if: -> { mail_from.present? }
  before_save -> { self.smtp_password = nil }, if: -> { smtp_username.blank? && smtp_password_saved? }

  def self.current
    find_by(id: ID) || new(id: ID)
  end

  def sign_up_allowed?
    sign_up_open? || !User.exists?
  end

  def update_editable(changes, confirm_passkeys_stop_working: false)
    assign_attributes(changes.to_h.symbolize_keys.slice(*EDITABLE))
    return false unless valid?(:editable)

    stranded = PasskeyOffer.stranded_by_change(saved: InstanceSetting.current, changed: self)
    if stranded && !confirm_passkeys_stop_working
      errors.add(:base, :passkeys_stop_working, message: stranded)
      return false
    end
    save(context: :editable)
  end

  def update_email(changes, clear_password: false)
    changes = changes.to_h.symbolize_keys.slice(:smtp_address, :smtp_port, :smtp_username, :smtp_password, :mail_from)
    changes.delete(:smtp_password) if changes[:smtp_password].blank?
    changes[:smtp_password] = nil if clear_password
    update(changes)
  end

  def email_problem
    if smtp_address.blank?
      "No SMTP host: Console sends no email"
    elsif mail_from.blank?
      "No sender: Console sends no email"
    elsif smtp_username.present? && !smtp_password_readable?
      if smtp_password_saved?
        "The SMTP password can't be read, as Console's secret changed: enter it again"
      else
        "No SMTP password for the username"
      end
    end
  end

  def email_set_up?
    email_problem.nil?
  end

  def smtp_password_saved?
    smtp_password_before_type_cast.present?
  end

  # Whether the saved password decrypts: it doesn't once SECRET_KEY_BASE has
  # changed, and then it must be entered again.
  def smtp_password_readable?
    smtp_password.present?
  rescue ActiveRecord::Encryption::Errors::Decryption
    false
  end

  # Action Mailer's SMTP settings, or nil when email isn't set up. Port 465 is
  # implicit TLS; any other port uses STARTTLS when the server offers it. Short
  # timeouts make a wrong host fail within seconds.
  def smtp_options
    return unless email_set_up?

    options = { address: smtp_address, port: smtp_port, open_timeout: 10, read_timeout: 10 }
    options.merge!(user_name: smtp_username, password: smtp_password, authentication: :plain) if smtp_username.present?
    if smtp_port == 465
      options.merge!(tls: true)
    else
      options.merge!(enable_starttls_auto: true)
    end
  end

  private

  URL_FORMATS = {
    console_url: "must be http:// or https:// and a host, with a port if needed and no path, like https://console.example.com",
    ingest_url: "must be http:// or https:// and a host, with a port and a path if needed, like https://ingest.example.com:4443",
    dispatcher_url: "must be http:// or https:// and a host, with a port and a path if needed, like http://10.0.0.5:8080",
    dispatcher_webhook_url: "must be http:// or https:// and a host, with a port and a path if needed, like " \
                            "https://factory.example.com",
  }.freeze

  def url_problem(attribute, path:)
    uri = URI.parse(self[attribute])
    return if uri.is_a?(URI::HTTP) && uri.host.present? && uri.userinfo.nil? && uri.query.nil? && uri.fragment.nil? &&
      (path || uri.path.empty?)

    errors.add(attribute, URL_FORMATS.fetch(attribute))
  rescue URI::InvalidURIError
    errors.add(attribute, URL_FORMATS.fetch(attribute))
  end

  def redaction_patterns_pass_the_check
    unless @checked_redaction_patterns == redaction_patterns
      @redaction_pattern_problems = EventStore.check_redaction_patterns(patterns: redaction_patterns)
        .fetch("errors", []).map { |problem| "#{problem["pattern"]}: #{problem["error"].to_s.chomp(".")}" }
      @checked_redaction_patterns = redaction_patterns.dup
    end
    @redaction_pattern_problems.each { |problem| errors.add(:redaction_patterns, problem) }
  rescue EventStore::Unavailable, EventStore::Rejected => e
    Rails.logger.error(e.message)
    errors.add(:redaction_patterns, "couldn't be checked, as EventStore is unavailable. Try again shortly")
  end

  def console_url_keeps_https_mode
    https = PublicUrls.https?
    return if URI.parse(console_url).scheme == (https ? "https" : "http")

    errors.add(:console_url, "must start with #{https ? "https" : "http"}://, as Console started with#{"out" unless https} " \
                             "HTTPS. HTTPS changes only with CONSOLE_URL's scheme in deploy/.env and a restart")
  end

  def mail_from_is_an_address
    addresses = Mail::AddressList.new(mail_from).addresses
    return if addresses.one? && addresses.first.local.present? && addresses.first.domain.present?

    errors.add(:mail_from, "isn't an email address, like SolidTrace <alerts@example.com>")
  rescue Mail::Field::ParseError
    errors.add(:mail_from, "isn't an email address, like SolidTrace <alerts@example.com>")
  end
end

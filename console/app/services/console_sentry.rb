# frozen_string_literal: true

module ConsoleSentry
  # The context on Sentry's scope that marks a job notifying the Meta
  # Organization. sentry-rails gives each job a scope of its own.
  CONTEXT = "console_sentry"

  HEALTH_CHECK_PATHS = %w[/up /health].freeze

  UNTRACED_JOBS = %w[EventStoreMessageProcessorJob].freeze

  SETTINGS_FOR = 10.seconds

  DEFAULTS = { send_console_issues: true, trace_console: true, meta_organization_id: nil }.freeze

  class << self
    def notifying(organization_id)
      return unless organization_id && organization_id == settings[:meta_organization_id]

      Sentry.set_context(CONTEXT, { notifies_meta_organization: true })
    end

    def browser_errors?
      Sentry.initialized? && Sentry.configuration.sending_allowed? && settings[:send_console_issues]
    end

    def send_browser_envelope(body)
      return false unless browser_errors?

      Sentry.get_current_client.transport.send_data(BrowserSourceMaps.rewrite_envelope(body))
      true
    end

    def before_send(event, _hint)
      return unless settings[:send_console_issues]
      return if event.contexts.dig(CONTEXT, :notifies_meta_organization)

      event
    end

    def traces_sample_rate(sampling_context, rate)
      return 0.0 if !settings[:trace_console] || noise?(sampling_context)
      return sampling_context[:parent_sampled] unless sampling_context[:parent_sampled].nil?

      rate
    end

    def reset
      @settings = nil
    end

    private

    def noise?(sampling_context)
      env = sampling_context[:env]
      return HEALTH_CHECK_PATHS.include?(env["PATH_INFO"]) if env

      UNTRACED_JOBS.include?(sampling_context.dig(:transaction_context, :name))
    end

    # The settings, read again once SETTINGS_FOR has passed. Sentry calls
    # before_send on its own thread, so the read is swapped in whole.
    def settings
      read = @settings
      return read[:values] if read && Time.current < read[:until]

      values = read_settings
      @settings = { values: values, until: Time.current + SETTINGS_FOR }
      values
    end

    def read_settings
      InstanceSetting.current.slice(*DEFAULTS.keys).symbolize_keys
    rescue ActiveRecord::ActiveRecordError => e
      Rails.logger.warn("ConsoleSentry couldn't read the instance settings: #{e.message}")
      DEFAULTS
    end
  end
end

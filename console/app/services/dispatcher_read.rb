# frozen_string_literal: true

# One read of Run state from an Organization's Dispatcher: the answer, or the
# state that says why there is none, with its texts for a page or a tool.
class DispatcherRead < Data.define(:state, :answer, :title, :message)
  # An older Dispatcher ignores a parameter that it does not know, so only the
  # shape of its answer shows its age: the answer has no field +needs+. A
  # version is not enough: it is "dev" or a commit in some builds.
  def self.of(user:, organization:, needs:, reader: "This page", limits: {},
    release: "#{Dispatcher::NEEDED_VERSION} or later")
    return failed("off", "The Factory is off", Dispatcher.no_url(organization)) unless Dispatcher.on?(organization)

    dispatcher = Dispatcher.new(user: user, organization: organization, limits: limits)
    answer = yield dispatcher
    return new(state: "ok", answer: answer, title: nil, message: nil) if answer.is_a?(Hash) && answer.key?(needs)
    # Dispatcher#run gives nil for a 404, also from an older Dispatcher.
    return failed("not_found", "Not found", "The Dispatcher does not have it.") if answer.nil?

    failed("upgrade", "The Dispatcher needs an upgrade",
      "The Dispatcher at #{organization.dispatcher_url} is #{version_of(dispatcher)}. " \
      "#{reader} needs #{release}.")
  rescue Dispatcher::Unavailable => e
    failed("unreachable", "Kitchen is unreachable", e.message)
  rescue Dispatcher::Refused => e
    failed("refused", "The Dispatcher refused the read", FactorySettings.message(e))
  end

  # One read of the Runs list. The default limits are those of a page.
  def self.of_runs(user:, organization:, reader: "This page", limits: Dispatcher::SHORT, limit: Dispatcher::MOST_RUN_ROWS, **query)
    of(user: user, organization: organization, needs: "more", reader: reader, limits: limits) do |dispatcher|
      dispatcher.run_rows(limit: limit, **query)
    end
  end

  def self.of_machines(user:, organization:, reader: "This page", limits: Dispatcher::SHORT)
    of(user: user, organization: organization, needs: "machines", reader: reader, limits: limits,
      release: "the release with the Machines page, or a later one", &:machines)
  end

  def self.failed(state, title, message)
    new(state: state, answer: nil, title: title, message: message)
  end

  def self.version_of(dispatcher)
    dispatcher.status["version"].presence || "a version that Console could not read"
  rescue Dispatcher::Unavailable, Dispatcher::Refused
    "a version that Console could not read"
  end
  private_class_method :failed, :version_of

  def ok?
    state == "ok"
  end

  def rows
    Array(answer&.dig("runs")).map { |row| RunRow.of(row) }
  end

  def machines
    Array(answer&.dig("machines"))
  end

  def runner_error
    answer&.dig("runner_error").presence
  end

  def more?
    answer&.dig("more") || false
  end

  def notice
    { state: state, title: title, message: message }
  end
end

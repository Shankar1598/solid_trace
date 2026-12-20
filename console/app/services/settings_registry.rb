# frozen_string_literal: true

# One list of the settings that an admin changes in Console. The MCP tools
# list_settings and update_setting, and the CLI through them, read this
# list. Each entry calls the service that its page calls, so a setting has
# one set of validation rules.
class SettingsRegistry
  SCOPES = %w[organization agent_sessions instance].freeze
  ROLES = { organization_admin: "an Organization admin", instance_admin: "an instance admin" }.freeze
  BOOLEANS = { "true" => true, "yes" => true, "on" => true, "1" => true,
               "false" => false, "no" => false, "off" => false, "0" => false }.freeze

  # Raised when a call can not change a setting at all: the key is unknown,
  # the setting is read-only, or the person's role does not allow it.
  class Refused < StandardError; end

  Outcome = Data.define(:errors, :notes) do
    def self.done(*notes)
      new(errors: {}, notes: notes)
    end

    def self.refused(errors)
      new(errors: errors, notes: [])
    end

    def done?
      errors.empty?
    end
  end

  # One Context lives for one request or one tool call, so its memo holds
  # a fact that two readers share, and reads it once.
  Context = Data.define(:user, :organization, :memo) do
    def initialize(user:, organization:, memo: {})
      super
    end

    def organization_admin?
      organization.admin?(user)
    end

    def instance_admin?
      user.instance_admin?
    end

    def agent_project
      organization.agent_project
    end

    def pr_states
      project = agent_project
      project && (memo[:pr_states] ||= AgentSessionsSettings.pr_states(project))
    end
  end

  Entry = Data.define(:key, :scope, :type, :min, :max, :nullable, :role, :description, :needs_confirm, :reader, :writer,
    :allowed, :choices) do
    def initialize(key:, scope:, type:, role:, description:, reader:, writer: nil, min: nil, max: nil, nullable: false,
      needs_confirm: false, allowed: nil, choices: nil)
      super
    end

    def secret?
      type == :secret
    end

    def read_only?
      writer.nil?
    end
  end

  attr_reader :context

  # instance: true adds the install's settings, for an instance admin whose
  # credential may change them (an API token that no Organization limits, or
  # the CLI's sign-in).
  def initialize(user:, organization:, instance: false)
    @context = Context.new(user: user, organization: organization)
    @instance = instance && user.instance_admin?
  end

  def entries(scope: nil)
    found = Entries.all(@instance)
    scope ? found.select { |entry| entry.scope == scope } : found
  end

  def find(key)
    entry = entries.find { |candidate| candidate.key == key.to_s }
    return entry if entry

    raise Refused, "No setting #{key}. list_settings lists them."
  end

  def list(scope: nil)
    entries(scope: scope).map { |entry| as_json(entry) }
  end

  def get(key)
    as_json(find(key))
  end

  def write(key, value, confirmed: false)
    entry = find(key)
    raise Refused, "#{entry.key} is read-only." if entry.read_only?
    raise Refused, "Only #{ROLES.fetch(entry.role)} can change #{entry.key}." unless role_allows?(entry)
    raise Refused, "#{entry.key} can not change now: #{denied_reason(entry)}" unless allowed?(entry)

    coerced = coerce(entry, value)
    return Outcome.refused(entry.key => [ coerced.problem ]) if coerced.problem

    entry.writer.call(context, coerced.value, ActiveModel::Type::Boolean.new.cast(confirmed) == true)
  end

  def history(limit: AgentSessionsSettings::CONFIRMATIONS_SHOWN)
    project = context.agent_project
    project ? AgentSessionsSettings.confirmations(project, limit: limit) : []
  end

  def as_json(entry)
    row = { key: entry.key, scope: entry.scope, type: entry.type.to_s, description: entry.description,
            role: entry.role.to_s, can_change: can_change?(entry), needs_confirm: entry.needs_confirm }
    row[:min] = entry.min unless entry.min.nil?
    row[:max] = entry.max unless entry.max.nil?
    row[:nullable] = true if entry.nullable
    row[:choices] = entry.choices.call(context) if entry.choices
    if entry.secret?
      row[:secret_state] = entry.reader.call(context)
    else
      row[:value] = entry.reader.call(context)
    end
    row
  end

  def can_change?(entry)
    !entry.read_only? && role_allows?(entry) && allowed?(entry)
  end

  private

  Coerced = Data.define(:value, :problem)

  def role_allows?(entry)
    entry.role == :instance_admin ? context.instance_admin? : context.organization_admin?
  end

  def allowed?(entry)
    entry.allowed.nil? || entry.allowed.call(context).nil?
  end

  def denied_reason(entry)
    entry.allowed.call(context)
  end

  def coerce(entry, value)
    case entry.type
    when :integer then coerce_integer(entry, value)
    when :boolean then coerce_boolean(value)
    when :string then coerce_string(entry, value)
    when :string_list then coerce_list(value)
    when :secret then coerce_secret(value)
    end
  end

  def coerce_integer(entry, value)
    text = value.is_a?(String) ? value.strip : value
    return Coerced.new(nil, nil) if entry.nullable && (text.nil? || text.to_s.casecmp?("null") || text.to_s.casecmp?("none") || text == "")
    number = text if text.is_a?(Integer)
    number = text.to_i if text.is_a?(String) && text.match?(/\A-?\d+\z/)
    return Coerced.new(nil, "must be a whole number#{" or null" if entry.nullable}") if number.nil?
    return Coerced.new(nil, "is too large: use a whole number below 2147483648") unless number.abs < 2**31

    Coerced.new(number, nil)
  end

  def coerce_boolean(value)
    return Coerced.new(value, nil) if value == true || value == false

    cast = BOOLEANS[value.to_s.strip.downcase] if value.is_a?(String)
    cast.nil? ? Coerced.new(nil, "must be true or false") : Coerced.new(cast, nil)
  end

  def coerce_string(entry, value)
    return Coerced.new(nil, "must be text") unless value.nil? || value.is_a?(String)
    return Coerced.new("", nil) if value.nil? && entry.nullable
    return Coerced.new(nil, "can't be null") if value.nil?

    Coerced.new(value, nil)
  end

  def coerce_list(value)
    items = case value
    when Array then value
    when String then value.split("\n")
    when nil then []
    else return Coerced.new(nil, "must be a list of text")
    end
    return Coerced.new(nil, "must be a list of text") unless items.all?(String)

    Coerced.new(items.map { |item| item.chomp("\r") }.reject(&:blank?), nil)
  end

  def coerce_secret(value)
    return Coerced.new(nil, nil) if value.nil?
    return Coerced.new(nil, "must be text") unless value.is_a?(String)
    return Coerced.new(nil, "can't be blank: give null to remove it") if value.strip.empty?

    Coerced.new(value, nil)
  end
end

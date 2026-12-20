# frozen_string_literal: true

class ApiToken < ApplicationRecord
  PREFIX = "st_"
  SECRET_BYTES = 32
  # last_used_at is written at most this often, so a busy client doesn't take
  # SQLite's write lock on every call.
  TOUCH_EVERY = 1.minute
  AGENT_SESSION_ID = /\A[A-Za-z0-9][A-Za-z0-9_-]{0,127}\z/
  MAX_AGENT_SESSION_IDS = 100
  SIGN_IN_NAME = "Dev environment sign-in"
  SIGN_IN_DELIVERY_TIME = 15.minutes

  belongs_to :user
  belongs_to :organization, optional: true
  belongs_to :project, optional: true
  belongs_to :parent, class_name: "ApiToken", optional: true, inverse_of: :children
  has_many :children, class_name: "ApiToken", foreign_key: :parent_id, inverse_of: :parent, dependent: :delete_all

  attr_accessor :made_by_sign_in_switch

  validates :name, presence: true, length: { maximum: 100 }
  validates :token_digest, presence: true, uniqueness: true
  validate :scopes_in_registry, :limits_fit_scopes
  validate :organization_of_user, :expiry_in_future, :dispatcher_of_admin, :sign_in_of_switch, :child_fits_parent,
           on: :create

  def self.issue!(user:, name:, scopes: [], organization_id: nil, expires_at: nil, agent_session_ids: nil, project_id: nil,
                  parent: nil)
    save_with_secret!(new(user: user, name: name.to_s.strip, scopes: scopes.is_a?(Array) ? scopes.uniq : scopes,
                          organization_id: organization_id.presence, expires_at: expires_at.presence,
                          agent_session_ids: agent_session_ids, project_id: project_id.presence, parent: parent))
  end

  def self.issue_sign_in!(user:, organization:)
    token = new(user: user, organization: organization, name: SIGN_IN_NAME, scopes: Oauth::Scopes::SIGN_IN)
    token.made_by_sign_in_switch = true
    save_with_secret!(token)
  end

  def self.save_with_secret!(token)
    secret = PREFIX + SecureRandom.urlsafe_base64(SECRET_BYTES)
    token.token_digest = digest(secret)
    token.save!
    [ token, secret ]
  end
  private_class_method :save_with_secret!

  scope :sign_ins, -> { where(parent_id: nil).where("api_tokens.scopes = ?", Oauth::Scopes::SIGN_IN.to_json) }

  # The sign-in tokens that the Dispatcher took, and the ones whose PUT can still run. Another sign-in token is
  # undelivered: Console stopped, or failed, between the token's commit and the end of its PUT.
  scope :delivered_sign_ins, lambda {
    sign_ins.joins("JOIN organizations_users memberships ON memberships.user_id = api_tokens.user_id " \
                   "AND memberships.organization_id = api_tokens.organization_id")
      .where("memberships.dev_environment_sign_in_sent_at >= api_tokens.created_at OR api_tokens.created_at > ?",
             SIGN_IN_DELIVERY_TIME.ago)
  }

  def self.issue_child!(parent:, name:, scopes:, expires_at:, agent_session_ids: nil, project_id: nil)
    parent.children.where(expires_at: ..Time.current).delete_all
    issue!(user: parent.user, name: name, scopes: scopes, organization_id: parent.organization_id,
           expires_at: expires_at, agent_session_ids: agent_session_ids, project_id: project_id, parent: parent)
  end

  def self.find_by_secret(secret)
    return nil unless secret.is_a?(String) && secret.start_with?(PREFIX)

    find_by(token_digest: digest(secret))
  end

  def self.digest(secret)
    Digest::SHA256.hexdigest(secret)
  end

  def live?(now: Time.current)
    (expires_at.nil? || expires_at > now) &&
      (organization_id.nil? || user.organization_users.exists?(organization_id: organization_id)) &&
      (parent_id.nil? || parent&.live?(now: now) == true)
  end

  def makes_children?
    scopes.is_a?(Array) && scopes.include?(Oauth::Scopes::TOKENS_CREATE)
  end

  def dispatcher?
    makes_children? && !sign_in?
  end

  def sign_in?
    parent_id.nil? && scopes == Oauth::Scopes::SIGN_IN
  end

  def scopes_for_children
    return Oauth::Scopes::SIGN_IN_CHILDREN if sign_in?
    return [] unless dispatcher?

    (scopes - [ Oauth::Scopes::TOKENS_CREATE ]) | Oauth::Scopes::FOR_CHILDREN
  end

  def effective_scopes
    scopes.presence || [ Oauth::Scopes::MCP ]
  end

  def limits
    {
      agent_session_ids: agent_session_ids.presence,
      project: project && { id: project.id, slug: project.slug, name: project.name },
    }.compact
  end

  def touch_last_used
    now = Time.current
    return if last_used_at && last_used_at > now - TOUCH_EVERY

    update_column(:last_used_at, now)
  end

  private

  def scopes_in_registry
    return errors.add(:scopes, "Give the scopes as a list of names.") unless scopes.is_a?(Array)

    scopes.each do |name|
      scope = Oauth::Scopes.find(name)
      if scope.nil?
        errors.add(:scopes, "#{name.to_s.inspect} is not a scope. The scopes are: " \
                            "#{Oauth::Scopes.for_people.map(&:name).join(', ')}.")
      elsif !scope.person? && !(name == Oauth::Scopes::TOKENS_CREATE && parent_id.nil?)
        errors.add(:scopes, "#{name} is only for the Dispatcher's token, not for a person's own token.")
      end
    end
    dispatcher_scopes_fit
  end

  def dispatcher_scopes_fit
    return unless makes_children? && parent_id.nil?

    if !sign_in? && scopes.sort != Oauth::Scopes::DISPATCHER.sort
      errors.add(:scopes, "tokens:create is only for the Dispatcher's token, which has exactly these scopes: " \
                          "#{Oauth::Scopes::DISPATCHER.join(', ')}.")
    end
    if !agent_session_ids.nil? || project_id
      errors.add(:limits, "The Dispatcher's token (tokens:create) has no limit: it gives limits to its child tokens.")
    end
  end

  def dispatcher_of_admin
    return unless dispatcher? && parent_id.nil? && organization_id

    membership = user&.organization_users&.find_by(organization_id: organization_id)
    return if membership.nil? || membership.admin?

    errors.add(:scopes, "Only an Admin of #{organization.name} can make the Dispatcher's token (tokens:create).")
  end

  def sign_in_of_switch
    return if !sign_in? || made_by_sign_in_switch

    errors.add(:scopes, "Only the switch Sign in my Dev environments (Settings → Get started) makes a token with " \
                        "#{Oauth::Scopes::SIGN_IN.join(', ')}.")
  end

  def child_fits_parent
    return if parent.nil?
    return errors.add(:parent, "That token cannot make child tokens.") unless parent.makes_children?

    names = scopes.is_a?(Array) ? scopes : []
    child_scopes_fit(names)
    child_limits_fit(names)
    child_expiry_fits
    if user_id != parent.user_id || organization_id != parent.organization_id
      errors.add(:parent, "A child token acts as its parent's user, in its parent's Organization.")
    end
  end

  def child_scopes_fit(names)
    errors.add(:scopes, "A child token needs at least one scope.") if names.empty?
    wider = names - parent.scopes_for_children
    return if wider.empty?

    errors.add(:scopes, "A child token can have only these scopes: #{parent.scopes_for_children.join(', ')}. " \
                        "Not: #{wider.join(', ')}.")
  end

  def child_limits_fit(names)
    if (names & [ "sessions:write", "sessions:read" ]).any? && agent_session_ids.nil? && !parent.sign_in?
      errors.add(:limits, "A child token with sessions:write or sessions:read needs a list of Agent session ids.")
    end
    return unless names.include?(Oauth::Scopes::MCP_READ)

    if project_id.nil?
      errors.add(:limits, "A child token with mcp:read needs one Project.")
    elsif project&.agent?
      errors.add(:limits, "A child token with mcp:read cannot read the Agent Project.")
    end
  end

  def child_expiry_fits
    if expires_at.nil?
      errors.add(:expires_at, "A child token needs an expiry.") if expires_at_before_type_cast.blank?
    elsif parent.expires_at && expires_at > parent.expires_at
      errors.add(:expires_at, "A child token's expiry must be no later than its parent's " \
                              "(#{parent.expires_at.utc.iso8601}).")
    end
  end

  def organization_of_user
    if organization_id.nil?
      errors.add(:organization, "A token with scopes needs one Organization.") if scopes.present?
    elsif !user&.organization_users&.exists?(organization_id: organization_id)
      errors.add(:organization, "That Organization is not one of your Organizations.")
    end
  end

  def expiry_in_future
    if expires_at.nil?
      errors.add(:expires_at, "Give the expiry as a date and time.") if expires_at_before_type_cast.present?
    elsif expires_at <= Time.current
      errors.add(:expires_at, "The expiry must be in the future.")
    end
  end

  def limits_fit_scopes
    names = scopes.is_a?(Array) ? scopes : []
    agent_session_limit_fits(names)
    project_limit_fits(names)
  end

  def agent_session_limit_fits(names)
    ids = agent_session_ids
    if ids.nil?
      errors.add(:limits, "sessions:read needs a list of Agent session ids.") if names.include?("sessions:read")
      return
    end

    if !ids.is_a?(Array) || ids.empty?
      errors.add(:limits, "Give the Agent session ids as a list.")
    elsif ids.size > MAX_AGENT_SESSION_IDS
      errors.add(:limits, "Give at most #{MAX_AGENT_SESSION_IDS} Agent session ids.")
    elsif (bad = ids.find { |id| !id.is_a?(String) || !AGENT_SESSION_ID.match?(id) })
      errors.add(:limits, "#{bad.to_s.inspect} is not an Agent session id: use letters, digits, - and _ " \
                          "(at most 128).")
    elsif (names & [ "sessions:write", "sessions:read" ]).empty?
      errors.add(:limits, "A list of Agent session ids needs sessions:write or sessions:read.")
    end
  end

  def project_limit_fits(names)
    return if project_id.nil?

    if !names.include?(Oauth::Scopes::MCP_READ)
      errors.add(:limits, "A Project limit needs mcp:read.")
    elsif names.include?(Oauth::Scopes::MCP)
      errors.add(:limits, "mcp reaches every Project: leave it out, or leave out the Project limit.")
    elsif organization.nil? || !organization.projects.exists?(id: project_id)
      errors.add(:limits, "That Project is not a Project of #{organization&.name || 'the token\'s Organization'}.")
    end
  end
end

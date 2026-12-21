# frozen_string_literal: true

class BearerToken
  Membership = Data.define(:organization, :role)

  attr_reader :user, :scopes, :limits, :expires_at, :issued_at, :resource, :kind

  def self.authenticate(secret, issuer: Oauth::Issuer.current)
    if (access = Oauth::Token.find_live_access(secret, issuer: issuer))
      grant = access.grant
      return new(user: grant.user, scopes: scopes_for(grant.scopes, access.resource, issuer), limits: {},
                 expires_at: access.expires_at, issued_at: access.created_at, resource: access.resource,
                 kind: :access_token, record: grant)
    end

    if (console = Oauth::ConsoleToken.find_live(secret))
      return new(user: console.user, scopes: Oauth::ConsoleToken::SCOPES, limits: {}, expires_at: console.expires_at,
                 issued_at: console.issued_at, resource: resource_of(Oauth::ConsoleToken::SCOPES, issuer),
                 kind: :console_token, record: console)
    end

    api_token = ApiToken.find_by_secret(secret)
    return unless api_token&.live?

    scopes = api_token.effective_scopes
    new(user: api_token.user, scopes: scopes, limits: api_token.limits, expires_at: api_token.expires_at,
        issued_at: api_token.created_at, resource: resource_of(scopes, issuer), kind: :api_token, record: api_token)
  end

  # The names among names whose Scope is for resource: an access token gets
  # only the Grant's Scopes for its own resource (RFC 8707 §2.2).
  def self.scopes_for(names, resource, issuer)
    Oauth::Scopes.for_resource(names, resource, issuer: issuer)
  end

  def self.resource_of(names, issuer)
    resources = names.filter_map { |name| Oauth::Scopes.find(name)&.resource(issuer) }.uniq
    resources.size > 1 ? resources : resources.first
  end
  private_class_method :scopes_for, :resource_of

  def initialize(user:, scopes:, limits:, expires_at:, issued_at:, resource:, kind:, record:)
    @user = user
    @scopes = scopes
    @limits = limits
    @expires_at = expires_at
    @issued_at = issued_at
    @resource = resource
    @kind = kind
    @record = record
  end

  def memberships
    @memberships ||= begin
      scope = user.organization_users.includes(:organization)
      scope = scope.where(organization_id: @record.organization_id) if @record.organization_id
      scope = scope.joins(:organization).where(organizations: { require_two_factor: false }) unless user.two_factor?
      scope.map { |membership| Membership.new(organization: membership.organization, role: membership.role) }
    end
  end

  def oauth?
    kind == :access_token
  end

  def api_token?
    kind == :api_token
  end

  def organization
    @record.organization
  end

  def read_only?
    scopes.include?(Oauth::Scopes::MCP_READ) && !scopes.include?(Oauth::Scopes::MCP)
  end

  def first_party_sign_in?
    oauth? && @record.client.first_party? && limits.blank?
  end

  def api_token
    @record if api_token?
  end

  def project
    api_token&.project
  end

  def parent
    api_token&.parent
  end

  def client_id
    @record.client.client_id if oauth?
  end

  def record_use(user_agent: nil)
    oauth? ? @record.touch_last_used(user_agent: user_agent) : @record.touch_last_used
  end
end

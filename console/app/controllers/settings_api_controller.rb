# frozen_string_literal: true

# The CLI's way to the settings tools. The MCP server takes only the mcp
# scope, and the CLI's sign-in is for the factory resource, so the CLI calls
# the same tools here, with the factory scope that it has. An instance
# admin's own CLI sign-in (not a Console token, an API token or another
# client) also reaches the install's settings here, as the person runs each
# command in their own terminal.
class SettingsApiController < ActionController::API
  TOOLS = {
    "list" => McpTools::ListSettings,
    "update" => McpTools::UpdateSetting,
    "history" => McpTools::ListSettingsHistory,
    "snippets" => McpTools::GetCaptureSnippets,
    "test_email" => McpTools::SendTestEmail,
  }.freeze

  UNAUTHORIZED = "Send the CLI's sign-in as Authorization: Bearer …. This token is unknown, revoked or expired, " \
                 "or its user left the Organization."
  NO_SCOPE = "Changing settings needs the factory scope. Run 'solidtrace login' again."
  TWO_FACTOR = "The Organization requires Two-factor, and the token's user has none. They set up Two-factor in " \
               "Settings → User."

  before_action :authenticate_token!

  def create
    tool = TOOLS[params[:operation].to_s]
    return render json: { error: "no_such_operation", error_description: "Operations: #{TOOLS.keys.join(', ')}." }, status: :not_found unless tool

    arguments = JSON.parse(request.raw_post.presence || "{}")
    return render json: { error: "invalid_request", error_description: "Send a JSON object." }, status: :bad_request unless arguments.is_a?(Hash)

    context = { user: @bearer.user, request_url: request.base_url, organization: @bearer.organization, instance_reach: @bearer.first_party_sign_in? }
    answer = tool.call(server_context: context, **arguments.symbolize_keys.except(:server_context)).to_h
    render json: { error: answer[:isError] == true, text: answer[:content].map { |part| part[:text] }.join("\n") }
  rescue JSON::ParserError
    render json: { error: "invalid_request", error_description: "Send a JSON object." }, status: :bad_request
  end

  private

  def authenticate_token!
    secret = request.authorization.to_s[/\ABearer +(\S+)\z/i, 1]
    @bearer = BearerToken.authenticate(secret)
    unless @bearer
      response.set_header("WWW-Authenticate", %(Bearer error="invalid_token"))
      return render json: { error: "invalid_token", error_description: UNAUTHORIZED }, status: :unauthorized
    end
    unless @bearer.scopes.include?("factory") && @bearer.organization && @bearer.project.nil? && @bearer.limits.blank?
      response.set_header("WWW-Authenticate", %(Bearer error="insufficient_scope", scope="factory"))
      return render json: { error: "insufficient_scope", scope: "factory", error_description: NO_SCOPE }, status: :forbidden
    end
    if @bearer.memberships.empty?
      return render json: { error: "two_factor_required", error_description: TWO_FACTOR }, status: :forbidden
    end

    @bearer.record_use(user_agent: request.user_agent)
  end
end

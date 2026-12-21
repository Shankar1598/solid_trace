# frozen_string_literal: true

class ChildTokensController < ActionController::API
  include ApiTokenFields

  UNAUTHORIZED = "Send the Dispatcher's token as Authorization: Bearer st_…. An Admin makes it in " \
                 "Settings → API tokens & MCP. This token is unknown, revoked or expired, or its Admin left " \
                 "the Organization."
  TWO_FACTOR = "The Organization requires Two-factor, and the Admin of the Dispatcher's token has none. The " \
               "Admin sets up Two-factor in Settings → User."
  NO_SCOPE = "Only a token with tokens:create (the Dispatcher's token, or a Dev environment sign-in token) makes and " \
             "revokes child tokens."

  before_action :authenticate_parent!

  def create
    child, secret = ApiToken.issue_child!(
      parent: @parent, name: scalar(params, :name).presence || "Child of #{@parent.name}",
      scopes: list(params, :scopes) || [], expires_at: scalar(params, :expires_at),
      agent_session_ids: list(params, :agent_session_ids), project_id: scalar(params, :project_id)
    )
    render json: { api_token: ApiTokenSerializer.new(child).as_json, secret: secret }, status: :created
  rescue ActiveRecord::RecordInvalid => e
    render json: { errors: e.record.errors.to_hash }, status: :unprocessable_content
  rescue ArgumentError => e
    render json: { errors: { base: [ e.message ] } }, status: :unprocessable_content
  end

  def destroy
    child = @parent.children.find_by(id: params[:id])
    return render json: { error: "That token is not a child token of this token." }, status: :not_found unless child

    child.destroy!
    head :no_content
  end

  def current_user
    @parent&.user
  end

  private

  def authenticate_parent!
    secret = request.authorization.to_s[/\ABearer +(\S+)\z/i, 1]
    bearer = BearerToken.authenticate(secret)
    token = bearer&.api_token
    unless token
      response.set_header("WWW-Authenticate", %(Bearer error="invalid_token"))
      return render json: { error: "invalid_token", error_description: UNAUTHORIZED }, status: :unauthorized
    end
    unless token.makes_children? && token.parent_id.nil?
      response.set_header("WWW-Authenticate", %(Bearer error="insufficient_scope", scope="tokens:create"))
      return render json: { error: "insufficient_scope", scope: Oauth::Scopes::TOKENS_CREATE, error_description: NO_SCOPE },
                    status: :forbidden
    end
    if bearer.memberships.empty?
      return render json: { error: "two_factor_required", error_description: TWO_FACTOR }, status: :forbidden
    end

    bearer.record_use(user_agent: request.user_agent)
    @parent = token
  end
end

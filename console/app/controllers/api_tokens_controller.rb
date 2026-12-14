# frozen_string_literal: true

class ApiTokensController < ApplicationController
  include ApiTokenFields

  SIGN_IN_OFF = "API token revoked. Sign in my Dev environments is now off: turn it on again in Settings → Account."

  def create
    fields = params.require(:api_token)
    token, secret = ApiToken.issue!(
      user: current_user, name: scalar(fields, :name),
      scopes: list(fields, :scopes) || [], agent_session_ids: list(fields, :agent_session_ids),
      organization_id: scalar(fields, :organization_id), expires_at: scalar(fields, :expires_at),
      project_id: scalar(fields, :project_id)
    )
    render json: { api_token: ApiTokenSerializer.new(token).as_json, secret: secret }, status: :created
  rescue ActiveRecord::RecordInvalid => e
    render json: { errors: e.record.errors.to_hash }, status: :unprocessable_content
  rescue ArgumentError => e
    render json: { errors: { base: [ e.message ] } }, status: :unprocessable_content
  end

  def destroy
    token = current_user.api_tokens.find(params[:id])
    return revoke_sign_in(token) if token.sign_in?

    token.destroy!
    redirect_back_or_to tokens_page, notice: "API token revoked"
  end

  private

  # Revoking the sign-in token turns "Sign in my Dev environments" off, so
  # DevEnvironmentSignInDefaultJob does not make a new one.
  def revoke_sign_in(token)
    DevEnvironmentSignIn.new(user: current_user, organization: token.organization).turn_off
    redirect_back_or_to tokens_page, notice: SIGN_IN_OFF
  rescue Dispatcher::Refused, Dispatcher::Unavailable => e
    redirect_back_or_to tokens_page, notice: SIGN_IN_OFF,
                                     alert: "The Dispatcher did not clear its copy of the token: #{e.message}"
  end

  def tokens_page
    organization = home_organization
    organization ? api_token_settings_path(org_slug: organization.slug) : root_path
  end
end

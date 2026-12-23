# frozen_string_literal: true

module Oauth
  class DevicesController < ApplicationController
    include ReturnsToOrganization

    layout "auth"
    skip_before_action :authenticate_user!
    before_action :require_oauth_on
    before_action :resume_session
    rate_limit to: Rails.configuration.x.tries_allowed, within: 3.minutes, only: :create, name: "user",
               by: -> { current_user ? "user:#{current_user.id}" : "ip:#{request.remote_ip}" },
               with: -> { error_page(TOO_MANY, status: :too_many_requests) }
    rate_limit to: Rails.configuration.x.tries_allowed, within: 3.minutes, only: :create, name: "ip",
               with: -> { error_page(TOO_MANY, status: :too_many_requests) }

    WARNING = "Type a code only from a program that you started yourself."
    WRONG_CODE = "That code is wrong or expired. Check the code in the program, and type it again."
    UNKNOWN_REQUEST = "This sign-in request is unknown, decided or older than 10 minutes, or was started in another " \
                      "browser. Ask the program for a new code."
    TOO_MANY = "Too many codes, approvals and denials. Try again in a few minutes."
    APPROVED = "Approved. Go back to the program: it signs in within a few seconds."
    DENIED = "Denied. The program gets no access."
    ERROR_DESCRIPTION = "The program did not get access."

    def show
      return send_to_sign_in unless current_user
      return render_entry if params[:request].blank?

      pending = waiting_request
      return error_page(UNKNOWN_REQUEST) unless pending

      render inertia: "Oauth/DeviceApproval", props: approval_props(pending)
    end

    def create
      return send_to_sign_in unless current_user
      return enter_code if params[:request].blank?

      pending = waiting_request
      return error_page(UNKNOWN_REQUEST) unless pending

      if params[:decision] == "approve"
        approve(pending)
      else
        deny(pending)
      end
    end

    private

    def issuer
      @issuer ||= Issuer.current
    end

    def require_oauth_on
      error_page(Issuer::OFF_DESCRIPTION) unless issuer.on?
    end

    def send_to_sign_in
      session[:return_to_after_authenticating] = device_path
      redirect_to login_path
    end

    def render_entry(error: nil, done: nil, status: :ok)
      render inertia: "Oauth/Device", props: { warning: WARNING, error: error, done: done }, status: status
    end

    def enter_code
      code = DeviceCode.find_waiting(params[:user_code])
      return render_entry(error: WRONG_CODE, status: :unprocessable_entity) unless code

      client = device_client(code)
      code.update!(client: client)
      pending = PendingRequest.keep!(client: client, code: code, scope: code.scopes.join(" "), resource: code.resource)
      pending.remember(session)
      redirect_to device_path(request: pending.key)
    rescue PublishedDescription::TryAgain => problem
      error_page(problem.message)
    rescue PublishedDescription::Problem => problem
      code.deny!
      error_page(problem.message)
    end

    def device_client(code)
      return Client.first_party if code.client_id == Client::FIRST_PARTY_ID

      PublishedDescription.device_client(code.client_id, user: current_user)
    end

    def waiting_request
      pending = PendingRequest.find_in_session(session, params[:request], device: true)
      pending if pending&.code&.waiting?
    end

    def approval_props(pending)
      code = pending.code
      organizations = organizations_last_used_first
      {
        request: pending.key,
        client: { name: pending.client.name, name_note: device_name_note(pending.client) },
        asked_at: code.created_at.iso8601,
        asked_from: code.ip_address,
        organizations: organizations.map do |organization|
          {
            id: organization.id, name: organization.name, slug: organization.slug,
            scopes: Scopes.requested(pending.scope).map { |scope| format(scope.text, organization: organization.name) },
            two_factor_note: (format(AuthorizationsController::TWO_FACTOR_FIRST, organization: organization.name) if
              sets_up_two_factor_first?(organization)),
            capture_notice: CaptureNotice.for_scopes(organization, Scopes.requested(pending.scope)),
          }
        end,
        no_organization: (AuthorizationsController::NO_ORGANIZATION if organizations.empty?),
        revoke_hint: AuthorizationsController::REVOKE_HINT,
      }
    end

    def device_name_note(client)
      client.first_party? ? Client::FIRST_PARTY_NOTE : "Published at #{client.published_host}"
    end

    def organizations_last_used_first
      current_user.organizations_by_name.to_a
        .partition { |organization| organization.id == session[:last_organization_id] }.flatten
    end

    def approve(pending)
      organization = current_user.organizations.find_by!(id: params[:organization_id])
      return send_to_set_up_two_factor(pending, organization) if sets_up_two_factor_first?(organization)

      scopes = Scopes.requested(pending.scope)
      approved = Grant.transaction do
        grant = Grant.create!(
          user: current_user, client: pending.client, organization: organization,
          scopes: scopes.map(&:name), resources: scopes.map { |scope| scope.resource(issuer) }.uniq,
          approved_via: "device", approved_at: Time.current,
          user_agent: request.user_agent.to_s.first(255), ip_address: request.remote_ip
        )
        pending.code.approve!(grant) || raise(ActiveRecord::Rollback)
      end
      finish(pending)
      approved ? render_entry(done: APPROVED) : error_page(UNKNOWN_REQUEST)
    end

    def deny(pending)
      denied = pending.code.deny!
      finish(pending)
      denied ? render_entry(done: DENIED) : error_page(UNKNOWN_REQUEST)
    end

    def finish(pending)
      pending.finish(session)
      drop_kept_return(device_path(request: pending.key))
    end

    def sets_up_two_factor_first?(organization)
      organization.require_two_factor && !current_user.two_factor?
    end

    def send_to_set_up_two_factor(pending, organization)
      keep_return_after_set_up(device_path(request: pending.key), organization)
      redirect_to new_authenticator_app_path(org: organization.slug)
    end

    def error_page(message, status: :bad_request)
      render inertia: "Oauth/Error", props: { message: message, description: ERROR_DESCRIPTION }, status: status
    end
  end
end

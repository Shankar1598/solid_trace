# frozen_string_literal: true

class ApplicationController < ActionController::Base
  allow_browser versions: :modern

  include Authentication
  include CurrentOrganization
  include InertiaShare
  include Pundit::Authorization
  include TimesCalls

  rescue_from Pundit::NotAuthorizedError, with: :user_not_authorized

  prepend_before_action :refuse_frame
  before_action :authenticate_user!

  TOO_MANY_TRIES = "Too many tries. Try again in a few minutes."

  def self.limit_tries(only:, &to)
    rate_limit to: Rails.configuration.x.tries_allowed, within: 3.minutes, only: only, with: -> {
      if to
        redirect_to instance_exec(&to), alert: TOO_MANY_TRIES
      else
        redirect_back_or_to user_settings_page, alert: TOO_MANY_TRIES
      end
    }
  end

  private

  # Console shows none of its own pages in a frame. An HTML Artifact runs in
  # a frame of Console, and WebKit sends the viewer's cookies when that page
  # navigates its frame to a Console URL (ADR 0028). So a request from a
  # frame does nothing as the viewer.
  def refuse_frame
    head :forbidden if from_frame?
  end

  def from_frame?
    %w[iframe frame embed object].include?(request.headers["Sec-Fetch-Dest"])
  end

  # Console's URL, for the links a page hands out (PublicUrls).
  def console_url
    PublicUrls.console_url(request.base_url)
  end

  def public_ingest_url
    PublicUrls.ingest_url(request.base_url)
  end

  def require_instance_admin
    raise Pundit::NotAuthorizedError unless current_user.instance_admin?
  end

  # For an action that sends a file, not an Inertia page. An Inertia visit to
  # it, such as the redirect after signing in, then opens it as a full page,
  # so the browser shows the file and not its bytes as text.
  def open_file_as_full_page
    inertia_location(request.url) if request.inertia?
  end

  def user_not_authorized
    flash[:alert] = "You are not authorized to perform this action."
    redirect_back(fallback_location: root_path)
  end
end

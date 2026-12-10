# frozen_string_literal: true

module CurrentOrganization
  extend ActiveSupport::Concern

  private

  def set_current_org
    @current_org = current_user.organizations.find_by!(slug: params[:org_slug])
    return send_to_set_up_two_factor if @current_org.require_two_factor && !current_user.two_factor?

    remember_last_organization if page_opened?
  end

  def send_to_set_up_two_factor
    if request.inertia? || (request.format.html? && !request.xhr?)
      redirect_to new_authenticator_app_path(org: @current_org.slug)
    else
      head :forbidden
    end
  end

  def remember_last_organization
    session[:last_organization_id] = @current_org.id
  end

  def page_opened?
    request.get? && (request.inertia? || (request.format.html? && !request.xhr?))
  end

  def user_settings_page
    organization = home_organization
    return user_settings_path unless organization && (current_user.two_factor? || !organization.require_two_factor)

    user_path(org_slug: organization.slug)
  end

  def home_organization
    candidates = current_user.organizations_by_name.to_a
      .partition { |organization| organization.id == session[:last_organization_id] }.flatten
    return candidates.first if current_user.two_factor?

    candidates.find { |organization| !organization.require_two_factor } || candidates.first
  end
end

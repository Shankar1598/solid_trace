# frozen_string_literal: true

module ReturnsToOrganization
  extend ActiveSupport::Concern

  KEPT_RETURN = :return_after_set_up
  KEPT_RETURN_LASTS = 10.minutes

  private

  def return_organization
    return @return_organization if defined?(@return_organization)

    @return_organization = (current_user.organizations.find_by(slug: params[:org].to_s) if params[:org].present?)
  end

  def return_url
    path = kept_return_path
    session.delete(KEPT_RETURN)
    path || (return_organization ? overview_path(org_slug: return_organization.slug) : user_settings_page)
  end

  def keep_return_after_set_up(path, organization)
    session[KEPT_RETURN] = { "path" => path, "organization_id" => organization.id, "at" => Time.current.to_i }
  end

  def drop_kept_return(path)
    kept = session[KEPT_RETURN]
    session.delete(KEPT_RETURN) if kept.is_a?(Hash) && kept["path"] == path
  end

  def kept_return_path
    kept = session[KEPT_RETURN]
    return unless kept.is_a?(Hash) && return_organization
    return unless kept["organization_id"] == return_organization.id
    return unless Time.current.to_i - kept["at"].to_i < KEPT_RETURN_LASTS

    kept["path"]
  end
end

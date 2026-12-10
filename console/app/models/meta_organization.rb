# frozen_string_literal: true

module MetaOrganization
  NAME = "SolidTrace"

  LOG_TRANSFORM = Rails.root.join("config/trace_tag_log_transform.vrl")

  def self.seed(key)
    return if key.blank?

    settings = InstanceSetting.current
    return add_log_transform(ProjectKey.find_by(public_key: key)&.project) if settings.meta_organization_seeded?

    Organization.transaction do
      organization = Organization.create!(name: NAME, slug: Organization.free_slug(NAME))
      project = organization.projects.build(name: NAME)
      project.project_keys.build(public_key: key)
      project.save!
      add_log_transform(project)
      oldest_user = User.order(:created_at, :id).first
      organization.add_admin(oldest_user) if oldest_user
      settings.update!(meta_organization_seeded: true, meta_organization_id: organization.id)
    end
  end

  def self.add_log_transform(project)
    return if project.nil? || project.log_transform_versions.exists?

    project.log_transform_versions.create!(program: LOG_TRANSFORM.read)
  end
  private_class_method :add_log_transform

  def self.join_first(user)
    organization = InstanceSetting.current.meta_organization
    return if organization.nil? || organization.all_organization_users.exists?

    organization.add_admin(user)
  end
end

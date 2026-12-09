# frozen_string_literal: true

class Organization < ApplicationRecord
  has_many :projects, dependent: :destroy
  has_one :agent_project, -> { where(agent: true) }, class_name: "Project"
  has_many :factory_projects, -> { where(agent: false).order(:name) }, class_name: "Project"
  has_many :organization_users, -> { kept }, class_name: "OrganizationUser", dependent: :restrict_with_error
  has_many :all_organization_users, class_name: "OrganizationUser", dependent: :restrict_with_error
  has_many :users, through: :organization_users
  has_many :integrations, dependent: :destroy
  has_many :dashboards, dependent: :destroy
  has_many :monitors, class_name: "LogMonitor", dependent: :destroy
  has_many :oauth_grants, class_name: "Oauth::Grant", dependent: :destroy
  has_many :artifacts
  has_many :skill_feedbacks, dependent: :delete_all
  # The Monitor status Integration (GLOSSARY): the one Integration that is
  # told when the Organization's Monitors are not running, and when they run
  # again (IntegrationNotification.monitor_status). Deleting it sets this to
  # none, through the foreign key's ON DELETE SET NULL.
  belongs_to :monitor_status_integration, class_name: "Integration", optional: true

  validates :name, presence: true
  validate :monitor_status_integration_allowed, unless: -> { monitor_status_integration_id.nil? }
  # The routes that redirect with the slug of the path take only this form,
  # so that a decoded "/" in it cannot send the browser to another host.
  SLUG = /[a-z0-9-]+/

  validates :slug, presence: true, uniqueness: true, format: { with: /\A#{SLUG.source}\z/, message: "only allows lowercase letters, numbers, and hyphens" }

  def self.make_for(user, name:)
    organization = new(name: name.to_s.strip)
    organization.slug = free_slug(organization.name)
    transaction do
      organization.save && organization.add_admin(user)
    end
    organization
  end

  def self.free_slug(name)
    base = name.parameterize.tr("_", "-").squeeze("-").delete_prefix("-").delete_suffix("-").presence || "organization"
    taken = where("slug = ? OR slug LIKE ?", base, "#{sanitize_sql_like(base)}-%").pluck(:slug).to_set + top_level_paths
    (1..).lazy.map { |n| n == 1 ? base : "#{base}-#{n}" }.find { |slug| taken.exclude?(slug) }
  end

  def self.top_level_paths
    Rails.application.routes.routes.filter_map { |route| route.path.spec.to_s[%r{\A/([a-z0-9_-]+)}, 1] }.to_set
  end

  def factory_project_choices
    factory_projects.map { |p| { name: p.name, slug: p.slug } }
  end

  def add_admin(user)
    organization_users.create!(user: user, role: :admin)
  end

  def admin?(user)
    organization_users.find_by(user: user)&.admin? || false
  end

  def can_require_two_factor?(user)
    user.two_factor? && admin?(user)
  end

  def members_without_two_factor
    users.count { |user| !user.two_factor? }
  end

  def monitor_status_integration_options
    integrations.where.not(provider: Integration::FACTORY).order(:name)
  end

  private

  def monitor_status_integration_allowed
    return if monitor_status_integration_options.exists?(id: monitor_status_integration_id)

    errors.add(:monitor_status_integration, "must be a Slack, PagerDuty or email Integration of this Organization")
  end
end

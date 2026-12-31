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
  belongs_to :monitor_status_integration, class_name: "Integration", optional: true

  validates :name, presence: true
  validate :monitor_status_integration_allowed, unless: -> { monitor_status_integration_id.nil? }
  SLUG = /[a-z0-9-]+/

  validates :slug, presence: true, uniqueness: true, format: { with: /\A#{SLUG.source}\z/, message: "only allows lowercase letters, numbers, and hyphens" }

  DISPATCHER_URL_FORMATS = {
    dispatcher_url: "must be http:// or https:// and a host, with a port and a path if needed, like http://10.0.0.5:8080",
    dispatcher_webhook_url: "must be http:// or https:// and a host, with a port and a path if needed, like " \
                            "https://factory.example.com",
  }.freeze

  DispatcherUrlsSave = Data.define(:problems) do
    def saved?
      problems.empty?
    end

    def message
      "Not saved: #{problems.map { |key, messages| "organizations #{key} #{messages.join(', ')}" }.join('; ')}."
    end
  end

  EVERYBODY = "all"

  # Who can open the Test runs pages: the emails of members, or "all".
  normalizes :test_runs_access, with: ->(entries) {
    entries = Array(entries).map { |entry| entry.to_s.strip.downcase }.reject(&:empty?).uniq
    entries.include?(EVERYBODY) ? [ EVERYBODY ] : entries
  }
  validate :test_runs_access_names_members, if: :test_runs_access_changed?

  scope :with_dispatcher, -> { where.not(dispatcher_url: nil) }

  DISPATCHER_URL_FORMATS.each do |attribute, format|
    normalizes attribute, with: ->(value) { PublicUrls.clean(value) }
    validate -> { errors.add(attribute, format) unless PublicUrls.well_formed?(self[attribute], path: true) },
      if: -> { self[attribute].present? }
  end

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

  def self.dispatcher_url_rows
    order(:slug).map { |org| { slug: org.slug, **org.slice(*DISPATCHER_URL_FORMATS.keys).symbolize_keys } }
  end

  def self.save_dispatcher_urls(rows)
    rows = rows.map { |row| row.to_h.symbolize_keys }
    slugs = rows.map { |row| row[:slug].to_s }
    found = where(slug: slugs).index_by(&:slug)
    problems = {}
    slugs.tally.each do |slug, count|
      if !found.key?(slug)
        problems["#{slug}.slug"] = [ "is not an Organization" ]
      elsif count > 1
        problems["#{slug}.slug"] = [ "is in the list more than once" ]
      end
    end
    rows.each do |row|
      organization = found[row[:slug].to_s] or next
      organization.assign_attributes(row.slice(*DISPATCHER_URL_FORMATS.keys))
      organization.validate
      organization.errors.each { |error| (problems["#{organization.slug}.#{error.attribute}"] ||= []) << error.message }
    end
    transaction { found.each_value { |organization| save_and_revoke_sign_ins(organization) } } if problems.empty?
    DispatcherUrlsSave.new(problems)
  end

  def self.save_and_revoke_sign_ins(organization)
    moved = organization.dispatcher_url_changed?
    organization.save!
    ApiToken.sign_ins.where(organization: organization).destroy_all if moved
  end
  private_class_method :save_and_revoke_sign_ins

  def factory_project_choices
    factory_projects.map { |p| { name: p.name, slug: p.slug } }
  end

  def add_admin(user)
    organization_users.create!(user: user, role: :admin)
  end

  def admin?(user)
    organization_users.find_by(user: user)&.admin? || false
  end

  def test_runs_open_to?(user)
    test_runs_access == [ EVERYBODY ] || test_runs_access.include?(user.email.downcase)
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

  def test_runs_access_names_members
    unknown = test_runs_access - [ EVERYBODY ] - users.pluck(:email).map(&:downcase)
    errors.add(:test_runs_access, "has emails that are not of members: #{unknown.join(', ')}") if unknown.any?
  end

  def monitor_status_integration_allowed
    return if monitor_status_integration_options.exists?(id: monitor_status_integration_id)

    errors.add(:monitor_status_integration, "must be a Slack, PagerDuty or email Integration of this Organization")
  end
end

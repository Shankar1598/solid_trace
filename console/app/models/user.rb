# frozen_string_literal: true

class User < ApplicationRecord
  include ActionText::Attachable
  include User::TwoFactor
  include User::Passkeys

  has_secure_password

  # An Invite link's token. Setting a password changes the salt, so a link
  # works once, for at most seven days.
  generates_token_for :invite, expires_in: 7.days do
    password_salt.last(10)
  end

  before_update -> { self.invited = false }, if: :will_save_change_to_password_digest?

  has_many :organization_users, -> { kept }, class_name: "OrganizationUser", dependent: :restrict_with_error
  has_many :all_organization_users, class_name: "OrganizationUser", dependent: :restrict_with_error
  has_many :organizations, through: :organization_users

  def invite_url(organization, console_url:)
    console_url.chomp("/") + invite_path(organization)
  end

  def invite_path(organization)
    Rails.application.routes.url_helpers.invite_path(generate_token_for(:invite), org: organization.slug)
  end

  def organizations_by_name
    organizations.order(Arel.sql("LOWER(organizations.name)"))
  end

  normalizes :email, with: ->(email) { email.strip.downcase }
  validates :email, presence: true, uniqueness: true, format: { with: URI::MailTo::EMAIL_REGEXP }
  validates :name, presence: true
  has_many :sessions, dependent: :destroy
  has_many :api_tokens, dependent: :delete_all
  has_many :oauth_grants, class_name: "Oauth::Grant", dependent: :destroy
end

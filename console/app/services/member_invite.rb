# frozen_string_literal: true

class MemberInvite
  Result = Data.define(:outcome, :membership, :emailed, :error) do
    def done?
      error.nil?
    end
  end

  def self.call(organization:, inviter:, email:, request_url:, name: nil)
    new(organization: organization, inviter: inviter, email: email.to_s.strip, name: name, request_url: request_url).call
  end

  def initialize(organization:, inviter:, email:, name:, request_url:)
    @organization = organization
    @inviter = inviter
    @email = email
    @name = name
    @request_url = request_url
  end

  def call
    user = User.find_by(email: @email)

    if user.nil?
      password = SecureRandom.base58(24)
      user = User.new(email: @email, name: @name.presence || @email.split("@").first,
        password: password, password_confirmation: password, invited: true)
      UserPolicy.new(@inviter, user).authorize_invite!(@organization)
      return failed(user) unless user.save
    end

    membership = @organization.all_organization_users.find_by(user: user)
    if membership
      Pundit.authorize(@inviter, membership, :create?)
      if membership.kept?
        return Result.new(outcome: :already_invited, membership: membership, emailed: false, error: nil) if user.invited?

        return Result.new(outcome: nil, membership: membership, emailed: false,
          error: "User is already a member of this organization")
      end

      membership.undiscard
      return invited(membership) if user.invited?

      return Result.new(outcome: :reactivated, membership: membership, emailed: false, error: nil)
    end

    membership = @organization.organization_users.build(user: user)
    Pundit.authorize(@inviter, membership, :create?)
    return failed(membership) unless membership.save
    return invited(membership) if user.invited?

    Result.new(outcome: :added, membership: membership, emailed: false, error: nil)
  end

  private

  def invited(membership)
    emailed = ApplicationMailer.configured?
    if emailed
      OrganizationMailer.invite_link_email(user: membership.user, organization: @organization,
        invited_by: @inviter, request_url: @request_url).deliver_later
    end
    Result.new(outcome: :invited, membership: membership, emailed: emailed, error: nil)
  end

  def failed(record)
    Result.new(outcome: nil, membership: nil, emailed: false, error: record.errors.full_messages.first)
  end
end

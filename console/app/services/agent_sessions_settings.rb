# frozen_string_literal: true

class AgentSessionsSettings
  NOTICE = "I told the engineers whose Agent sessions in these repositories upload, " \
           "and that each member of the Organization can read them"

  RETENTION_DAYS = 180
  CONFIRMATIONS_SHOWN = 20

  NAME = "Agent sessions"
  DESCRIPTION = "The Agent sessions of the Organization's Runs, and of its engineers in its captured repositories: " \
                "one Log for each transcript line."

  Result = Data.define(:project, :errors) do
    def done?
      errors.empty?
    end
  end

  def self.turn_on(organization:, user:, entries:, confirmed:)
    new(user: user, confirmed: confirmed).turn_on(organization, entries)
  end

  def self.save(project:, user:, entries:, confirmed:)
    new(user: user, confirmed: confirmed).save(project, entries)
  end

  def self.save_task_lists(project:, entries:)
    project.with_lock { save_attributes(project, task_list_repositories: entries) }
  end

  def self.save_artifact_retention(project:, days:)
    save_attributes(project, artifact_retention_days: days)
  end

  FORGE_TOKENS = { "bitbucket" => :bitbucket_token, "github" => :github_token }.freeze

  def self.save_forge_token(project:, forge:, token:, email: nil)
    attribute = FORGE_TOKENS[forge]
    return Result.new(project: project, errors: { forge: [ "must be bitbucket or github" ] }) unless attribute
    return Result.new(project: project, errors: { attribute => [ "can't be blank" ] }) if token.to_s.strip.empty?

    clear_unreadable_token(project, attribute)
    attributes = { attribute => token }
    attributes[:bitbucket_email] = email if forge == "bitbucket"
    save_attributes(project, attributes)
  end

  def self.remove_forge_token(project:, forge:)
    attribute = FORGE_TOKENS[forge]
    return Result.new(project: project, errors: { forge: [ "must be bitbucket or github" ] }) unless attribute

    clear_unreadable_token(project, attribute)
    attributes = { attribute => nil }
    attributes[:bitbucket_email] = nil if forge == "bitbucket"
    save_attributes(project, attributes)
  end

  def self.save_bitbucket_email(project:, email:)
    save_attributes(project, bitbucket_email: email)
  end

  def self.pr_states(project)
    states = project.pull_request_states
    { checked_at: states.maximum(:checked_at)&.utc&.iso8601, errors: pr_state_errors(project) }
  end

  def self.pr_states_problem(project)
    errors = pr_state_errors(project)
    return if errors.zero?

    return "1 PR had an error on its last read. Its Review record page shows it." if errors == 1

    "#{errors} PRs had an error on their last read. The Review record page of each shows it."
  end

  def self.pr_state_errors(project)
    project.pull_request_states.where.not(error: nil).count
  end
  private_class_method :pr_state_errors

  def self.confirmations(project, limit: CONFIRMATIONS_SHOWN)
    project.capture_confirmations.newest_first.includes(:user).limit(limit).map do |confirmation|
      { user: confirmation.user&.name, at: confirmation.created_at.utc.iso8601, entries: confirmation.entries }
    end
  end

  # A token that no longer decrypts (SECRET_KEY_BASE changed) makes Active
  # Record raise when it compares the old value with the new one. An Admin
  # saves such a token again, so it goes first.
  def self.clear_unreadable_token(project, attribute)
    project.update_column(attribute, nil) if project.forge_token_status(attribute) == :unreadable
  end
  private_class_method :clear_unreadable_token

  def self.save_attributes(project, attributes)
    return Result.new(project: project, errors: {}) if project.update(attributes)

    errors = project.errors.to_hash
    project.restore_attributes
    Result.new(project: project, errors: errors)
  end
  private_class_method :save_attributes

  def initialize(user:, confirmed:)
    @user = user
    @confirmed = confirmed
  end

  def turn_on(organization, entries)
    project = organization.agent_project
    return Result.new(project: project, errors: { base: [ "Agent sessions are already on." ] }) if project

    project = organization.projects.build(
      agent: true, name: free_name(organization), description: DESCRIPTION,
      log_retention_days: RETENTION_DAYS, captured_repositories: entries,
    )
    valid = project.valid?
    errors = {}
    errors[:captured_repositories] = [ "need at least one repository to turn on Agent sessions" ] if project.captured_repositories.empty?
    check_confirm(errors)
    return refused(project, errors) unless valid && errors.empty?

    Project.transaction do
      project.save!
      project.capture_confirmations.create!(user: @user, entries: project.captured_repositories)
    end
    organization.reset_agent_project
    Result.new(project: project, errors: {})
  rescue ActiveRecord::RecordNotUnique
    Result.new(project: organization.reload.agent_project, errors: { base: [ "Agent sessions are already on." ] })
  end

  def save(project, entries)
    project.with_lock do
      before = project.captured_repositories
      project.captured_repositories = entries
      project.task_list_repositories &= project.captured_repositories
      added = project.captured_repositories - before
      valid = project.valid?
      errors = {}
      check_confirm(errors) if added.any?
      next refused(project, errors) unless valid && errors.empty?

      project.save!
      project.capture_confirmations.create!(user: @user, entries: added) if added.any?
      Result.new(project: project, errors: {})
    end
  end

  private

  def check_confirm(errors)
    return if ActiveModel::Type::Boolean.new.cast(@confirmed)

    errors[:confirmed] = [ "is needed: confirm that you told the engineers" ]
  end

  def refused(project, errors)
    errors = project.errors.to_hash.merge(errors)
    project.restore_attributes
    Result.new(project: project, errors: errors)
  end

  def free_name(organization)
    taken = organization.projects.pluck(:slug)
    name = NAME
    number = 1
    name = "#{NAME} #{number += 1}" while taken.include?(name.parameterize)
    name
  end
end

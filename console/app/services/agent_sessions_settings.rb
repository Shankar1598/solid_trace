# frozen_string_literal: true

# An Admin's changes on Organization settings → Agent sessions: the turn-on,
# which makes the Organization's Agent Project, the saves of its captured
# repositories and of their task lists, the saves of its Artifact Retention,
# and the saves and the removes of its forge tokens (PR states). The turn-on
# needs at least one captured repository. The turn-on, and each save that
# adds entries, needs the Admin's confirm of NOTICE, which is recorded as a
# CaptureConfirmation with who, when and the entries it was for. A save that
# only removes entries needs none. The caller checks that the user is an
# Admin.
class AgentSessionsSettings
  NOTICE = "I told the engineers whose Agent sessions in these repositories upload, " \
           "and that each member of the Organization can read them"

  # The Agent Project's Retention when it is made: 6 months (story 38).
  RETENTION_DAYS = 180

  NAME = "Agent sessions"
  DESCRIPTION = "The Agent sessions of the Organization's Runs, and of its engineers in its captured repositories: " \
                "one Log for each transcript line."

  # project is the Agent Project, also when nothing was saved; errors is a
  # hash of messages by field, empty when the change was saved.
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

  # A save of the captured repositories whose agents are told to keep their
  # Agent tasks. It uploads nothing new, so it needs no confirm. The lock
  # makes it wait for a save of the captured repositories, so that it checks
  # its entries against the committed list.
  def self.save_task_lists(project:, entries:)
    project.with_lock { save_attributes(project, task_list_repositories: entries) }
  end

  def self.save_artifact_retention(project:, days:)
    save_attributes(project, artifact_retention_days: days)
  end

  # The token of each forge whose PRs PullRequestStatesJob reads, by the
  # name that the settings form sends.
  FORGE_TOKENS = { "bitbucket" => :bitbucket_token, "github" => :github_token }.freeze

  # A save of a forge's token, and for Bitbucket its email (none: the token
  # is an access token for Bearer auth).
  def self.save_forge_token(project:, forge:, token:, email: nil)
    attribute = FORGE_TOKENS[forge]
    return Result.new(project: project, errors: { forge: [ "must be bitbucket or github" ] }) unless attribute
    return Result.new(project: project, errors: { attribute => [ "can't be blank" ] }) if token.to_s.strip.empty?

    attributes = { attribute => token }
    attributes[:bitbucket_email] = email if forge == "bitbucket"
    save_attributes(project, attributes)
  end

  # A remove of a forge's token: then PullRequestStatesJob reads no
  # Bitbucket PR, and reads GitHub with no token.
  def self.remove_forge_token(project:, forge:)
    attribute = FORGE_TOKENS[forge]
    return Result.new(project: project, errors: { forge: [ "must be bitbucket or github" ] }) unless attribute

    attributes = { attribute => nil }
    attributes[:bitbucket_email] = nil if forge == "bitbucket"
    save_attributes(project, attributes)
  end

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
    Result.new(project: project, errors: {})
  rescue ActiveRecord::RecordNotUnique
    Result.new(project: organization.reload.agent_project, errors: { base: [ "Agent sessions are already on." ] })
  end

  # Under the lock of the Project, so that a save of the task lists at the
  # same time cannot keep a task list of an entry that this save removes.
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

  # Adds the error for a missing confirm to errors.
  def check_confirm(errors)
    return if ActiveModel::Type::Boolean.new.cast(@confirmed)

    errors[:confirmed] = [ "is needed: confirm that you told the engineers" ]
  end

  # The page shows the project of a refused change, so it gets back the
  # saved values.
  def refused(project, errors)
    errors = project.errors.to_hash.merge(errors)
    project.restore_attributes
    Result.new(project: project, errors: errors)
  end

  # The Agent Project's name, with a number when another Project's slug is
  # agent-sessions already.
  def free_name(organization)
    taken = organization.projects.pluck(:slug)
    name = NAME
    number = 1
    name = "#{NAME} #{number += 1}" while taken.include?(name.parameterize)
    name
  end
end

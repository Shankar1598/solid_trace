# frozen_string_literal: true

class LogTransformSave
  AGENT_PROJECT = "The Agent Project gets no Log transform: its Logs are the lines of Agent sessions' transcripts."

  Result = Data.define(:outcome, :version, :errors) do
    def done?
      errors.empty?
    end
  end

  def self.call(project:, user:, program:)
    new(project: project, user: user, program: program.to_s).call
  end

  def initialize(project:, user:, program:)
    @project = project
    @user = user
    @program = program
  end

  def call
    Pundit.authorize(@user, @project, :update?)
    return Result.new(outcome: nil, version: nil, errors: [ { "text" => AGENT_PROJECT } ]) if @project.agent?

    current = @project.log_transform
    return Result.new(outcome: :unchanged, version: current, errors: []) if current&.program.to_s == @program

    errors = check_errors
    return Result.new(outcome: nil, version: nil, errors: errors) if errors.any?

    version = @project.log_transform_versions.create!(program: @program, user: @user)
    Result.new(outcome: :saved, version: version, errors: [])
  end

  private

  def check_errors
    return [] if @program.blank?

    Array(EventStore.check_log_transform(project_id: @project.id, program: @program)["errors"])
  end
end

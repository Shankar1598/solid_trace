# frozen_string_literal: true

class ProjectOptionSerializer
  def self.list(projects)
    settings = InstanceSetting.current
    projects.map { |project| new(project, settings: settings).as_json }
  end

  def initialize(project, settings: nil)
    @project = project
    @settings = settings
  end

  def as_json(*)
    option = {
      id: @project.id,
      name: @project.name,
      slug: @project.slug,
      description: @project.description,
      log_retention_days: @project.log_retention_days || settings.default_log_retention_days,
      trace_retention_days: @project.trace_retention_days || settings.default_trace_retention_days,
    }
    option[:evidence_retention_days] = @project.evidence_retention_days if @project.agent?
    option
  end

  def to_json(*)
    as_json.to_json
  end

  private

  def settings
    @settings ||= InstanceSetting.current
  end
end

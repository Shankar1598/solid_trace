# frozen_string_literal: true

class ApplicationJob < ActiveJob::Base
  before_perform do |job|
    CallTimings::Context.origin = job.class.name
    CallTimings::Context.request_id = job.job_id
  end
end

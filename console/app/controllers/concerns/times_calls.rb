# frozen_string_literal: true

module TimesCalls
  extend ActiveSupport::Concern

  included do
    prepend_before_action do
      CallTimings::Context.origin = "#{controller_path}##{action_name}"
      CallTimings::Context.request_id = request.request_id
    end
  end
end

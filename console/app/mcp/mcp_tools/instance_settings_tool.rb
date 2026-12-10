# frozen_string_literal: true

module McpTools
  module InstanceSettingsTool
    private

    def settings_answer(settings = InstanceSetting.current)
      json(InstanceSettingsAnswer.new(settings, request_url: request_url).as_json,
        link: instance_page_link(:instance_settings))
    end
  end
end

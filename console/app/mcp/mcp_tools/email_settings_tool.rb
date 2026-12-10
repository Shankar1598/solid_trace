# frozen_string_literal: true

module McpTools
  module EmailSettingsTool
    private

    def settings_answer(settings = InstanceSetting.current)
      shown = EmailSettingsSerializer.new(settings).as_json
      json(shown.merge(set_up: shown[:problem].nil?), link: instance_page_link(:email_settings))
    end
  end
end

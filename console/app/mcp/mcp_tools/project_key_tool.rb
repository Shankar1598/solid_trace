# frozen_string_literal: true

module McpTools
  module ProjectKeyTool
    extend ActiveSupport::Concern

    KEY = { type: "integer", description: "The key's id. get_project_setup lists a Project's keys." }.freeze

    class_methods do
      def takes_key
        takes_project
        argument :key, KEY, required: true
      end
    end

    private

    def key
      @key ||= project.project_keys.find(arguments[:key])
    end

    def ingest_url
      PublicUrls.ingest_url(request_url)
    end

    def key_json(key)
      ProjectKeySerializer.new(key, ingest_url: ingest_url).as_json.except(:label)
    end

    def key_answer(key, **more)
      json({ organization: organization.slug, project: project.slug, key: key_json(key), **more }, link: links.project(project))
    end
  end
end

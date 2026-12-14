# frozen_string_literal: true

module Oauth
  module Scopes
    Scope = Data.define(:name, :resource_path, :text, :oauth, :person) do
      def resource(issuer)
        "#{issuer.url}#{resource_path}" if issuer.url
      end

      def oauth?
        oauth
      end

      def person?
        person
      end
    end

    FACTORY_PATH = "/factory"

    MCP = "mcp"
    MCP_READ = "mcp:read"
    FOR_MCP = [ MCP, MCP_READ ].freeze

    TOKENS_CREATE = "tokens:create"
    ISSUES_COMMENT = "issues:comment"
    DISPATCHER = [ "run_events:write", ISSUES_COMMENT, TOKENS_CREATE, MCP_READ ].freeze
    FOR_CHILDREN = [ "sessions:write", "sessions:read", MCP_READ ].freeze
    # A person's Dev environment sign-in token, and what its children get:
    # each Dev environment of the person uploads its Agent sessions and uses
    # the MCP server as the person.
    SIGN_IN = [ "sessions:write", MCP, TOKENS_CREATE ].freeze
    SIGN_IN_CHILDREN = [ "sessions:write", MCP ].freeze

    ALL = [
      Scope.new(
        name: MCP,
        resource_path: Issuer::MCP_PATH,
        text: "Use the MCP server as you, in %{organization}: read its Logs and Issues, change its Dashboards, " \
              "Monitors, Issues and Projects, and start, message, interrupt, stop and hand back Runs, " \
              "as your role allows.",
        oauth: true, person: true,
      ),
      Scope.new(
        name: MCP_READ,
        resource_path: Issuer::MCP_PATH,
        text: "Read %{organization}'s Logs, Issues, Dashboards and Monitors through the MCP server, as you. " \
              "It cannot change them.",
        oauth: true, person: true,
      ),
      Scope.new(
        name: "sessions:write",
        resource_path: FACTORY_PATH,
        text: "Upload Agent sessions to %{organization}'s Agent Project, and read which parts of them it has.",
        oauth: true, person: true,
      ),
      Scope.new(
        name: "sessions:read",
        resource_path: FACTORY_PATH,
        text: "Download the Agent sessions that the token names from %{organization}'s Agent Project.",
        oauth: false, person: true,
      ),
      Scope.new(
        name: "sessions:download",
        resource_path: FACTORY_PATH,
        text: "Download the Agent sessions of %{organization}'s Agent Project, which each member can read.",
        oauth: true, person: true,
      ),
      Scope.new(
        name: "run_events:write",
        resource_path: FACTORY_PATH,
        text: "Send run events to %{organization}'s Agent Project. It cannot start a Run.",
        oauth: false, person: true,
      ),
      Scope.new(
        name: "factory",
        resource_path: FACTORY_PATH,
        text: "Use the Dispatcher as you, in %{organization}: start, message and stop Runs, and do the Admin " \
              "actions that your role allows.",
        oauth: true, person: true,
      ),
      Scope.new(
        name: "issues:comment",
        resource_path: FACTORY_PATH,
        text: "Add comments to %{organization}'s Issues, as you.",
        oauth: false, person: true,
      ),
      Scope.new(
        name: TOKENS_CREATE,
        resource_path: FACTORY_PATH,
        text: "Make child tokens in %{organization} with some of this token's Scopes, limits that are as narrow " \
              "or narrower, and an expiry that is no later.",
        oauth: false, person: false,
      )
    ].freeze

    module_function

    def names
      ALL.map(&:name)
    end

    def find(name)
      ALL.find { |scope| scope.name == name }
    end

    def for_oauth
      ALL.select(&:oauth?)
    end

    def for_people
      ALL.select(&:person?)
    end

    def requested(scope)
      names = scope.to_s.split
      names = [ MCP ] if names.empty?
      found = names.uniq.map { |name| find(name)&.then { |s| s if s.oauth? } }
      found unless found.include?(nil)
    end

    def resource_for(scopes, resource, issuer:)
      resources = scopes.map { |scope| scope.resource(issuer) }.uniq
      return resources.first if resource.blank?

      resources.find { |candidate| Issuer.same_resource?(candidate, resource) }
    end

    def for_resource(names, resource, issuer:)
      names.select do |name|
        scope = find(name)
        scope && Issuer.same_resource?(scope.resource(issuer), resource)
      end
    end

    def names_for(resource_path)
      for_oauth.select { |scope| scope.resource_path == resource_path }.map(&:name)
    end
  end
end

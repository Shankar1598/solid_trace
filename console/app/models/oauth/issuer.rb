# frozen_string_literal: true

module Oauth
  class Issuer
    LOOPBACK_HOSTS = %w[localhost 127.0.0.1 [::1]].freeze
    MCP_PATH = "/mcp"
    RESOURCE_METADATA_PATH = "/.well-known/oauth-protected-resource#{MCP_PATH}".freeze
    OFF_DESCRIPTION = "Sign-in through the browser needs an HTTPS Console URL. Ask the operator to set one, " \
                      "or use an API token from Settings → API tokens & MCP."

    attr_reader :url

    def self.current(settings: InstanceSetting.current, env: ENV)
      new(PublicUrls.console_url(nil, settings: settings, env: env))
    end

    def self.same_resource?(one, other)
      a = normalize_resource(one)
      b = normalize_resource(other)
      !a.nil? && a == b
    end

    def self.normalize_resource(resource)
      uri = URI(resource.to_s.strip)
      return if uri.scheme.nil? || uri.host.nil?

      uri.scheme = uri.scheme.downcase
      uri.host = uri.host.downcase
      uri.to_s.sub(%r{/+\z}, "")
    rescue URI::InvalidURIError
      nil
    end

    def initialize(url)
      @url = PublicUrls.clean(url)
      @on = oauth_allowed?
    end

    def on?
      @on
    end

    def mcp_resource
      "#{url}#{MCP_PATH}" if url
    end

    def resource_metadata_url
      "#{url}#{RESOURCE_METADATA_PATH}" if url
    end

    private

    def oauth_allowed?
      return false if url.nil?

      uri = URI(url)
      return false unless uri.host.present? && uri.path.empty? && uri.userinfo.nil? && uri.query.nil? && uri.fragment.nil?

      case uri.scheme&.downcase
      when "https" then true
      when "http" then LOOPBACK_HOSTS.include?(uri.host.downcase)
      else false
      end
    rescue URI::InvalidURIError
      false
    end
  end
end

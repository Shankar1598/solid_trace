# frozen_string_literal: true

module Oauth
  class MetadataController < ActionController::API
    before_action :require_oauth
    after_action :allow_any_origin

    def protected_resource
      render json: {
        resource: @issuer.mcp_resource,
        authorization_servers: [ @issuer.url ],
        scopes_supported: Scopes.names_for(Issuer::MCP_PATH),
        bearer_methods_supported: [ "header" ],
        resource_name: "SolidTrace",
      }
    end

    def authorization_server
      issuer = @issuer.url
      render json: {
        issuer: issuer,
        authorization_endpoint: "#{issuer}/oauth/authorize",
        token_endpoint: "#{issuer}/oauth/token",
        registration_endpoint: "#{issuer}/oauth/register",
        revocation_endpoint: "#{issuer}/oauth/revoke",
        introspection_endpoint: "#{issuer}/oauth/introspect",
        device_authorization_endpoint: "#{issuer}/oauth/device_authorization",
        response_types_supported: [ "code" ],
        grant_types_supported: [ "authorization_code", "refresh_token", "urn:ietf:params:oauth:grant-type:device_code" ],
        code_challenge_methods_supported: [ "S256" ],
        token_endpoint_auth_methods_supported: [ "none", "client_secret_post", "client_secret_basic" ],
        scopes_supported: Scopes.for_oauth.map(&:name),
        client_id_metadata_document_supported: true,
        authorization_response_iss_parameter_supported: true,
        solidtrace_ingest_url: cli_ingest_url,
      }.compact
    end

    private

    def cli_ingest_url
      PublicUrls.cli_ingest_url(request.base_url)
    rescue URI::InvalidURIError
      nil
    end

    def require_oauth
      @issuer = Issuer.current
      head :not_found unless @issuer.on?
    end

    def allow_any_origin
      response.set_header("Access-Control-Allow-Origin", "*")
    end
  end
end

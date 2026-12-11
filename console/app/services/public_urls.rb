# frozen_string_literal: true

require "ipaddr"

module PublicUrls
  INGEST_PORT = 4000
  HTTPS_INGEST_PORT = 4443

  module_function

  def console_url(request_url = nil, settings: InstanceSetting.current, env: ENV)
    settings.console_url || console_url_fallback(request_url, env: env)&.fetch(:url)
  end

  def ingest_url(request_url = nil, settings: InstanceSetting.current, env: ENV)
    settings.ingest_url || ingest_url_fallback(request_url, settings: settings, env: env)&.fetch(:url)
  end

  def cli_ingest_url(request_url = nil, settings: InstanceSetting.current, env: ENV)
    url = ingest_url(request_url, settings: settings, env: env)
    return url unless url

    uri = URI(url)
    return url if uri.scheme == "https" || loopback?(uri.host)
    return url unless console_url(request_url, settings: settings, env: env).to_s.start_with?("https://")

    "https://#{uri.host}:#{HTTPS_INGEST_PORT}"
  end

  def loopback?(host)
    host = host.to_s.delete_prefix("[").delete_suffix("]")
    return true if host.casecmp?("localhost")

    IPAddr.new(host).loopback?
  rescue IPAddr::InvalidAddressError
    false
  end

  def console_url_fallback(request_url = nil, env: ENV)
    if (url = clean(env["CONSOLE_URL"]))
      { url: url, source: "CONSOLE_URL" }
    elsif (url = clean(request_url))
      { url: url, source: "request" }
    end
  end

  def ingest_url_fallback(request_url = nil, settings: InstanceSetting.current, env: ENV)
    if (url = clean(env["PUBLIC_INGEST_URL"]))
      { url: url, source: "PUBLIC_INGEST_URL" }
    elsif (console = console_url(request_url, settings: settings, env: env))
      uri = URI(console)
      { url: "#{uri.scheme}://#{uri.host}:#{INGEST_PORT}", source: "console_url" }
    end
  end

  def console_url_options(settings: InstanceSetting.current, env: ENV)
    url = console_url(settings: settings, env: env)
    return unless url

    uri = URI(url)
    { host: uri.host, port: uri.port, protocol: uri.scheme }
  end

  def link_options
    console_url_options || ActionMailer::Base.default_url_options
  end

  def https?
    Rails.application.config.force_ssl == true
  end

  def clean(url)
    url.to_s.strip.sub(%r{/+\z}, "").presence
  end

  def well_formed?(url, path:)
    uri = URI.parse(url)
    uri.is_a?(URI::HTTP) && uri.host.present? && uri.userinfo.nil? && uri.query.nil? && uri.fragment.nil? &&
      (path || uri.path.empty?)
  rescue URI::InvalidURIError
    false
  end
end

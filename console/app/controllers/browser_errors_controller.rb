# frozen_string_literal: true

class BrowserErrorsController < ApplicationController
  MAX_BYTES = 1.megabyte

  def create
    return head :content_too_large if request.content_length.to_i > MAX_BYTES

    body = request.raw_post
    return head :content_too_large if body.bytesize > MAX_BYTES

    head(ConsoleSentry.send_browser_envelope(body) ? :accepted : :no_content)
  rescue Sentry::ExternalError => e
    Rails.logger.warn("BrowserErrorsController couldn't send a browser's envelope: #{e.message}")
    head :bad_gateway
  end
end

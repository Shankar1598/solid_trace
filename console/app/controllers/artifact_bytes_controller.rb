# frozen_string_literal: true

class ArtifactBytesController < ApplicationController
  skip_before_action :refuse_frame
  before_action :open_file_as_full_page
  before_action :set_current_org

  FILE_HEADERS = %w[Content-Type Content-Range Accept-Ranges Content-Disposition ETag].freeze

  PAGE_POLICY = "sandbox allow-scripts; default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; " \
                "img-src data: blob:; font-src data:; media-src data: blob:; form-action 'none'; frame-ancestors 'self'; base-uri 'none'"

  def show
    file = @current_org.artifacts.find(params[:id].downcase)
    return redirect_to artifact_path(id: file.id), status: :see_other if file.html? && request.headers["Sec-Fetch-Dest"] != "iframe"

    response.headers.merge!("X-Content-Type-Options" => "nosniff", "Cache-Control" => "private", **policy_headers(file))
    return render plain: "Gone", status: :gone if file.deleted?

    keep_in_browser(file)
    return head :not_modified if request.if_none_match_etags.include?(response.headers["ETag"])

    stream_bytes(file)
  end

  private

  # A file is not a page, so its Organization does not become the last
  # used one, as a page's does.
  def page_opened? = false

  # A browser keeps the bytes of a page for its frame only: an open of the
  # file URL in a tab must come to this action again, to go to the
  # Artifact page.
  def policy_headers(file)
    return { "Content-Security-Policy" => "sandbox" } unless file.html?

    { "Content-Security-Policy" => PAGE_POLICY, "Vary" => "Sec-Fetch-Dest" }
  end

  def keep_in_browser(file)
    response.headers["ETag"] = %("#{file.sha256}")
    response.headers["Cache-Control"] = "private, max-age=31536000, immutable"
  end

  def stream_bytes(file)
    stream = ArtifactStream.open(id: file.id, range: request.headers["Range"])
    response.status = stream.status
    response.headers.merge!("Content-Type" => served_type(file), "Content-Disposition" => "inline", **stream.headers)
    self.response_body = stream
  rescue ArtifactStream::OutsideTheFile => e
    plain_answer("Range Not Satisfiable", :range_not_satisfiable, "Content-Range" => e.content_range)
  rescue ArtifactStream::Busy
    plain_answer("Too many Artifacts are loading at once. Try again shortly.", :service_unavailable, "Retry-After" => "1")
  rescue EventStore::Unavailable => e
    Rails.logger.error("Artifact bytes: #{e.message}")
    plain_answer("EventStore can't read the Artifact. Try again shortly.", :bad_gateway)
  end

  # EventStore keeps a text file only when it is UTF-8.
  def served_type(file)
    file.content_type.start_with?("text/") ? "#{file.content_type}; charset=utf-8" : file.content_type
  end

  def plain_answer(text, status, headers = {})
    FILE_HEADERS.each { |name| response.headers.delete(name) }
    response.headers.merge!("Cache-Control" => "private", **headers.compact)
    render plain: text, status: status
  end
end

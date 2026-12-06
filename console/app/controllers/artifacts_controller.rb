# frozen_string_literal: true

class EvidenceFilesController < ApplicationController
  layout "dashboard"

  before_action :set_current_org

  def index
    render inertia: "EvidenceFiles/Index", props: EvidenceFilesView.new(organization: @current_org, before: before).to_h
  end

  def show
    file = @current_org.evidence_files.find(params[:id].downcase)
    records = ReviewRecordsView.of_sessions(organization: @current_org, session_ids: [ file.agent_session_id ])
    render inertia: "EvidenceFiles/Show", props: {
      evidence_file: file.listed.merge(
        review_record: records&.dig(file.agent_session_id),
        review_record_known: !records.nil?,
        list_path: evidence_files_path(org_slug: @current_org.slug),
      ),
    }
  end

  private

  # The Cursor of an older page. A before that no page gave answers 404, as
  # an unknown page does.
  def before
    return nil if params[:before].blank?

    EvidenceFilesView::Cursor.parse(params[:before]) || raise(ActiveRecord::RecordNotFound)
  end
end

# frozen_string_literal: true

class SignedInClientsController < ApplicationController
  def destroy
    current_user.oauth_grants.where(revoked_at: nil).find(params[:id]).revoke!
    redirect_back_or_to user_settings_page, notice: "Signed-in client revoked"
  end
end

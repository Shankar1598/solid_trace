# frozen_string_literal: true

module ShowsRecoveryCodes
  extend ActiveSupport::Concern

  private

  def redirect_showing_recovery_codes(codes, continue_to:, **flash_messages)
    return redirect_to(continue_to, flash_messages) unless codes

    flash[:recovery_codes] = { "codes" => codes, "continue_to" => continue_to }
    redirect_to recovery_codes_path, flash_messages
  end
end

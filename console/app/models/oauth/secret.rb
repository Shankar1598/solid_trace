# frozen_string_literal: true

module Oauth
  module Secret
    BYTES = 32

    module_function

    def generate(prefix = "")
      prefix + SecureRandom.urlsafe_base64(BYTES)
    end

    def digest(secret)
      Digest::SHA256.hexdigest(secret)
    end

    def s256(verifier)
      Base64.urlsafe_encode64(Digest::SHA256.digest(verifier), padding: false)
    end
  end
end

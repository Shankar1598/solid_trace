# frozen_string_literal: true

module Oauth
  module DeviceCode
    GRANT_TYPE = "urn:ietf:params:oauth:grant-type:device_code"
    LASTS = 10.minutes
    KEPT_AFTER_EXPIRY = 1.hour
    INTERVAL = 5
    SLOW_DOWN = 5
    LETTERS = "BCDFGHJKLMNPQRSTVWXZ"
    LENGTH = 8
    USER_CODE = /\A[#{LETTERS}]{#{LENGTH}}\z/

    module_function

    def issue!(client_id:, scopes:, resource:, ip_address:)
      Code.where(kind: "device", expires_at: ...KEPT_AFTER_EXPIRY.ago).delete_all
      secret = Secret.generate
      user_code = new_user_code
      code = Code.create!(kind: "device", code_digest: Secret.digest(secret), client_id: client_id,
                          scopes: scopes.map(&:name), resource: resource, ip_address: ip_address,
                          poll_interval: INTERVAL, user_code_digest: Secret.digest(user_code), expires_at: LASTS.from_now)
      [ code, secret, display(user_code) ]
    end

    def find_waiting(typed)
      user_code = typed.to_s.upcase.gsub(/[\s-]/, "")
      return unless USER_CODE.match?(user_code)

      live.find_by(user_code_digest: Secret.digest(user_code), oauth_grant_id: nil, denied_at: nil, used_at: nil)
    end

    def live
      Code.where(kind: "device").where("expires_at > ?", Time.current)
    end

    def new_user_code
      loop do
        user_code = Array.new(LENGTH) { random_letter }.join
        return user_code unless live.exists?(user_code_digest: Secret.digest(user_code))
      end
    end

    def random_letter
      LETTERS[SecureRandom.random_number(LETTERS.length)]
    end

    def display(user_code)
      user_code.scan(/.{4}/).join("-")
    end
  end
end

# frozen_string_literal: true

# A frame on a Console page can load only Console URLs. Thus an HTML
# Artifact in its frame cannot go to another host with data in the URL.
# The bytes route sets its own policy, and Rails then adds none.
Rails.application.configure do
  config.content_security_policy do |policy|
    policy.frame_src :self
  end
end

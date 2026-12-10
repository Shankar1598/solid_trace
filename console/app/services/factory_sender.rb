# frozen_string_literal: true

class FactorySender
  PATH = "/api/v1/senders"

  def initialize(user:, organization:, settings: InstanceSetting.current)
    @dispatcher = Dispatcher.new(user: user, organization: organization, settings: settings)
  end

  def create(name)
    answer = @dispatcher.request(:post, PATH, body: { name: name, factory: true })
    id = answer["id"] if answer.is_a?(Hash)
    secret = answer["secret"] if answer.is_a?(Hash)
    unless id.is_a?(String) && id.present? && secret.is_a?(String) && secret.present?
      raise Dispatcher::Unavailable, "The Dispatcher answered with no sender id or no secret."
    end

    [ id, secret ]
  end

  def delete(id)
    @dispatcher.request(:delete, "#{PATH}/#{ERB::Util.url_encode(id)}")
  rescue Dispatcher::Refused => e
    raise unless e.status == 404
  end
end

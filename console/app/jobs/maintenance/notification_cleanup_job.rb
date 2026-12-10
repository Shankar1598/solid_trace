# frozen_string_literal: true

module Maintenance
  class NotificationCleanupJob < ApplicationJob
    queue_as :default

    MESSAGE_RETENTION = 30.days

    def perform
      Notification.where(status: [ :sent, :skipped ], updated_at: ...1.day.ago).delete_all
      Notification.exhausted.where(updated_at: ...7.days.ago).delete_all
      MonitorRun.prune
      [ EventStoreMessage, ConsoleMessage ].each do |model|
        model.where(created_at: ...MESSAGE_RETENTION.ago).delete_all
      end
    end
  end
end

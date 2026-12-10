# frozen_string_literal: true

class RetryProcessingEventStoreMessages < ActiveRecord::Migration[8.1]
  def up
    execute "UPDATE event_store_messages SET status = 0 WHERE status = 1"
  end

  def down
  end
end

# frozen_string_literal: true

class AddLogsReadThreadsToInstanceSettings < ActiveRecord::Migration[8.1]
  def change
    add_column :instance_settings, :logs_read_threads, :integer, default: 0, null: false
  end
end

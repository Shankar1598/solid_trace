# frozen_string_literal: true

class AddLogAllReadsToInstanceSettings < ActiveRecord::Migration[8.1]
  def change
    add_column :instance_settings, :log_all_reads, :boolean, default: false, null: false
  end
end

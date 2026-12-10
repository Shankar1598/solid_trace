# frozen_string_literal: true

class AddLocalCacheHoursToInstanceSettings < ActiveRecord::Migration[8.1]
  def change
    add_column :instance_settings, :local_cache_hours, :integer, default: 24, null: false
  end
end

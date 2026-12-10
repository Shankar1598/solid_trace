# frozen_string_literal: true

class AddRedactionPatternsToInstanceSettings < ActiveRecord::Migration[8.1]
  def change
    add_column :instance_settings, :redaction_patterns, :json, null: false, default: []
  end
end

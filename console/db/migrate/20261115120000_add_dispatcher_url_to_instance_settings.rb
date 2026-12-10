# frozen_string_literal: true

class AddDispatcherUrlToInstanceSettings < ActiveRecord::Migration[8.1]
  def change
    add_column :instance_settings, :dispatcher_url, :string
  end
end

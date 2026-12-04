# frozen_string_literal: true

class AddMetaOrganizationToInstanceSettings < ActiveRecord::Migration[8.1]
  def change
    add_column :instance_settings, :meta_organization_seeded, :boolean, default: false, null: false
    add_reference :instance_settings, :meta_organization, foreign_key: { to_table: :organizations, on_delete: :nullify }
  end
end

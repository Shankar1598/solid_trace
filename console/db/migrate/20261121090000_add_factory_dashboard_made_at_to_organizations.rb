# frozen_string_literal: true

class AddFactoryDashboardMadeAtToOrganizations < ActiveRecord::Migration[8.1]
  def change
    add_column :organizations, :factory_dashboard_made_at, :datetime
  end
end

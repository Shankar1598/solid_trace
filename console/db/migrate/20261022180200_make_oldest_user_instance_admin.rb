# frozen_string_literal: true

class MakeOldestUserInstanceAdmin < ActiveRecord::Migration[8.1]
  class User < ActiveRecord::Base
    self.table_name = "users"
  end

  def up
    User.order(:created_at, :id).first&.update_columns(instance_admin: true)
  end

  def down
  end
end

# frozen_string_literal: true

require "test_helper"
require "webmock/minitest"

class DispatcherReadTest < ActiveSupport::TestCase
  include DispatcherRunsHelper

  DISPATCHER = "http://10.100.0.3:8080"

  setup do
    @organization = create(:organization, slug: "acme", dispatcher_url: DISPATCHER)
    @user = create(:user)
    @organization.organization_users.create!(user: @user, role: :member)
  end

  test "an older Dispatcher whose status does not answer in time still needs an upgrade" do
    stub_old_dispatcher(DISPATCHER)
    stub_request(:get, "#{DISPATCHER}/api/v1/status").to_timeout

    read = DispatcherRead.of(user: @user, organization: @organization, needs: "more") do |dispatcher|
      dispatcher.run_rows(from: 1.day.ago, to: Time.current, limit: 1)
    end

    assert_equal({ state: "upgrade", title: "The Dispatcher needs an upgrade",
                   message: "The Dispatcher at #{DISPATCHER} is a version that Console could not read. " \
                            "This page needs #{Dispatcher::NEEDED_VERSION} or later." }, read.notice)
  end
end

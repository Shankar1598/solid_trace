# frozen_string_literal: true

module InertiaShare
  extend ActiveSupport::Concern

  included do
    inertia_share do
      {
        current_user: current_user&.as_json(only: [ :id, :name, :email, :instance_admin ]),
        current_org: @current_org&.as_json(only: [ :id, :name, :slug ]),
        organizations: @current_org && current_user.organizations_by_name.map { |o| { name: o.name, slug: o.slug } },
        org_projects: @current_org&.projects&.order(:name)&.map { |p| { name: p.name, slug: p.slug } },
        org_dashboards: @current_org&.dashboards&.order(:name)&.map { |d| { id: d.id, name: d.name } },
        org_monitors: @current_org&.monitors&.order(:name)&.map { |m| { id: m.id, name: m.name } },
        factory_on: current_user.present? && Dispatcher.on?(@current_org),
        test_runs_on: current_user.present? && @current_org.present? && @current_org.test_runs_open_to?(current_user),
        browser_errors: current_user.present? && ConsoleSentry.browser_errors? ?
          { release: Sentry.configuration.release, environment: Sentry.configuration.environment } : nil,
        flash: {
          notice: flash[:notice],
          alert: flash[:alert],
        },
      }
    end
  end
end

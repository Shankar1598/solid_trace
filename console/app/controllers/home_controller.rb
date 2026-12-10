# frozen_string_literal: true

class HomeController < ApplicationController
  def index
    flash.keep
    if (organization = home_organization)
      redirect_to overview_path(org_slug: organization.slug)
    else
      redirect_to new_organization_path
    end
  end
end

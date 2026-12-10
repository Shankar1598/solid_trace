# frozen_string_literal: true

require_relative "boot"

require "rails/all"

Bundler.require(*Rails.groups)

module SolidTrace
  class Application < Rails::Application
    config.load_defaults 8.1

    config.x.tries_allowed = 10

    config.autoload_lib(ignore: %w[assets tasks core_ext puma])

    Dir[Rails.root.join("lib", "core_ext", "**", "*.rb")].each do |file|
      require file
    end
  end
end

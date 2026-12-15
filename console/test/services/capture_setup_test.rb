# frozen_string_literal: true

require "test_helper"

class CaptureSetupTest < ActiveSupport::TestCase
  RELEASES = "https://github.com/Shankar1598/solid_trace/releases"

  setup do
    @organization = create(:organization)
  end

  test "a release tag, with or without a prerelease suffix, gives that release's CLI, the marketplace at that tag and no note" do
    [ "v0.19.0", "v0.20.0-rc.1", "v1.2.3-beta.2-x" ].each do |version|
      page = props(version)

      assert_equal "curl -fsSL #{RELEASES}/download/#{version}/install.sh | sh", page[:install_command], version
      assert_equal "claude plugin marketplace add Shankar1598/solid_trace##{version} --sparse .claude-plugin cli/plugin",
                   page[:plugin_commands].first, version
      assert_equal version, JSON.parse(page[:managed_settings]).dig("extraKnownMarketplaces", "solidtrace", "source", "ref"), version
      assert_nil page[:version_note], version
    end
  end

  test "a version that is not exactly a release tag gives the newest release's CLI, the marketplace with no ref and a note" do
    [ "dev", "v0.19", "xv0.19.0", "v0.19.0y", "v0.19.0 extra", "v1.2.3;id", "v1.2.3\nid", "v0.19.0-", "" ].each do |version|
      page = props(version)

      assert_equal "curl -fsSL #{RELEASES}/latest/download/install.sh | sh", page[:install_command], version.inspect
      assert_equal "claude plugin marketplace add Shankar1598/solid_trace --sparse .claude-plugin cli/plugin",
                   page[:plugin_commands].first, version.inspect
      assert_equal({ "source" => "github", "repo" => "Shankar1598/solid_trace", "sparsePaths" => [ ".claude-plugin", "cli/plugin" ] },
                   JSON.parse(page[:managed_settings]).dig("extraKnownMarketplaces", "solidtrace", "source"), version.inspect)
      assert page[:version_note].present?, version.inspect
    end
  end

  test "a release's setup command and install prompt take the script and the guide at its tag, and give the tag and only the Console URL" do
    page = props("v0.28.0")

    assert_equal "curl -fsSL https://raw.githubusercontent.com/Shankar1598/solid_trace/v0.28.0/cli/setup-claude-code.sh | " \
                 "SOLIDTRACE_AUTO_UPDATE=1 SOLIDTRACE_VERSION=v0.28.0 SOLIDTRACE_CONSOLE_URL=https://solidtrace.example.com sh",
                 page[:setup_command]
    assert_includes page[:install_prompt], "https://raw.githubusercontent.com/Shankar1598/solid_trace/v0.28.0/cli/plugin/INSTALL.md"
    assert_includes page[:install_prompt], "version v0.28.0,"
    assert_includes page[:install_prompt], "Console URL https://solidtrace.example.com."
    assert_not_includes page[:install_prompt], "Ingest URL"
  end

  test "a development build's setup command and install prompt take the script and the guide of main, with no version" do
    page = props("dev")

    assert_equal "curl -fsSL https://raw.githubusercontent.com/Shankar1598/solid_trace/main/cli/setup-claude-code.sh | " \
                 "SOLIDTRACE_AUTO_UPDATE=1 SOLIDTRACE_CONSOLE_URL=https://solidtrace.example.com " \
                 "SOLIDTRACE_INGEST_URL=https://solidtrace.example.com:4443 sh",
                 page[:setup_command]
    assert_includes page[:install_prompt], "https://raw.githubusercontent.com/Shankar1598/solid_trace/main/cli/plugin/INSTALL.md"
    assert_includes page[:install_prompt], "version the newest release,"
    assert_not_includes page[:install_prompt], "dev"
  end

  test "a release's login command takes only the Console URL, and a development build's also the Ingest URL" do
    assert_equal "solidtrace login https://solidtrace.example.com", props("v0.33.0")[:login_command]
    # A development build installs the newest release's CLI, which can be older than Console's Ingest URL metadata.
    dev = props("dev")
    assert_equal "solidtrace login --ingest-url https://solidtrace.example.com:4443 https://solidtrace.example.com",
                 dev[:login_command]
    assert_includes dev[:install_prompt], "Ingest URL https://solidtrace.example.com:4443 (give it to solidtrace login with --ingest-url)"
  end

  test "the setup command and the install prompt turn on auto-update" do
    page = props("v0.28.0")

    assert_includes page[:setup_command], "SOLIDTRACE_AUTO_UPDATE=1"
    assert_includes page[:install_prompt], "Turn on auto-update."
  end

  test "the setup command quotes a URL for the shell" do
    page = CaptureSetup.props(organization: @organization, version: "v0.28.0",
                              console_url: "https://x.example.com/$(id)", ingest_url: "https://solidtrace.example.com:4443")

    assert_includes page[:setup_command], "SOLIDTRACE_CONSOLE_URL=https://x.example.com/\\$\\(id\\) sh"
  end

  private

  def props(version)
    CaptureSetup.props(organization: @organization, version: version,
                       console_url: "https://solidtrace.example.com", ingest_url: "https://solidtrace.example.com:4443")
  end
end

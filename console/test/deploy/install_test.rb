# frozen_string_literal: true

require "test_helper"
require "open3"

class InstallTest < ActiveSupport::TestCase
  INSTALL = Rails.root.join("../deploy/install")
  KEY = "0123456789abcdef0123456789abcdef"

  setup do
    @dir = Dir.mktmpdir
    FileUtils.cp(INSTALL, @dir)
  end

  teardown do
    FileUtils.remove_entry(@dir)
  end

  test "a first install writes the Meta Project's DSN, made from its key, and a 5% sample rate" do
    env = write_env

    key = env.fetch("META_PROJECT_KEY")
    assert_match(/\A\h{32}\z/, key)
    assert_equal "http://#{key}@127.0.0.1:4000/0", env["SENTRY_DSN"]
    assert_equal "0.05", env["SENTRY_TRACES_SAMPLE_RATE"]
    assert_equal %w[META_PROJECT_KEY SECRET_KEY_BASE SENTRY_DSN SENTRY_TRACES_SAMPLE_RATE
      SOLIDTRACE_CLICKHOUSE_MEMORY_BYTES SOLIDTRACE_CLICKHOUSE_PASSWORD], env.keys.sort
  end

  test "an install from before gets the DSN of the key it has, and a run again keeps what an operator changed" do
    File.write(env_file, "SECRET_KEY_BASE=abc\nMETA_PROJECT_KEY=#{KEY}\n")

    assert_equal "http://#{KEY}@127.0.0.1:4000/0", write_env["SENTRY_DSN"]

    File.write(env_file, File.read(env_file).sub("SENTRY_TRACES_SAMPLE_RATE=0.05", "SENTRY_TRACES_SAMPLE_RATE=0.5"))
    lines = File.read(env_file).lines
    env = write_env
    assert_equal [ "0.5", KEY, "abc" ], env.values_at("SENTRY_TRACES_SAMPLE_RATE", "META_PROJECT_KEY", "SECRET_KEY_BASE")
    assert_equal lines, File.read(env_file).lines
  end

  test "after an upgrade, the install deletes the older images of its services and keeps the release before" do
    images = %w[
      ghcr.io/shankar1598/solid-trace-console:v0.28.0 ghcr.io/shankar1598/solid-trace-console:v0.29.3
      ghcr.io/shankar1598/solid-trace-console:v0.30.0 ghcr.io/shankar1598/solid-trace-console:<none>
      ghcr.io/shankar1598/solid-trace-event-store:v0.28.0 ghcr.io/shankar1598/solid-trace-event-store:v0.30.0
      clickhouse/clickhouse-server:26.8.34.13 clickhouse/clickhouse-server:26.8.57.3
      caddy:2.11.8-alpine caddy:2.11.9-alpine
    ]
    # The fake docker lists the images of a repository, records each delete,
    # and refuses to delete the old ClickHouse, as when a container uses it.
    script = <<~'BASH'
      source "$1"
      as_root() { "$@"; }
      compose() {
        printf '%s\n' ghcr.io/shankar1598/solid-trace-console:v0.30.0 ghcr.io/shankar1598/solid-trace-event-store:v0.30.0 \
          clickhouse/clickhouse-server:26.8.57.3 caddy:2.11.9-alpine
      }
      docker() {
        case "$1 $2" in
          "image ls") grep "^$3:" "$IMAGES" ;;
          "image rm") [[ $3 == clickhouse/clickhouse-server:26.8.34.13 ]] && return 1; echo "$3" >> "$DELETED" ;;
          *) exit 97 ;;
        esac
      }
      remove_old_images v0.29.3
    BASH
    File.write(File.join(@dir, "images"), images.join("\n") + "\n")
    deleted = File.join(@dir, "deleted")
    FileUtils.touch(deleted)
    output, status = Open3.capture2e({ "IMAGES" => File.join(@dir, "images"), "DELETED" => deleted },
      "bash", "-c", script, "install", File.join(@dir, "install"))

    assert status.success?, output
    assert_equal %w[caddy:2.11.8-alpine ghcr.io/shankar1598/solid-trace-console:v0.28.0
      ghcr.io/shankar1598/solid-trace-event-store:v0.28.0], File.read(deleted).lines.map(&:chomp).sort
    assert_includes output, "Deleted the images of older releases"
    refute_includes output, "clickhouse-server:26.8.34.13"
  end

  test "a first install deletes no image" do
    script = <<~'BASH'
      source "$1"
      as_root() { "$@"; }
      compose() { echo ghcr.io/shankar1598/solid-trace-console:v0.30.0; }
      docker() { [[ "$1 $2" == "image ls" ]] && { echo ghcr.io/shankar1598/solid-trace-console:v0.30.0; return; }; exit 97; }
      remove_old_images ""
    BASH
    output, status = Open3.capture2e("bash", "-c", script, "install", File.join(@dir, "install"))

    assert status.success?, output
    assert_empty output
  end

  private

  def env_file
    File.join(@dir, ".env")
  end

  def write_env
    script = 'sudo() { exit 97; }; docker() { exit 97; }; source "$1" && write_env'
    output, status = Open3.capture2e("bash", "-c", script, "install", File.join(@dir, "install"))
    assert status.success?, output
    File.read(env_file).lines.to_h { |line| line.chomp.split("=", 2) }
  end
end

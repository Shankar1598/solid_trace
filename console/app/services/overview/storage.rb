# frozen_string_literal: true

class Overview
  class Storage
    def initialize(answer:)
      @storage = answer&.dig("storage")
    end

    def to_h
      return unless @storage

      limit, local = @storage["disk_limit_bytes"].to_i, @storage["local_bytes"].to_i
      {
        whole_install: true,
        local_bytes: local,
        disk_limit_bytes: limit,
        limit_share: limit.positive? ? (local.to_f / limit).round(4) : nil,
        disk_bytes: @storage["disk_bytes"].to_i,
        free_bytes: @storage["free_bytes"].to_i,
        bucket: @storage["bucket"] == true,
        bucket_bytes: @storage["bucket_bytes"].to_i,
        growth_bytes_per_day: @storage["growth_bytes_per_day"].to_f.round,
        projected_local_bytes: @storage["projected_local_bytes"].to_i,
        stays_under_limit: @storage["stays_under_limit"] == true,
        days_until_limit: @storage["days_until_limit"]&.floor,
        old_files: old_files,
      }
    end

    private

    def old_files
      old = @storage["old_files"]
      return unless old

      {
        files: old["files"].to_i, local_bytes: old["local_bytes"].to_i,
        newest_day: old["newest_day"], passes_retention_on: old["passes_retention_on"],
      }
    end
  end
end

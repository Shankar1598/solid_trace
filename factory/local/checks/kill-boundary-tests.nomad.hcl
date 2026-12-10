job "kill-boundary-tests" {
  type = "batch"

  group "check" {
    restart {
      attempts = 0
      mode     = "fail"
    }

    reschedule {
      attempts  = 0
      unlimited = false
    }

    task "tests" {
      driver = "raw_exec"

      config {
        command = "/opt/factory-checks/killboundary.test"
        args    = ["-test.v", "-test.count=1"]
      }

      env {
        KILLBOUNDARY_REQUIRED = "1"
        KILLBOUNDARY_RUN_USER = "agent"
        TMPDIR                = "/tmp"
      }

      resources {
        cpu    = 100
        memory = 128
      }
    }
  }
}

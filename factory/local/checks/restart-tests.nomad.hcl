job "restart-tests" {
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
        command = "/opt/factory-checks/wrapper.test"
        args = [
          "-test.v", "-test.count=1", "-test.timeout=4m",
          "-test.run", "Restart|Restore|PersonsPush|LostMachine|TheFourthLost|EndsForAnotherReason|WaitForAMachine|PreemptionDuringATakeOver",
        ]
      }

      env {
        KILLBOUNDARY_REQUIRED = "1"
        FACTORYTEST_RUN_USER  = "agent"
        TMPDIR                = "/tmp"
      }

      resources {
        cpu    = 500
        memory = 512
      }
    }
  }
}

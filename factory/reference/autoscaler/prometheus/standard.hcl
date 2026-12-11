# The Prometheus policy of one machine kind (docs/factory.md, "The Prometheus policy"). Use it in
# place of policies/standard.hcl when the pool must go down to no VM (min = 0), or when the Nomad
# APM does not scale a group in your cluster (cluster check 4 of the build).
#
# It reads the Dispatcher's count of the Executions of task Runs of the kind (GET /metrics):
# the ones that wait for a VM and the ones on a VM. The pass-through strategy takes that count as
# the number of VMs that the group must have, between min and max. The count does not come from
# the VMs, so a pool with no VM gets its first VM when a Run waits for one. Each Run takes all the
# memory of one VM, so the pool has one VM for each Execution and no free VM: the first Run of an
# idle pool waits for a new VM (about two minutes). To keep a free VM, divide the sum by 0.7 in the
# query, in ceil(...), as the main policy's target of 70% does.
#
# After each change of the group's size, the Autoscaler does nothing for the cooldown, also when a
# Run waits. So the cooldown is short: a Run that waits for an answer gives back its VM, and the
# next Execution must not wait 5 minutes for a new one. The empty node selector removes only a VM
# that has no allocation, so a short cooldown never stops a Run.
#
# It needs the "prometheus" apm block of autoscaler.hcl, and the Prometheus of
# autoscaler/docker-compose.yml, with prometheus.yml. Change machine_kind in the query, and
# the name of the policy, the node pool and the group, as for the main policy.

scaling "factory-standard" {
  enabled = true
  type    = "cluster"
  min     = 0
  max     = 10

  policy {
    evaluation_interval  = "30s"
    cooldown             = "1m"
    cooldown_on_scale_up = "1m"

    check "executions" {
      source = "prometheus"
      query  = "sum(solidtrace_factory_executions{machine_kind=\"standard\"})"

      strategy "pass-through" {}
    }

    target "gce-mig" {
      project  = "my-project"
      zone     = "europe-west1-b"
      mig_name = "factory-agents-standard"

      node_pool              = "standard"
      node_selector_strategy = "empty"
      node_drain_deadline    = "5m"
      node_purge             = "true"
    }
  }
}

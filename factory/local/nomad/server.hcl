# ACLs do not stop a node registration. So client introduction is strict: a client
# registers only with an introduction token. The stack script makes one for the agent
# machine's client and puts it in a file that only root on the agent machine can read.
# A Nomad client that the run user starts cannot register, so the server never places
# a Run's task on it.

data_dir  = "/nomad/data"
bind_addr = "0.0.0.0"

advertise {
  http = "{{ GetInterfaceIP \"eth0\" }}"
  rpc  = "{{ GetInterfaceIP \"eth0\" }}"
  serf = "{{ GetInterfaceIP \"eth0\" }}"
}

server {
  enabled          = true
  bootstrap_expect = 1

  client_introduction {
    enforcement = "strict"
  }
}

client {
  enabled = false
}

acl {
  enabled = true
}

disable_update_check = true

# frozen_string_literal: true

module McpTools
  class ListMachines < Base
    include RunTool

    COLUMNS = %w[
      vm purpose state error machine_kind zone created_at run run_title run_state person branch project run_started_at link
    ].freeze

    description <<~TEXT.squish
      Lists the VMs that run now for the dev environments and the factory of an Organization, the idle ones too, as the Machines page shows them.
      machines is a table: columns, each with its name, and rows, one for each VM, with a cell for each column in that order.
      purpose is environment (the VM of one person's dev environment) or agent (a factory VM, which the Runs use one after the other).
      state is starting, in_use, idle, lost (the VM does not answer), deleting or failed (its create or delete failed: error says why, and the Dispatcher tries it again).
      zone is given only when a Run told it, and created_at only for the VM of a dev environment.
      run, run_title, run_state, person (the name of who started the Run), branch (the Run's base branch), project, run_started_at and link (the Run page)
      are of the Run that has the VM. A VM with none of them has no Run: it is idle, or a Run of another Organization uses it.
      A column with no value in any row is left out. #{Table::CUT}; the VM and the Run id stay whole.
      runner_error is given when the Dispatcher could not read the machines from its Runner. Then idle VMs are missing, and a lost VM can show as in_use.
      get_run reads the Run of a VM, and stop_run stops it: the stop of a dev environment deletes its VM.
    TEXT
    read_only!
    needs_factory!
    takes_organization

    def run
      read = answered(DispatcherRead.of_machines(user: user, organization: organization, reader: "This tool", limits: {}))
      answer = { machines: Table.of(read.machines.map { |machine| row_of(machine) }, COLUMNS, whole: %w[vm run]) }
      if read.runner_error
        answer[:runner_error] = "Idle VMs are missing: the Dispatcher could not read the machines from its Runner (#{read.runner_error})."
      end
      json(answer, link: links.machines(organization))
    end

    private

    def row_of(machine)
      run = machine["run"]
      return machine.except("run") unless run

      machine.merge("run" => run["id"], "run_title" => run["title"], "run_state" => run["state"], "person" => run.dig("started_by", "name"),
        "branch" => run["base_branch"], "project" => run["project"], "run_started_at" => run["started_at"], "link" => links.run(organization, run["id"]))
    end
  end
end

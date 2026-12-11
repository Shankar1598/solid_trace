# Unreleased

The notes of the changes since v0.30.1. At the next tag, rename this file to `<tag>.md`, add the notes of the other changes, and add the Release record.

## Changed

- **A dev environment keeps your work on a data disk.** Each person has one data disk for each Project, base branch and machine kind: a persistent disk with the checkout, the home and the Docker data (the database state of the dev stack too). Each dev VM boots from a new boot disk of the agent image, so a new image reaches each dev environment, and mounts the data disk read-write. A stop deletes the VM and keeps the data disk. The next dev environment of the same Project, branch and machine kind gets that disk, and keeps the checkout as you left it: its branch, the changes that you did not commit and the files that git ignores. It does not clone, restore or pull, and its shell says "your checkout, home and Docker data from <run id> are on this VM as you left them". A dev environment on a new data disk (the first one, or a second one at the same time) clones and restores the last save, as before. `--fresh` (MCP `fresh`) starts on a new empty data disk and restores nothing. A new VM that replaces a lost one gets the same data disk, so the database state stays. A dev environment that you start right after a stop waits until the VM of the stopped one is deleted, and then gets its disk. The Dispatcher deletes a free data disk 30 days after its last use (`DISPATCHER_ENVIRONMENT_DISK_KEEP`), and a free disk that no VM used at once. The Run page and `get_run` show the data disk: its name, the Run that made it, new or reused, if a VM used it, if the next dev environment gets it, and its delete time while it is free. `solidtrace env list` gives its name.
- **A dev environment whose setup command fails gives you the shell.** Before, the dev environment ended with "the setup failed". Now the shell starts, and its first line says that the setup command failed, with its exit status and the path of its output. The data disk keeps the data that made the setup fail, so each next dev environment of the key could fail the same way: fix the cause in the shell, or start with `--fresh`. A stop or a limit during the setup ends the dev environment, as before.
- **No dev VM gets the boot disk of an earlier VM.** Before, a new dev VM got the boot disk of the last VM of the branch, read only. That disk had the root partition UUID of the new VM's own boot disk, so the kernel could mount it as `/`, and the dev environment stayed at "waiting for a VM". A data disk has no partition table, so the kernel cannot take it as the root.
- **A dev environment does not start on the boot disk.** When `/workspace` or the run user's home is not a mount point (the VM's image has no data disk unit, or the unit mounted nothing), the dev environment ends with "the VM has no data disk". The stop deletes the boot disk, so work there would be lost.
- **The terminal stays when you delete the Project's folder in it.** Before, when you deleted the Project's folder in the shell of a dev environment or the terminal of a take-over (for example, with a checkout of a branch that does not have the folder), the wrapper's calls to hc failed. After 3 seconds, the wrapper took the terminal as gone, and ended the terminal and its Execution. Now the wrapper calls hc from `/`.
- **A VM create that waits does not say that it failed.** When the zone of a used data disk has no Spot capacity, the Run's reason is "waiting for a VM: waiting for Spot capacity in <zone>", and the Dispatcher tries again each minute. The wait for the delete of the old VM that has the data disk, and the wait for the default branch of the Project's repository, read the same. A wait writes no warning Log. A forge error at the read of the default branch is a failure. A create that fails shows the command's output, with no "exit status N", or its exit status when it has no output.

## Upgrading from v0.30.1

1. Back up the Dispatcher's database (the Docker volume `solid-trace-factory_dispatcher-data` and the encryption key). At its start, the Dispatcher does 2 schema steps:

   - Step 53 drops the columns `previous_*` of `vms`.
   - Step 54 makes the table `disks` again, for data disks. It keeps no row of the old table: the Dispatcher no longer deletes the old disks of deleted dev VMs (step 6 below).

   A Dispatcher of v0.30.1 refuses the changed database, so a rollback needs the backup.

2. Bake a new agent VM image for the dev pools with the recipe of this release (`factory/image/agent-vm.sh`). It has the boot unit `factory-data-disk.service`, which formats and mounts the data disk before containerd, Docker and Nomad. Then point the instance template of each environment group at the new image: make a new template with the image, and set it on the group (for example `gcloud compute instance-groups managed set-instance-template <group> --template <new template> --zone <zone>`). A dev VM of an image with no unit has no data disk at `/workspace`, so the wrapper of this release ends each dev environment on it with "the VM has no data disk", and no work goes to the boot disk. The Docker data is on the data disk, so the first start on a new data disk pulls the Docker images again, also the images that the image bake pulled. Later starts on the same disk keep them.
3. Copy the new `factory/reference/environment-vm` to `/etc/solid-trace-factory/environment-vm`.
4. In `dispatcher.env`, change the create command to:

   ```bash
   DISPATCHER_ENVIRONMENT_CREATE=/etc/solid-trace-factory/environment-vm create {vm} {kind} {data_disk}
   ```

   The Dispatcher refuses to start with a create command that does not name `{data_disk}`: such a command makes VMs with no data disk. The scripts take exactly `create {vm} {kind} {data_disk}`.
5. Set the stateful policy of each environment group so that the delete of a VM deletes its boot disk, for example in Terraform: `stateful_disk { device_name = "<the boot disk's device name>", delete_rule = "ON_PERMANENT_INSTANCE_DELETION" }`. The data disk is not in the policy: the create gives it to each VM with auto-delete `NEVER`.
6. Change the disk permissions of the server VM's service account to those of [Environment pools](../factory.md#environment-pools). In v0.30.1, their IAM condition was `resource.name.extract("/disks/{name}").startsWith("env-") || resource.name.extract("/instances/{name}").startsWith("env-")`. Change it to `resource.name.extract("/disks/{name}").startsWith("data-")`, because the Dispatcher names each data disk `data-<run id>`, and the reference script makes and deletes the disk of that name. With the `env-` condition, the create of each new data disk fails. Give `compute.disks.create`, `compute.disks.get`, `compute.disks.delete` and `compute.disks.use` with that condition, and `compute.disks.list` and `compute.zoneOperations.get` with no condition. The reference script no longer reads an instance, an instance template or an image, so you can remove `compute.instances.get`, `compute.instances.attachDisk`, `compute.disks.useReadOnly`, `compute.instanceTemplates.get` and `compute.images.useReadOnly` from the account.
7. When no dev environment runs, delete the old disks of the dev VMs, whose names start with `env-`, in the dev pool's project. The Dispatcher no longer knows them. For example:

   ```bash
   gcloud compute disks list --filter="name ~ ^env-" --format="value(name,zone.basename())" |
     while read -r name zone; do gcloud compute disks delete "$name" --zone "$zone" --quiet; done
   ```

8. Change the setup command of each Factory file's `[environment]` so that it restores a database snapshot only when the database has no data. The Docker data now stays on the data disk, so a setup command that always restores the snapshot replaces the person's data at each start.

# Unreleased

The notes of the changes since v0.30.1. At the next tag, rename this file to `<tag>.md`, add the notes of the other changes, and add the Release record.

## Changed

- **Dev environments no longer mount `~/previous`.** A new dev VM always boots from its own boot disk. Before, the next dev environment of the same branch got the newest kept disk read only at `~/previous`. The kept disk is an old boot disk of the same image, with the same root partition UUID. When it was attached at the boot, the kernel could mount it as `/`, read only, and the VM did not join Nomad: the dev environment stayed at "waiting for a VM". Now the files of an ended dev environment stay on its kept disk for 7 days (`DISPATCHER_ENVIRONMENT_DISK_KEEP`). The Run page and `get_run` show the disk and its delete time, and an operator can attach it to a VM by hand to read the files. The Dispatcher deletes it at the end of the keep time, as before.

## Upgrading from v0.30.1

1. Copy the new `factory/reference/environment-vm` to `/etc/solid-trace-factory/environment-vm`. Its create no longer makes a boot disk in a kept disk's zone or attaches a disk.
2. `DISPATCHER_ENVIRONMENT_CREATE` can keep `{previous_disk}`: the Dispatcher makes it empty. You can remove it from the line.
3. The server VM's service account needs only `compute.disks.list`, `compute.disks.delete` and `compute.zoneOperations.get` for the kept disks. You can remove the permissions that only the create with a kept disk used: `compute.disks.get`, `compute.disks.create`, `compute.disks.use`, `compute.disks.useReadOnly`, `compute.instances.get`, `compute.instances.attachDisk`, `compute.instanceTemplates.get` and `compute.images.useReadOnly`.
4. Before the upgrade, stop each dev environment that runs or waits for a VM (`solidtrace env stop`, or `stop_run`). The stop saves the work that is not committed, and the next dev environment of the branch restores it. Reasons: a running dev VM can have a kept disk attached, and a Spot stop and start can boot it with the kept disk as the root; and a VM that the old create put in the group, in a kept disk's zone with no capacity, stays in the group, and the new create takes it as made.
5. After the upgrade, look in each environment group for an instance that the group lists but Google did not make (Compute Engine has no VM of that name), and delete it from the group. The Dispatcher deletes a kept disk only when no VM has it: a delete that fails is tried again each minute.

The Dispatcher's database drops the columns `previous_*` of the table `vms` by itself.

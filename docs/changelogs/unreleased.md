# Unreleased

The notes of the changes since v0.30.1. At the next tag, rename this file to `<tag>.md`, add the notes of the other changes, and add the Release record.

## Changed

- **Dev environments no longer mount `~/previous`.** A new dev VM always boots from its own boot disk. Before, the next dev environment of the same branch got the newest kept disk read only at `~/previous`. The kept disk is an old boot disk of the same image, with the same root partition UUID. When it was attached at the boot, the kernel could mount it as `/`, read only, and the VM did not join Nomad: the dev environment stayed at "waiting for a VM". Now the files of an ended dev environment stay on its kept disk for 7 days (`DISPATCHER_ENVIRONMENT_DISK_KEEP`). The Run page and `get_run` show the disk and its delete time, and an operator can attach it to a VM by hand to read the files. The Dispatcher deletes it at the end of the keep time, as before.

## Upgrading from v0.30.1

1. Copy the new `factory/reference/environment-vm` to `/etc/solid-trace-factory/environment-vm`. Its create no longer makes a boot disk in a kept disk's zone or attaches a disk.
2. `DISPATCHER_ENVIRONMENT_CREATE` can keep `{previous_disk}`: the Dispatcher makes it empty. You can remove it from the line.
3. The server VM's service account needs only `compute.disks.list`, `compute.disks.delete` and `compute.zoneOperations.get` for the kept disks. You can remove the permissions that only the create with a kept disk used: `compute.disks.get`, `compute.disks.create`, `compute.disks.use`, `compute.disks.useReadOnly`, `compute.instances.get`, `compute.instances.attachDisk`, `compute.instanceTemplates.get` and `compute.images.useReadOnly`.
4. A dev VM that has a kept disk attached at the upgrade keeps it until its delete. The delete of that kept disk fails while the VM has it, and the Dispatcher tries it again each minute until the VM is deleted.

The Dispatcher's database drops the columns `previous_*` of the table `vms` by itself.

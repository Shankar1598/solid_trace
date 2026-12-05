package factory

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// fakeCurl is curl for reference/environment-vm: the metadata server and the Compute Engine
// API of one group. It writes each API call to $FAKE/calls. The list of the group's instances
// is $FAKE/list, and fails as an HTTP error when $FAKE/list-fails is there. The operation's
// wait gives $FAKE/operation. The lookup of a disk gives $FAKE/disks, and fails when
// $FAKE/disks-fails is there. A call with no --max-time fails, and each limit goes to
// $FAKE/limits.
const fakeCurl = `#!/bin/sh
data="" url="" limit="" method=GET
while [ $# -gt 0 ]; do
  case "$1" in
  --data) data="$2"; shift ;;
  --max-time) limit="$2"; shift ;;
  -X) method="$2"; shift ;;
  -H) shift ;;
  -*) ;;
  *) url="$1" ;;
  esac
  shift
done
[ -n "$limit" ] || { echo "fake curl: no --max-time for $url" >&2; exit 2; }
echo "$limit" >>"$FAKE/limits"
case "$url" in
*/project/project-id) echo proj ;;
*/service-accounts/default/token) echo '{"access_token": "tok", "expires_in": 3599}' ;;
*/listManagedInstances*)
  echo "list $url" >>"$FAKE/calls"
  if [ -e "$FAKE/list-fails" ]; then echo '{"error": {"code": 503}}'; exit 22; fi
  cat "$FAKE/list" ;;
*/createInstances|*/deleteInstances)
  echo "${url##*/} $data" >>"$FAKE/calls"
  printf '{\n "selfLink": "https://compute.googleapis.com/compute/v1/projects/proj/regions/r/operations/op-1"\n}\n' ;;
*/aggregated/disks*)
  echo "$method disks $url" >>"$FAKE/calls"
  if [ -e "$FAKE/disks-fails" ]; then echo '{"error": {"code": 503}}'; exit 22; fi
  cat "$FAKE/disks" ;;
*/disks/*)
  echo "$method $url" >>"$FAKE/calls"
  printf '{\n "selfLink": "https://compute.googleapis.com/compute/v1/projects/proj/zones/z/operations/op-1"\n}\n' ;;
*/operations/op-1/wait) cat "$FAKE/operation" ;;
*) echo "fake curl: no answer for $url" >&2; exit 7 ;;
esac
`

// The reference script that makes and deletes a dev environment's VM, and deletes a kept disk,
// against a fake curl.
// Exit 0 is done. Only a lookup that succeeded and found no instance counts as absent, and
// only an instance of the VM's own name counts.
func TestTheReferenceEnvironmentVMScript(t *testing.T) {
	const (
		group = "https://compute.googleapis.com/compute/v1/projects/proj/regions/us-east1/" +
			"instanceGroupManagers/dev-us-east1"
		instance = "https://www.googleapis.com/compute/v1/projects/proj/zones/us-east1-a/instances/env-r1"
		list     = "list " + group + "/listManagedInstances?filter=name%3D%22env-r1%22"
		done     = "{\n \"status\": \"DONE\"\n}\n"
	)
	// The read makes Go's test cache see each change of the script.
	script := filepath.Join("reference", "environment-vm")
	if _, err := os.ReadFile(script); err != nil {
		t.Fatal(err)
	}
	listOf := func(url string) string {
		return "{\n \"managedInstances\": [\n  {\n   \"instance\": \"" + url + "\",\n   \"currentAction\": \"NONE\"\n  }\n ]\n}\n"
	}
	// The kept disks: of a VM in us-east1 (env-old, and env-r1 for a delete-disk), and of a VM
	// in us-west1.
	const (
		oldDisk   = "https://www.googleapis.com/compute/v1/projects/proj/zones/us-east1-c/disks/env-old"
		r1Disk    = "https://www.googleapis.com/compute/v1/projects/proj/zones/us-east1-b/disks/env-r1"
		westDisk  = "https://www.googleapis.com/compute/v1/projects/proj/zones/us-west1-a/disks/env-old"
		disksOld  = "GET disks https://compute.googleapis.com/compute/v1/projects/proj/aggregated/disks?filter=name%3D%22env-old%22"
		disksR1   = "GET disks https://compute.googleapis.com/compute/v1/projects/proj/aggregated/disks?filter=name%3D%22env-r1%22"
		withDisk  = `createInstances {"instances": [{"name": "env-r1", "preservedState": {"disks": {"previous": {"source": "` + oldDisk + `", "mode": "READ_ONLY", "autoDelete": "NEVER"}}}}]}`
		noneFound = "{\n \"items\": {}\n}\n"
	)
	disksOf := func(urls ...string) string {
		var b strings.Builder
		b.WriteString("{\n \"items\": {\n")
		for _, url := range urls {
			b.WriteString("  \"zones/z\": {\n   \"disks\": [\n    {\n     \"selfLink\": \"" + url + "\"\n    }\n   ]\n  },\n")
		}
		return b.String() + " }\n}\n"
	}
	for _, c := range []struct {
		name, op, list, operation string
		listFails, wantFail       bool
		wantCalls                 []string
		// previous is the create's kept disk, and disks the answer of the disk lookup.
		previous, disks string
		disksFails      bool
	}{
		{name: "a create with a kept disk", op: "create", previous: "env-old", list: "{}\n",
			disks: disksOf(westDisk, oldDisk), operation: done, wantCalls: []string{list, disksOld, withDisk}},
		// The disk is in another region: the create fails, and the Dispatcher tries it again.
		{name: "a create with a kept disk of another region", op: "create", previous: "env-old", list: "{}\n",
			disks: disksOf(westDisk), wantFail: true, wantCalls: []string{list, disksOld}},
		{name: "a create whose disk lookup fails", op: "create", previous: "env-old", list: "{}\n", disksFails: true,
			wantFail: true, wantCalls: []string{list, disksOld}},
		{name: "a delete of a kept disk", op: "delete-disk", disks: disksOf(r1Disk), operation: done,
			wantCalls: []string{disksR1, "DELETE " + r1Disk}},
		{name: "a delete of a kept disk that is absent", op: "delete-disk", disks: noneFound,
			wantCalls: []string{disksR1}},
		{name: "a delete of a kept disk whose lookup fails", op: "delete-disk", disksFails: true, wantFail: true,
			wantCalls: []string{disksR1}},
		{name: "a create", op: "create", list: "{}\n", operation: done,
			wantCalls: []string{list, `createInstances {"instances": [{"name": "env-r1"}]}`}},
		{name: "a create of a VM that exists", op: "create", list: listOf(instance), wantCalls: []string{list}},
		{name: "a delete", op: "delete", list: listOf(instance), operation: done,
			wantCalls: []string{list, `deleteInstances {"instances": ["` + instance +
				`"], "skipInstancesOnValidationError": true}`}},
		{name: "a delete of a VM that is absent", op: "delete", list: "{}\n", wantCalls: []string{list}},
		{name: "a create whose lookup fails", op: "create", listFails: true, wantFail: true,
			wantCalls: []string{list}},
		{name: "a delete whose lookup fails", op: "delete", listFails: true, wantFail: true,
			wantCalls: []string{list}},
		// The server's filter gave another instance: the delete does not delete it.
		{name: "a delete when the list has another VM", op: "delete", list: listOf(instance + "0"),
			wantCalls: []string{list}},
		{name: "a create when the list has another VM", op: "create", list: listOf(instance + "0"), operation: done,
			wantCalls: []string{list, `createInstances {"instances": [{"name": "env-r1"}]}`}},
		{name: "a create whose operation fails", op: "create", list: "{}\n",
			operation: "{\n \"status\": \"DONE\",\n \"error\": {\"errors\": [{\"code\": \"ZONE_RESOURCE_POOL_EXHAUSTED\"}]}\n}\n",
			wantFail:  true, wantCalls: []string{list, `createInstances {"instances": [{"name": "env-r1"}]}`}},
		// Google's operation is not done after the waits: the script fails, and the limits of
		// all its calls are under the Dispatcher's limit of a command.
		{name: "a create whose operation is never done", op: "create", list: "{}\n",
			operation: "{\n \"status\": \"RUNNING\"\n}\n", wantFail: true,
			wantCalls: []string{list, `createInstances {"instances": [{"name": "env-r1"}]}`}},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			must(t, os.Mkdir(filepath.Join(dir, "bin"), 0o755))
			must(t, os.WriteFile(filepath.Join(dir, "bin", "curl"), []byte(fakeCurl), 0o755))
			must(t, os.WriteFile(filepath.Join(dir, "list"), []byte(c.list), 0o644))
			must(t, os.WriteFile(filepath.Join(dir, "operation"), []byte(c.operation), 0o644))
			if c.listFails {
				must(t, os.WriteFile(filepath.Join(dir, "list-fails"), nil, 0o644))
			}
			must(t, os.WriteFile(filepath.Join(dir, "disks"), []byte(c.disks), 0o644))
			if c.disksFails {
				must(t, os.WriteFile(filepath.Join(dir, "disks-fails"), nil, 0o644))
			}
			// The Dispatcher gives {previous_disk} always, empty for none.
			cmd := exec.Command("sh", script, c.op, "env-r1", "dev-us-east1", c.previous)
			cmd.Env = append(os.Environ(), "PATH="+filepath.Join(dir, "bin")+":"+os.Getenv("PATH"), "FAKE="+dir,
				"FACTORY_ENVIRONMENT_POOLS=dev-us-west1=us-west1 dev-us-east1=us-east1")
			out, err := cmd.CombinedOutput()
			if failed := err != nil; failed != c.wantFail {
				t.Errorf("the script exits with %v, want a failure %v: %s", err, c.wantFail, out)
			}
			calls, _ := os.ReadFile(filepath.Join(dir, "calls"))
			if got, want := strings.TrimSpace(string(calls)), strings.Join(c.wantCalls, "\n"); got != want {
				t.Errorf("the calls are\n%s\nwant\n%s", got, want)
			}
			// The Dispatcher kills a command after 10 minutes (vmCommandWait): the script must
			// end before, also when each call takes its full limit.
			limits, _ := os.ReadFile(filepath.Join(dir, "limits"))
			total := 0
			for _, l := range strings.Fields(string(limits)) {
				n, err := strconv.Atoi(l)
				if err != nil {
					t.Fatalf("the limit %q is not a number of seconds", l)
				}
				total += n
			}
			if total >= 10*60 {
				t.Errorf("the calls can take %d seconds, want less than the Dispatcher's 600: %s", total, limits)
			}
		})
	}
}

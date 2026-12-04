package factory

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fakeCurl is curl for reference/environment-vm: the metadata server and the Compute Engine
// API of one group. It writes each API call to $FAKE/calls. The list of the group's instances
// is $FAKE/list, and fails as an HTTP error when $FAKE/list-fails is there. The operation's
// wait gives $FAKE/operation.
const fakeCurl = `#!/bin/sh
data="" url=""
while [ $# -gt 0 ]; do
  case "$1" in
  --data) data="$2"; shift ;;
  -H|-X) shift ;;
  -*) ;;
  *) url="$1" ;;
  esac
  shift
done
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
*/operations/op-1/wait) cat "$FAKE/operation" ;;
*) echo "fake curl: no answer for $url" >&2; exit 7 ;;
esac
`

// The reference script that makes and deletes a dev environment's VM, against a fake curl.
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
	for _, c := range []struct {
		name, op, list, operation string
		listFails, wantFail       bool
		wantCalls                 []string
	}{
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
			cmd := exec.Command("sh", script, c.op, "env-r1", "dev-us-east1")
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
		})
	}
}

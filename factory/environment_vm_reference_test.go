package factory

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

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
now="$(cat "$FAKE/clock")"
echo "$((now + limit))" >>"$FAKE/ends"
echo "$((now + 1))" >"$FAKE/clock"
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
  name="${url##*%3D%22}"
  name="${name%%%22}"
  if [ -e "$FAKE/disks-$name" ]; then cat "$FAKE/disks-$name"; else printf '{\n "items": {}\n}\n'; fi ;;
*/operations/op-1/wait)
  if ! grep -q '"DONE"' "$FAKE/operation"; then echo "$((now + limit))" >"$FAKE/clock"; fi
  cat "$FAKE/operation" ;;
*/disks/*)
  echo "$method $url" >>"$FAKE/calls"
  printf '{\n "selfLink": "https://compute.googleapis.com/compute/v1/projects/proj/zones/z/operations/op-1"\n}\n' ;;
*) echo "fake curl: no answer for $url" >&2; exit 7 ;;
esac
`

const fakeDate = "#!/bin/sh\ncat \"$FAKE/clock\"\n"

func TestTheReferenceEnvironmentVMScript(t *testing.T) {
	const (
		api      = "https://compute.googleapis.com/compute/v1/projects/proj"
		group    = api + "/regions/us-east1/instanceGroupManagers/dev-us-east1"
		www      = "https://www.googleapis.com/compute/v1/projects/proj"
		instance = www + "/zones/us-east1-a/instances/env-r1"
		list     = "list " + group + "/listManagedInstances?filter=name%3D%22env-r1%22"
		done     = "{\n \"status\": \"DONE\"\n}\n"
		r1Disk   = www + "/zones/us-east1-b/disks/env-r1"
		westDisk = www + "/zones/us-west1-a/disks/env-r1"
		disksR1  = "GET disks " + api + "/aggregated/disks?filter=name%3D%22env-r1%22"
		create   = `createInstances {"instances": [{"name": "env-r1"}]}`
	)
	script := filepath.Join("reference", "environment-vm")
	if _, err := os.ReadFile(script); err != nil {
		t.Fatal(err)
	}
	listOf := func(url string) string {
		return "{\n \"managedInstances\": [\n  {\n   \"instance\": \"" + url + "\",\n   \"currentAction\": \"NONE\"\n  }\n ]\n}\n"
	}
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
		disks                     string
		disksFails                bool
	}{
		{name: "a create", op: "create", list: "{}\n", operation: done, wantCalls: []string{list, create}},
		{name: "a create of a VM that exists", op: "create", list: listOf(instance), wantCalls: []string{list}},
		{name: "a create when the list has another VM", op: "create", list: listOf(instance + "0"), operation: done,
			wantCalls: []string{list, create}},
		{name: "a create whose lookup fails", op: "create", listFails: true, wantFail: true,
			wantCalls: []string{list}},
		{name: "a create whose operation fails", op: "create", list: "{}\n",
			operation: "{\n \"status\": \"DONE\",\n \"error\": {\"errors\": [{\"code\": \"ZONE_RESOURCE_POOL_EXHAUSTED\"}]}\n}\n",
			wantFail:  true, wantCalls: []string{list, create}},
		{name: "a create whose operation is never done", op: "create", list: "{}\n",
			operation: "{\n \"status\": \"RUNNING\"\n}\n", wantFail: true, wantCalls: []string{list, create}},
		{name: "a delete", op: "delete", list: listOf(instance), operation: done,
			wantCalls: []string{list, `deleteInstances {"instances": ["` + instance +
				`"], "skipInstancesOnValidationError": true}`}},
		{name: "a delete of a VM that is absent", op: "delete", list: "{}\n", wantCalls: []string{list}},
		{name: "a delete whose lookup fails", op: "delete", listFails: true, wantFail: true,
			wantCalls: []string{list}},
		{name: "a delete when the list has another VM", op: "delete", list: listOf(instance + "0"),
			wantCalls: []string{list}},
		{name: "a delete of a kept disk", op: "delete-disk", disks: disksOf(r1Disk), operation: done,
			wantCalls: []string{disksR1, "DELETE " + r1Disk}},
		{name: "a delete of a kept disk that is absent", op: "delete-disk", wantCalls: []string{disksR1}},
		{name: "a delete of a kept disk of another region", op: "delete-disk", disks: disksOf(westDisk),
			wantCalls: []string{disksR1}},
		{name: "a delete of a kept disk whose lookup fails", op: "delete-disk", disksFails: true, wantFail: true,
			wantCalls: []string{disksR1}},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			must(t, os.Mkdir(filepath.Join(dir, "bin"), 0o755))
			for name, body := range map[string]string{"curl": fakeCurl, "date": fakeDate} {
				must(t, os.WriteFile(filepath.Join(dir, "bin", name), []byte(body), 0o755))
			}
			files := map[string]string{"clock": "1000\n", "list": c.list, "operation": c.operation}
			if c.listFails {
				files["list-fails"] = ""
			}
			if c.disksFails {
				files["disks-fails"] = ""
			}
			if c.disks != "" {
				files["disks-env-r1"] = c.disks
			}
			for name, body := range files {
				must(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644))
			}
			// The Dispatcher makes {previous_disk} empty in an operator's create command.
			cmd := exec.Command("sh", script, c.op, "env-r1", "dev-us-east1", "")
			cmd.Env = append(os.Environ(), "PATH="+filepath.Join(dir, "bin")+":"+os.Getenv("PATH"), "FAKE="+dir,
				"FACTORY_ENVIRONMENT_POOLS=dev-us-west1=us-west1 dev-us-east1=us-east1")
			out, err := cmd.CombinedOutput()
			if failed := err != nil; failed != c.wantFail {
				t.Errorf("the script exits with %v, want a failure %v: %s", err, c.wantFail, out)
			}
			calls, _ := os.ReadFile(filepath.Join(dir, "calls"))
			if got := strings.TrimSpace(string(calls)); got != strings.Join(c.wantCalls, "\n") {
				t.Errorf("the calls are\n%s\nwant\n%s", calls, strings.Join(c.wantCalls, "\n"))
			}
			ends, _ := os.ReadFile(filepath.Join(dir, "ends"))
			for _, e := range strings.Fields(string(ends)) {
				n, err := strconv.Atoi(e)
				if err != nil {
					t.Fatalf("the end %q is not a number of seconds", e)
				}
				if n > 1000+10*60 {
					t.Errorf("a call can end %d seconds after the start, want at most the Dispatcher's 600", n-1000)
				}
			}
		})
	}
}

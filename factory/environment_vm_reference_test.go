package factory

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// fakeCurl is the Compute Engine API of one group, with its state in files: the group's list
// (list), what the list is after the nth create (after-create-n), the disks of each name
// (disks-NAME, an aggregated list), and the disks that a VM used (used-NAME).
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
operation() {
  printf '{\n "selfLink": "https://compute.googleapis.com/compute/v1/projects/proj/%s/operations/op-1"\n}\n' "$1"
}
case "$url" in
*/project/project-id) echo proj ;;
*/service-accounts/default/token) echo '{"access_token": "tok", "expires_in": 3599}' ;;
*/listManagedInstances*)
  echo "list $url" >>"$FAKE/calls"
  if [ -e "$FAKE/list-fails" ]; then echo '{"error": {"code": 503}}'; exit 22; fi
  cat "$FAKE/list" ;;
*/createInstances)
  echo "createInstances $data" >>"$FAKE/calls"
  n=$(($(cat "$FAKE/creates" 2>/dev/null || echo 0) + 1))
  echo "$n" >"$FAKE/creates"
  [ ! -e "$FAKE/after-create-$n" ] || cp "$FAKE/after-create-$n" "$FAKE/list"
  operation regions/r ;;
*/deleteInstances)
  echo "deleteInstances $data" >>"$FAKE/calls"
  printf '{}\n' >"$FAKE/list"
  operation regions/r ;;
*/aggregated/disks*)
  echo "$method disks $url" >>"$FAKE/calls"
  if [ -e "$FAKE/disks-fails" ]; then echo '{"error": {"code": 503}}'; exit 22; fi
  name="${url##*%3D%22}"
  name="${name%%%22}"
  if [ -e "$FAKE/disks-$name" ]; then cat "$FAKE/disks-$name"; else printf '{\n "items": {}\n}\n'; fi ;;
*/operations/op-1/wait)
  if ! grep -q '"DONE"' "$FAKE/operation"; then echo "$((now + limit))" >"$FAKE/clock"; fi
  cat "$FAKE/operation" ;;
*/instanceGroupManagers/*)
  echo "GET group" >>"$FAKE/calls"
  cat "$FAKE/group" ;;
*/zones/*/disks)
  echo "$method $url $data" >>"$FAKE/calls"
  name="$(printf '%s' "$data" | sed 's/.*"name": "\([^"]*\)".*/\1/')"
  zone="${url#*/zones/}"
  zone="${zone%%/*}"
  printf '{\n "items": {\n  "zones/%s": {\n   "disks": [\n    {\n     "selfLink": "https://www.googleapis.com/compute/v1/projects/proj/zones/%s/disks/%s"\n    }\n   ]\n  }\n }\n}\n' \
    "$zone" "$zone" "$name" >"$FAKE/disks-$name"
  operation zones/z ;;
*/disks/*)
  echo "$method $url" >>"$FAKE/calls"
  name="${url##*/}"
  if [ "$method" = DELETE ]; then
    rm -f "$FAKE/disks-$name"
    operation zones/z
  elif [ -e "$FAKE/used-$name" ]; then
    printf '{\n "name": "%s",\n "lastAttachTimestamp": "2026-12-01T10:00:00.000-08:00"\n}\n' "$name"
  else
    printf '{\n "name": "%s"\n}\n' "$name"
  fi ;;
*) echo "fake curl: no answer for $url" >&2; exit 7 ;;
esac
`

const fakeDate = "#!/bin/sh\ncat \"$FAKE/clock\"\n"

const fakeSleep = "#!/bin/sh\necho \"$(($(cat \"$FAKE/clock\") + $1))\" >\"$FAKE/clock\"\n"

func TestTheReferenceEnvironmentVMScript(t *testing.T) {
	const (
		api      = "https://compute.googleapis.com/compute/v1/projects/proj"
		group    = api + "/regions/us-east1/instanceGroupManagers/dev-us-east1"
		www      = "https://www.googleapis.com/compute/v1/projects/proj"
		instance = www + "/zones/us-east1-c/instances/env-r1"
		list     = "list " + group + "/listManagedInstances?filter=name%3D%22env-r1%22"
		done     = "{\n \"status\": \"DONE\"\n}\n"
		r1Disk   = www + "/zones/us-east1-b/disks/env-r1"
		westDisk = www + "/zones/us-west1-a/disks/env-r1"
		disksR1  = "GET disks " + api + "/aggregated/disks?filter=name%3D%22env-r1%22"
		dataB    = www + "/zones/us-east1-b/disks/data-r1"
		dataC    = www + "/zones/us-east1-c/disks/data-r1"
		dataD    = www + "/zones/us-east1-d/disks/data-r1"
		disksD   = "GET disks " + api + "/aggregated/disks?filter=name%3D%22data-r1%22"
		getGroup = "GET group"
		deleteIn = `deleteInstances {"instances": ["` + instance + `"], "skipInstancesOnValidationError": true}`
		noRoom   = "ZONE_RESOURCE_POOL_EXHAUSTED"
		quota    = "QUOTA_EXCEEDED"
	)
	script := filepath.Join("reference", "environment-vm")
	if _, err := os.ReadFile(script); err != nil {
		t.Fatal(err)
	}
	managed := func(url, fields string) string {
		return "{\n \"managedInstances\": [\n  {\n   \"instance\": \"" + url + "\",\n" + fields + "  }\n ]\n}\n"
	}
	madeOf := func(url string) string {
		return managed(url, "   \"instanceStatus\": \"RUNNING\",\n   \"currentAction\": \"NONE\"\n")
	}
	waiting := func(code string) string {
		fields := "   \"currentAction\": \"CREATING\"\n"
		if code != "" {
			fields = "   \"currentAction\": \"CREATING\",\n   \"lastAttempt\": {\n    \"errors\": {\n     \"errors\": [\n" +
				"      {\n       \"code\": \"" + code + "\",\n       \"message\": \"The zone does not have enough resources.\"\n" +
				"      }\n     ]\n    }\n   }\n"
		}
		return managed(instance, fields)
	}
	disksOf := func(urls ...string) string {
		var b strings.Builder
		b.WriteString("{\n \"items\": {\n")
		for _, url := range urls {
			b.WriteString("  \"zones/z\": {\n   \"disks\": [\n    {\n     \"selfLink\": \"" + url + "\"\n    }\n   ]\n  },\n")
		}
		return b.String() + " }\n}\n"
	}
	zones := "{\n \"name\": \"dev-us-east1\",\n \"distributionPolicy\": {\n  \"zones\": [\n" +
		"   {\n    \"zone\": \"" + www + "/zones/us-east1-b\"\n   },\n" +
		"   {\n    \"zone\": \"" + www + "/zones/us-east1-c\"\n   },\n" +
		"   {\n    \"zone\": \"" + www + "/zones/us-east1-d\"\n   }\n  ]\n }\n}\n"
	createIn := func(source string) string {
		return `createInstances {"instances": [{"name": "env-r1", "preservedState": {"disks": {"data": {"source": "` +
			source + `", "autoDelete": "NEVER"}}}}]}`
	}
	makeDisk := func(zone, kind, size string) string {
		return "POST " + api + "/zones/" + zone + `/disks {"name": "data-r1", "type": "zones/` + zone + `/diskTypes/` +
			kind + `", "sizeGb": "` + size + `"}`
	}
	spot := "waiting for Spot capacity in us-east1-c"
	cannot := func(zone, codes string) string {
		return "environment-vm: Google cannot make the VM env-r1 in " + zone +
			", and a wait for Spot capacity does not fix it: " + codes + "\n"
	}
	// The poll of the list each 11 seconds (a pause of 10, a call of 1) for the 2 minutes of
	// Google's first try.
	polls := func(n int) []string {
		calls := make([]string, n)
		for i := range calls {
			calls[i] = list
		}
		return calls
	}
	join := func(parts ...[]string) []string {
		var all []string
		for _, p := range parts {
			all = append(all, p...)
		}
		return all
	}
	for _, c := range []struct {
		name, op, target, data, list, operation string
		afterCreate                             []string
		disks                                   map[string]string
		used                                    []string
		env                                     []string
		listFails, disksFails, wantFail         bool
		wantCalls                               []string
		callsPrefix                             bool
		wantOut                                 string
	}{
		// cksum gives 1432621295 for data-r1: 2 modulo 3 zones, so the third zone.
		{name: "a create with a new data disk makes the disk in the zone of the group that its name gives", op: "create",
			list: "{}\n", afterCreate: []string{madeOf(instance)}, operation: done,
			wantCalls: []string{list, disksD, getGroup, makeDisk("us-east1-d", "pd-balanced", "100"), disksD,
				createIn(dataD), "GET " + dataD, list}},
		{name: "a new data disk has the type and the size of the settings", op: "create",
			env:  []string{"FACTORY_ENVIRONMENT_DATA_DISK_TYPE=pd-ssd", "FACTORY_ENVIRONMENT_DATA_DISK_SIZE=200"},
			list: "{}\n", afterCreate: []string{madeOf(instance)}, operation: done,
			wantCalls: []string{list, disksD, getGroup, makeDisk("us-east1-d", "pd-ssd", "200"), disksD,
				createIn(dataD), "GET " + dataD, list}},
		{name: "a create with a used data disk makes the VM with that disk", op: "create",
			disks: map[string]string{"data-r1": disksOf(dataC)}, used: []string{"data-r1"},
			list: "{}\n", afterCreate: []string{madeOf(instance)}, operation: done,
			wantCalls: []string{list, disksD, createIn(dataC), "GET " + dataC, list}},
		{name: "a used data disk in a zone with no capacity stays, and the create waits for that zone", op: "create",
			disks: map[string]string{"data-r1": disksOf(dataC)}, used: []string{"data-r1"},
			list: "{}\n", afterCreate: []string{waiting(noRoom)}, operation: done, wantFail: true, wantOut: spot,
			wantCalls: []string{list, disksD, createIn(dataC), "GET " + dataC, list}},
		{name: "a create again while the group waits for capacity for a used disk", op: "create",
			disks: map[string]string{"data-r1": disksOf(dataC)}, used: []string{"data-r1"},
			list: waiting(noRoom), wantFail: true, wantOut: spot,
			wantCalls: []string{list, disksD, "GET " + dataC, list}},
		{name: "a used disk whose VM Google does not make, with no error, waits for its zone", op: "create",
			disks: map[string]string{"data-r1": disksOf(dataC)}, used: []string{"data-r1"},
			list: "{}\n", afterCreate: []string{waiting("")}, operation: done, wantFail: true, wantOut: spot,
			wantCalls: []string{list, disksD, createIn(dataC), "GET " + dataC, list, list}, callsPrefix: true},
		{name: "a new disk that no VM used moves to the next zone when its zone has no capacity", op: "create",
			disks: map[string]string{"data-r1": disksOf(dataB)}, list: "{}\n",
			afterCreate: []string{waiting(noRoom), madeOf(instance)}, operation: done,
			wantCalls: []string{list, disksD, createIn(dataB), "GET " + dataB, list, deleteIn, list, "DELETE " + dataB,
				list, disksD, getGroup, makeDisk("us-east1-c", "pd-balanced", "100"), disksD, createIn(dataC),
				"GET " + dataC, list}},
		{name: "a used data disk whose zone gives a capacity error with details waits for that zone", op: "create",
			disks: map[string]string{"data-r1": disksOf(dataC)}, used: []string{"data-r1"},
			list: waiting("ZONE_RESOURCE_POOL_EXHAUSTED_WITH_DETAILS"), wantFail: true,
			wantOut:   spot + ": the data disk data-r1 is in that zone, and Google has not made the VM env-r1 there yet (ZONE_RESOURCE_POOL_EXHAUSTED_WITH_DETAILS)\n",
			wantCalls: []string{list, disksD, "GET " + dataC, list}},
		{name: "a used data disk whose VM gets an error that is not capacity fails, and does not wait for Spot capacity", op: "create",
			disks: map[string]string{"data-r1": disksOf(dataC)}, used: []string{"data-r1"},
			list: "{}\n", afterCreate: []string{waiting(quota)}, operation: done, wantFail: true,
			wantOut: cannot("us-east1-c", quota), wantCalls: []string{list, disksD, createIn(dataC), "GET " + dataC, list}},
		{name: "a new disk whose VM gets an error that is not capacity fails, and does not move", op: "create",
			disks: map[string]string{"data-r1": disksOf(dataB)}, list: "{}\n",
			afterCreate: []string{waiting(quota)}, operation: done, wantFail: true,
			wantOut: cannot("us-east1-b", quota), wantCalls: []string{list, disksD, createIn(dataB), "GET " + dataB, list}},
		{name: "a new disk in the last zone with no capacity moves to the first zone", op: "create",
			disks: map[string]string{"data-r1": disksOf(dataD)}, list: "{}\n",
			afterCreate: []string{waiting(noRoom), madeOf(instance)}, operation: done,
			wantCalls: []string{list, disksD, createIn(dataD), "GET " + dataD, list, deleteIn, list, "DELETE " + dataD,
				list, disksD, getGroup, makeDisk("us-east1-b", "pd-balanced", "100"), disksD, createIn(dataB),
				"GET " + dataB, list}},
		{name: "a new disk whose VM Google does not make in 2 minutes, with no error, moves to the next zone", op: "create",
			disks: map[string]string{"data-r1": disksOf(dataB)}, list: "{}\n",
			afterCreate: []string{waiting(""), madeOf(instance)}, operation: done,
			wantCalls: join([]string{list, disksD, createIn(dataB), "GET " + dataB}, polls(12),
				[]string{deleteIn, list, "DELETE " + dataB, list, disksD, getGroup, makeDisk("us-east1-c", "pd-balanced", "100"),
					disksD, createIn(dataC), "GET " + dataC, list})},
		{name: "a VM of the group whose data disk is gone is removed, and made again with a new disk", op: "create",
			list: waiting(""), afterCreate: []string{madeOf(instance)}, operation: done,
			wantCalls: []string{list, disksD, deleteIn, list, list, disksD, getGroup, makeDisk("us-east1-d", "pd-balanced", "100"),
				disksD, createIn(dataD), "GET " + dataD, list}},
		{name: "a create that is not done at the deadline gives the codes of Google's errors that it saw", op: "create",
			disks: map[string]string{"data-r1": disksOf(dataB)}, list: waiting(noRoom),
			operation: "{\n \"status\": \"RUNNING\"\n}\n", wantFail: true,
			wantOut:   "environment-vm: the create of env-r1 is not done in 570 seconds (" + noRoom + ")\n",
			wantCalls: []string{list, disksD, "GET " + dataB, list, deleteIn}},
		{name: "a create of a VM that Google made", op: "create", list: madeOf(instance), wantCalls: []string{list}},
		{name: "a create with no data disk", op: "create", data: "-", wantFail: true, wantOut: "environment-vm: the create of env-r1 has no data disk"},
		{name: "a create whose lookup fails", op: "create", listFails: true, wantFail: true, wantCalls: []string{list}},
		{name: "a create whose operation fails", op: "create", disks: map[string]string{"data-r1": disksOf(dataC)},
			list:      "{}\n",
			operation: "{\n \"status\": \"DONE\",\n \"error\": {\"errors\": [{\"code\": \"QUOTA_EXCEEDED\"}]}\n}\n",
			wantFail:  true, wantCalls: []string{list, disksD, createIn(dataC)}},
		{name: "a create whose operation is never done", op: "create", disks: map[string]string{"data-r1": disksOf(dataC)},
			list: "{}\n", operation: "{\n \"status\": \"RUNNING\"\n}\n", wantFail: true,
			wantCalls: []string{list, disksD, createIn(dataC)}},
		{name: "a create when the list has another VM", op: "create", disks: map[string]string{"data-r1": disksOf(dataC)},
			list: madeOf(instance + "0"), afterCreate: []string{madeOf(instance)}, operation: done,
			wantCalls: []string{list, disksD, createIn(dataC), "GET " + dataC, list}},
		{name: "a create when the list has another VM with the VM", op: "create",
			list:      strings.Replace(madeOf(instance), "  }\n ]", "  },\n  {\n   \"instance\": \""+instance+"0\"\n  }\n ]", 1),
			wantCalls: []string{list}},
		{name: "a create reads only its own VM's state when the list has another VM that Google made", op: "create",
			disks: map[string]string{"data-r1": disksOf(dataC)}, used: []string{"data-r1"},
			list: strings.Replace(madeOf(instance+"0"), "  }\n ]", "  },\n"+strings.TrimPrefix(
				strings.TrimSuffix(waiting(noRoom), " ]\n}\n"), "{\n \"managedInstances\": [\n")+" ]", 1),
			wantFail: true, wantOut: spot, wantCalls: []string{list, disksD, "GET " + dataC, list}},
		{name: "a delete removes the VM and keeps its data disk", op: "delete", list: madeOf(instance), operation: done,
			wantCalls: []string{list, deleteIn, list}},
		{name: "a delete of a VM that is absent", op: "delete", list: "{}\n", wantCalls: []string{list}},
		{name: "a delete whose lookup fails", op: "delete", listFails: true, wantFail: true,
			wantCalls: []string{list}},
		{name: "a delete when the list has another VM", op: "delete", list: madeOf(instance + "0"),
			wantCalls: []string{list}},
		{name: "a delete of a disk", op: "delete-disk", disks: map[string]string{"env-r1": disksOf(r1Disk)},
			operation: done, wantCalls: []string{disksR1, "DELETE " + r1Disk}},
		{name: "a delete of a disk that is absent", op: "delete-disk", wantCalls: []string{disksR1}},
		{name: "a delete of a disk of another region", op: "delete-disk",
			disks: map[string]string{"env-r1": disksOf(westDisk)}, wantCalls: []string{disksR1}},
		{name: "a delete of a disk whose lookup fails", op: "delete-disk", disksFails: true, wantFail: true,
			wantCalls: []string{disksR1}},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			must(t, os.Mkdir(filepath.Join(dir, "bin"), 0o755))
			for name, body := range map[string]string{"curl": fakeCurl, "date": fakeDate, "sleep": fakeSleep} {
				must(t, os.WriteFile(filepath.Join(dir, "bin", name), []byte(body), 0o755))
			}
			files := map[string]string{"clock": "1000\n", "list": c.list, "operation": c.operation, "group": zones}
			if c.listFails {
				files["list-fails"] = ""
			}
			if c.disksFails {
				files["disks-fails"] = ""
			}
			for i, list := range c.afterCreate {
				files["after-create-"+strconv.Itoa(i+1)] = list
			}
			for name, disks := range c.disks {
				files["disks-"+name] = disks
			}
			for _, name := range c.used {
				files["used-"+name] = ""
			}
			for name, body := range files {
				must(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644))
			}
			args := []string{script, c.op, "env-r1", "dev-us-east1"}
			switch {
			case c.data == "-":
				args = append(args, "")
			case c.op == "create":
				args = append(args, "data-r1")
			}
			cmd := exec.Command("sh", args...)
			cmd.Env = append(os.Environ(), "PATH="+filepath.Join(dir, "bin")+":"+os.Getenv("PATH"), "FAKE="+dir,
				"FACTORY_ENVIRONMENT_POOLS=dev-us-west1=us-west1 dev-us-east1=us-east1")
			cmd.Env = append(cmd.Env, c.env...)
			out, err := cmd.CombinedOutput()
			if failed := err != nil; failed != c.wantFail {
				t.Errorf("the script exits with %v, want a failure %v: %s", err, c.wantFail, out)
			}
			if !strings.HasPrefix(string(out), c.wantOut) {
				t.Errorf("the script's output is %q, want it to start with %q", out, c.wantOut)
			}
			calls, _ := os.ReadFile(filepath.Join(dir, "calls"))
			got := strings.Split(strings.TrimSpace(string(calls)), "\n")
			if c.callsPrefix && len(got) > len(c.wantCalls) {
				got = got[:len(c.wantCalls)]
			}
			if strings.Join(got, "\n") != strings.Join(c.wantCalls, "\n") {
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

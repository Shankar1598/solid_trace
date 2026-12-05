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
// is $FAKE/list, and fails as an HTTP error when $FAKE/list-fails is there; after a
// createInstances, the list is $FAKE/list-after when it is there, and after a deleteInstances it
// is empty. The operation's wait gives $FAKE/operation. The lookup of the disk NAME gives
// $FAKE/disks-NAME (none when it is not there), and fails when $FAKE/disks-fails is there. The
// create of the disk NAME makes $FAKE/disks-NAME. The read of a disk gives $FAKE/disk, the
// read of the group $FAKE/group, the read of the template $FAKE/template, and the read of the
// instance $FAKE/instance (404 when it is not there). A call with no --max-time fails.
//
// The fake clock is $FAKE/clock, which the fake date shows and the fake sleep moves on. A call
// moves it on by 1 second, and a wait for an operation that is not done by its full limit, as
// Google's wait does. Each call writes the time when its limit ends to $FAKE/ends.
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
*/createInstances|*/deleteInstances|*/attachDisk|*/zones/*/disks)
  echo "${url##*/} $data" >>"$FAKE/calls"
  if [ "${url##*/}" = createInstances ] && [ -e "$FAKE/list-after" ]; then cp "$FAKE/list-after" "$FAKE/list"; fi
  if [ "${url##*/}" = deleteInstances ]; then echo '{}' >"$FAKE/list"; fi
  if [ "${url##*/}" = disks ]; then
    name="$(echo "$data" | sed -n 's/.*"name": "\([^"]*\)".*/\1/p')"
    printf '{\n "items": {\n  "zones/z": {\n   "disks": [\n    {\n     "selfLink": "%s"\n    }\n   ]\n  }\n }\n}\n' \
      "$url/$name" >"$FAKE/disks-$name"
  fi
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
  if [ "$method" = GET ]; then cat "$FAKE/disk"; exit 0; fi
  printf '{\n "selfLink": "https://compute.googleapis.com/compute/v1/projects/proj/zones/z/operations/op-1"\n}\n' ;;
*/instanceGroupManagers/*)
  echo "$method $url" >>"$FAKE/calls"
  cat "$FAKE/group" ;;
*/instanceTemplates/*)
  echo "$method $url" >>"$FAKE/calls"
  cat "$FAKE/template" ;;
*/instances/*)
  echo "$method $url" >>"$FAKE/calls"
  if [ ! -e "$FAKE/instance" ]; then echo '{"error": {"code": 404}}'; exit 22; fi
  cat "$FAKE/instance" ;;
*) echo "fake curl: no answer for $url" >&2; exit 7 ;;
esac
`

// fakeDate and fakeSleep are the date and the sleep of the fake clock.
const (
	fakeDate  = "#!/bin/sh\ncat \"$FAKE/clock\"\n"
	fakeSleep = "#!/bin/sh\necho \"$(($(cat \"$FAKE/clock\") + $1))\" >\"$FAKE/clock\"\n"
)

// The reference script that makes and deletes a dev environment's VM, and deletes a kept disk,
// against a fake curl.
// Exit 0 is done. Only a lookup that succeeded and found no instance counts as absent, and
// only an instance of the VM's own name counts. A VM with a kept disk boots with no kept disk,
// in the kept disk's zone, and gets the disk read only after it runs: the kept disk is a clone of
// the boot disk's image, and the boot must not see a second root file system.
func TestTheReferenceEnvironmentVMScript(t *testing.T) {
	const (
		api   = "https://compute.googleapis.com/compute/v1/projects/proj"
		group = api + "/regions/us-east1/instanceGroupManagers/dev-us-east1"
		www   = "https://www.googleapis.com/compute/v1/projects/proj"
		// The group's instance env-r1 in the zone us-east1-a.
		instance = www + "/zones/us-east1-a/instances/env-r1"
		list     = "list " + group + "/listManagedInstances?filter=name%3D%22env-r1%22"
		done     = "{\n \"status\": \"DONE\"\n}\n"
	)
	// The read of the group, of its instance template and of the instance.
	const (
		groupAnswer = "{\n \"name\": \"dev-us-east1\",\n \"instanceTemplate\": \"" + www +
			"/global/instanceTemplates/dev-t1\"\n}\n"
		readGroup         = "GET " + group
		templateAnswer    = "{\n \"properties\": {\n  \"disks\": [\n   {\n    \"boot\": true,\n    \"deviceName\": \"boot\",\n    \"initializeParams\": {\n     \"sourceImage\": \"projects/debian-cloud/global/images/family/debian-12\",\n     \"diskSizeGb\": \"50\",\n     \"diskType\": \"pd-balanced\"\n    }\n   }\n  ]\n }\n}\n"
		readTemplate      = "GET " + www + "/global/instanceTemplates/dev-t1"
		instanceC         = www + "/zones/us-east1-c/instances/env-r1"
		readInstanceC     = "GET " + instanceC
		running           = "{\n \"name\": \"env-r1\",\n \"status\": \"RUNNING\",\n \"disks\": [\n  {\n   \"deviceName\": \"boot\"\n  }\n ]\n}\n"
		runningWithDisk   = "{\n \"name\": \"env-r1\",\n \"status\": \"RUNNING\",\n \"disks\": [\n  {\n   \"deviceName\": \"boot\"\n  },\n  {\n   \"deviceName\": \"previous\"\n  }\n ]\n}\n"
		staging           = "{\n \"name\": \"env-r1\",\n \"status\": \"STAGING\"\n}\n"
		bootMade          = api + "/zones/us-east1-c/disks/env-r1"
		bootOfEarlyCreate = www + "/zones/us-east1-c/disks/env-r1"
	)
	// The script reads it, so that Go's test cache sees each change of the script.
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
		oldDisk  = www + "/zones/us-east1-c/disks/env-old"
		r1Disk   = www + "/zones/us-east1-b/disks/env-r1"
		westDisk = www + "/zones/us-west1-a/disks/env-old"
		disksOld = "GET disks " + api + "/aggregated/disks?filter=name%3D%22env-old%22"
		disksR1  = "GET disks " + api + "/aggregated/disks?filter=name%3D%22env-r1%22"
		makeBoot = `disks {"name": "env-r1", "sourceImage": "projects/debian-cloud/global/images/family/debian-12", ` +
			`"type": "zones/us-east1-c/diskTypes/pd-balanced", "sizeGb": "50"}`
		attach = `attachDisk {"source": "` + oldDisk + `", "deviceName": "previous", "mode": "READ_ONLY", ` +
			`"autoDelete": false}`
		create = `createInstances {"instances": [{"name": "env-r1"}]}`
	)
	createOn := func(boot string) string {
		return `createInstances {"instances": [{"name": "env-r1", "preservedState": {"disks": {"boot": {"source": "` +
			boot + `", "autoDelete": "NEVER"}}}}]}`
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
		// previous is the create's kept disk, and disks the answers of the disk lookups, by
		// name.
		previous   string
		disks      map[string]string
		disksFails bool
		// listAfter is the list after the createInstances, instance the read of the
		// instance ("": 404), and disk the read of a disk.
		listAfter, instance, disk string
		// polls is true when the calls are the list and then reads of the instance only.
		polls bool
		// before are the kept disks of the creates that run, and fail, before the create of
		// the case, as the Dispatcher runs them. The calls are the calls of the last create.
		before []string
		// wantOutput is in the output of the script.
		wantOutput string
	}{
		{name: "a create with a kept disk", op: "create", previous: "env-old", list: "{}\n",
			listAfter: listOf(instanceC), instance: running, operation: done,
			disks: map[string]string{"env-old": disksOf(westDisk, oldDisk)},
			wantCalls: []string{list, disksR1, disksOld, readGroup, readTemplate, makeBoot, createOn(bootMade), list,
				readInstanceC, disksOld, attach}},
		// A create with a kept disk that failed after the boot disk was made: the next one uses
		// that boot disk.
		{name: "a create with a kept disk and the boot disk of an earlier create", op: "create",
			previous: "env-old", list: "{}\n", listAfter: listOf(instanceC), instance: running, operation: done,
			disks: map[string]string{"env-old": disksOf(oldDisk), "env-r1": disksOf(bootOfEarlyCreate)},
			wantCalls: []string{list, disksR1, disksOld, readGroup, readTemplate, createOn(bootOfEarlyCreate), list,
				readInstanceC, disksOld, attach}},
		{name: "a create with a kept disk whose VM has it", op: "create", previous: "env-old",
			list: listOf(instanceC), instance: runningWithDisk, wantCalls: []string{list, readInstanceC}},
		{name: "a create with a kept disk whose VM runs without it", op: "create", previous: "env-old",
			list: listOf(instanceC), instance: running, operation: done,
			disks:     map[string]string{"env-old": disksOf(oldDisk)},
			wantCalls: []string{list, readInstanceC, disksOld, attach}},
		// A VM that the group made in another zone cannot get the disk: the create fails, and the
		// Dispatcher makes the VM with no disk after 2 failures.
		{name: "a create with a kept disk whose VM is in another zone", op: "create", previous: "env-old",
			list: listOf(instance), instance: running, disks: map[string]string{"env-old": disksOf(oldDisk)},
			wantFail: true, wantCalls: []string{list, "GET " + instance, disksOld}},
		// The VM does not run before the deadline: the create fails, and the Dispatcher runs it
		// again.
		{name: "a create with a kept disk whose VM does not run", op: "create", previous: "env-old",
			list: listOf(instanceC), instance: staging, wantFail: true, polls: true},
		{name: "a create with a kept disk whose VM Google has not made yet", op: "create", previous: "env-old",
			list: listOf(instanceC), wantFail: true, polls: true,
			wantOutput: "environment-vm: the VM env-r1 does not run after 570 seconds in us-east1-c, the zone of " +
				"the disk env-old: that zone can have no capacity\n"},
		// The zone of the kept disk has no capacity: Google does not make the VM, and the group
		// tries again for ever. After 2 creates with the disk failed, the create with no disk
		// removes that VM from the group, deletes its boot disk, and makes the VM.
		{name: "a create with no disk after creates with a disk whose VM Google did not make", op: "create",
			before: []string{"env-old", "env-old"}, list: "{}\n", listAfter: listOf(instanceC), operation: done,
			disks: map[string]string{"env-old": disksOf(oldDisk)}, disk: "{\n \"name\": \"env-r1\"\n}\n",
			wantCalls: []string{list, readInstanceC, disksR1, "GET " + bootMade,
				`deleteInstances {"instances": ["` + instanceC + `"], "skipInstancesOnValidationError": true}`, list,
				disksR1, "GET " + bootMade, "DELETE " + bootMade, create}},
		// The group makes the VM, and Google has not made it yet: no create with a disk made its
		// boot disk.
		{name: "a create with no disk of a VM that Google has not made yet", op: "create", list: listOf(instance),
			wantCalls: []string{list, "GET " + instance, disksR1}},
		{name: "a create with no disk of a VM that Google has not made, whose boot disk a VM used", op: "create",
			list: listOf(instanceC), disks: map[string]string{"env-r1": disksOf(bootOfEarlyCreate)},
			disk:      "{\n \"name\": \"env-r1\",\n \"lastAttachTimestamp\": \"2026-12-05T09:00:00.000-08:00\"\n}\n",
			wantCalls: []string{list, readInstanceC, disksR1, "GET " + bootOfEarlyCreate}},
		// The disk is in another region: the create fails, and the Dispatcher tries it again.
		{name: "a create with a kept disk of another region", op: "create", previous: "env-old", list: "{}\n",
			disks: map[string]string{"env-old": disksOf(westDisk)}, wantFail: true,
			wantCalls: []string{list, disksR1, disksOld}},
		{name: "a create whose disk lookup fails", op: "create", previous: "env-old", list: "{}\n", disksFails: true,
			wantFail: true, wantCalls: []string{list, disksR1}},
		// The creates with the kept disk failed (no capacity in its zone): the create with no disk
		// deletes the boot disk that they made, so that the group chooses the zone.
		{name: "a create with no disk after creates with a disk", op: "create", list: "{}\n", operation: done,
			disks: map[string]string{"env-r1": disksOf(bootOfEarlyCreate)}, disk: "{\n \"name\": \"env-r1\"\n}\n",
			wantCalls: []string{list, disksR1, "GET " + bootOfEarlyCreate, "DELETE " + bootOfEarlyCreate, create}},
		{name: "a create with no disk when a VM used the disk of its name", op: "create", list: "{}\n",
			disks:    map[string]string{"env-r1": disksOf(bootOfEarlyCreate)},
			disk:     "{\n \"name\": \"env-r1\",\n \"lastAttachTimestamp\": \"2026-12-05T09:00:00.000-08:00\"\n}\n",
			wantFail: true, wantCalls: []string{list, disksR1, "GET " + bootOfEarlyCreate}},
		{name: "a delete of a kept disk", op: "delete-disk", disks: map[string]string{"env-r1": disksOf(r1Disk)},
			operation: done, wantCalls: []string{disksR1, "DELETE " + r1Disk}},
		{name: "a delete of a kept disk that is absent", op: "delete-disk", wantCalls: []string{disksR1}},
		{name: "a delete of a kept disk whose lookup fails", op: "delete-disk", disksFails: true, wantFail: true,
			wantCalls: []string{disksR1}},
		{name: "a create", op: "create", list: "{}\n", operation: done, wantCalls: []string{list, disksR1, create}},
		{name: "a create of a VM that exists", op: "create", list: listOf(instance), instance: staging,
			wantCalls: []string{list, "GET " + instance}},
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
			wantCalls: []string{list, disksR1, create}},
		{name: "a create whose operation fails", op: "create", list: "{}\n",
			operation: "{\n \"status\": \"DONE\",\n \"error\": {\"errors\": [{\"code\": \"ZONE_RESOURCE_POOL_EXHAUSTED\"}]}\n}\n",
			wantFail:  true, wantCalls: []string{list, disksR1, create}},
		// Google's operation is not done before the deadline: the script fails, and the limits
		// of all its calls end before the Dispatcher's limit of a command.
		{name: "a create whose operation is never done", op: "create", list: "{}\n",
			operation: "{\n \"status\": \"RUNNING\"\n}\n", wantFail: true,
			wantCalls: []string{list, disksR1, create}},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			must(t, os.Mkdir(filepath.Join(dir, "bin"), 0o755))
			for name, body := range map[string]string{"curl": fakeCurl, "date": fakeDate, "sleep": fakeSleep} {
				must(t, os.WriteFile(filepath.Join(dir, "bin", name), []byte(body), 0o755))
			}
			files := map[string]string{"clock": "1000\n", "list": c.list, "operation": c.operation,
				"group": groupAnswer, "template": templateAnswer, "disk": c.disk}
			if c.listAfter != "" {
				files["list-after"] = c.listAfter
			}
			if c.instance != "" {
				files["instance"] = c.instance
			}
			if c.listFails {
				files["list-fails"] = ""
			}
			if c.disksFails {
				files["disks-fails"] = ""
			}
			for name, answer := range c.disks {
				files["disks-"+name] = answer
			}
			for name, body := range files {
				must(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644))
			}
			// The Dispatcher gives {previous_disk} always, empty for none.
			run := func(previous string) ([]byte, error) {
				cmd := exec.Command("sh", script, c.op, "env-r1", "dev-us-east1", previous)
				cmd.Env = append(os.Environ(), "PATH="+filepath.Join(dir, "bin")+":"+os.Getenv("PATH"), "FAKE="+dir,
					"FACTORY_ENVIRONMENT_POOLS=dev-us-west1=us-west1 dev-us-east1=us-east1")
				return cmd.CombinedOutput()
			}
			for _, previous := range c.before {
				if out, err := run(previous); err == nil {
					t.Fatalf("the create with the disk %s exits 0, want a failure: %s", previous, out)
				}
			}
			for _, name := range []string{"calls", "ends"} {
				must(t, os.RemoveAll(filepath.Join(dir, name)))
			}
			must(t, os.WriteFile(filepath.Join(dir, "clock"), []byte("1000\n"), 0o644))
			out, err := run(c.previous)
			if failed := err != nil; failed != c.wantFail {
				t.Errorf("the script exits with %v, want a failure %v: %s", err, c.wantFail, out)
			}
			if !strings.Contains(string(out), c.wantOutput) {
				t.Errorf("the output is %q, want %q in it", out, c.wantOutput)
			}
			calls, _ := os.ReadFile(filepath.Join(dir, "calls"))
			got := strings.Split(strings.TrimSpace(string(calls)), "\n")
			if c.polls {
				// The reads of the instance until the deadline: about one each 11 seconds.
				if len(got) < 40 || got[0] != list || strings.Count(string(calls), "GET "+instanceC) != len(got)-1 {
					t.Errorf("the calls are\n%s\nwant the list, and then the reads of the instance", calls)
				}
			} else if strings.Join(got, "\n") != strings.Join(c.wantCalls, "\n") {
				t.Errorf("the calls are\n%s\nwant\n%s", calls, strings.Join(c.wantCalls, "\n"))
			}
			// The Dispatcher kills a command after 10 minutes (vmCommandWait): each call's limit
			// must end before, also when each call takes its full limit.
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

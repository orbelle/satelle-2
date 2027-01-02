package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/host/factory"
)

const rolesOfTrial = `[can_run.roles]
lead = ["release"]
worker = ["article"]
smith = ["delivery", "substrate", { gate = "vet" }]
idle = []

[can_run.about]
lead = "Keeps the queue short."
smith = "Builds what a story asks for."

[depends]`

const machinesOfTrial = `max_stories = 4
[machines.desk]
can_run = ["lead", "smith"]
[machines.barn]
can_run = ["lead"]
alias = "b"
`

func (w *world) roles(args ...string) (said string, told factory.RolesTold) {
	w.t.Helper()
	args = append([]string{"role"}, args...)
	said = w.ok(args...)
	w.json(&told, args...)
	var all any
	w.json(&all, args...)
	var holds func(any)
	holds = func(v any) {
		switch v := v.(type) {
		case string:
			if !strings.Contains(said, v) {
				w.t.Errorf("%v: with --json it says %q, and else\n%s", args, v, said)
			}
		case []any:
			for _, of := range v {
				holds(of)
			}
		case map[string]any:
			for _, of := range v {
				holds(of)
			}
		}
	}
	holds(all)
	return said, told
}

func (w *world) inside(dir string) *world {
	one := *w
	one.factory = dir
	return &one
}

func TestEachRoleIsToldWithWhatItIsForAndWhatItTakes(t *testing.T) {
	t.Parallel()
	for name, table := range map[string]string{"lead": rolesOfTrial, "its earlier name": strings.ReplaceAll(rolesOfTrial, "lead = ", "orchestrator = ")} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, "workflows/factory.toml", "[depends]", table, "machines.toml", "max_stories = 4\n", machinesOfTrial)
			w.onMachines(`{"id":1,"machine":"desk","this":true,"serves":true},{"id":2,"machine":"attic","prime":true,"serves":true}`)
			said, told := w.roles()
			var names []string
			for _, r := range told.Roles {
				names = append(names, fmt.Sprint(r.Name, " ", r.Has, r.Called))
			}
			if want := []string{"lead true false", "worker false true", "idle false false", "smith true false"}; !slices.Equal(names, want) {
				t.Errorf("the list has %q, and not %q", names, want)
			}
			w.inOrder(said, "lead ", "hands the work out", "Keeps the queue short.", "this machine has this role", "worker ", "every machine that is not the lead", "this machine is called so", "idle ", noLine, "smith ", "Builds what a story asks for.")
			for role, wants := range map[string][]string{
				"lead":   {"does:", "does not:", "why:", "Keeps the queue short.", "takes workflow release\n"},
				"worker": {"does:", "does not:", "why:", "the name of every machine that is not the lead", noLine, "takes workflow article\n"},
				"smith":  {"smith: the factory says: Builds what a story asks for.", "takes workflows delivery, substrate; gate vet\n"},
				"idle":   {"idle: " + noLine, "takes no workflow\n"},
			} {
				said, _ := w.roles(role)
				w.contains(said, wants...)
				if strings.Contains(said, "orchestrator") {
					t.Errorf("role %s names the earlier name of the lead:\n%s", role, said)
				}
			}
			lead, _ := w.roles("lead")
			earlier, _ := w.roles("orchestrator")
			if earlier != "orchestrator is now called lead\n"+lead {
				t.Errorf("of orchestrator it says\n%s\nand of lead\n%s", earlier, lead)
			}
		})
	}
}

func TestAMachineIsToldItsRolesWhereTheyComeFromAndWhatItLeaves(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "workflows/factory.toml", "[depends]", rolesOfTrial, "machines.toml", "max_stories = 4\n", machinesOfTrial)
	w.write(w.path("runtime/started.json"), `{"CanRun":["orchestrator","worker"]}`)
	joined := func(this string) {
		w.onMachines(fmt.Sprintf(`{"id":1,"machine":%q,"this":true},{"id":2,"machine":"barn","prime":true,"serves":true},{"id":3,"machine":"attic"},{"id":4,"machine":"loft","offer":{"can_run":["smyth"]}},{"id":5,"machine":"shed","offer":{"can_run":["orchestrator"]}}`, this))
	}
	const renames = "SATELLE_CAN_RUN said orchestrator at its start, which is now called lead"
	joined("desk")
	for _, c := range []struct {
		args  []string
		wants []string
	}{
		{nil, []string{"machine desk: worker\n", "roles: lead, smith, from machines.toml\n", "takes workflows delivery, release, substrate; gate vet\n", "leaves workflow article\n"}},
		{[]string{"desk"}, []string{"machine desk: worker\n", "roles: lead, smith, from machines.toml\n"}},
		{[]string{"b"}, []string{"machine barn: lead, leads now\n", "roles: lead, from machines.toml\n", "takes workflow release\n", "leaves workflows article, delivery, substrate; gate vet\n"}},
		{[]string{"attic"}, []string{"machine attic: worker\n", "roles: none, neither from machines.toml nor from its start\n", "takes every workflow\n", "leaves nothing\n"}},
		{[]string{"loft"}, []string{"roles: smyth, from its start\n", "gets no work: the workflows do not list smyth\n", "takes no workflow\n", "leaves workflows article, delivery, release, substrate; gate vet\n"}},
		{[]string{"machine 5"}, []string{"machine shed: lead\n", "roles: lead, from its start\n", renames, "takes workflow release\n"}},
	} {
		said, _ := w.roles(append([]string{"--machine"}, c.args...)...)
		w.contains(said, c.wants...)
	}
	joined("nut")
	said, _ := w.roles("--machine")
	w.contains(said, "machine nut: worker\n", "roles: lead, worker, from its start\n", renames, "takes workflows article, release\n", "leaves workflows delivery, substrate; gate vet\n")
}

func TestWhatAMachineJoinedForIsToldApartFromItsRoles(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "workflows/factory.toml", "[depends]", rolesOfTrial, "machines.toml", "max_stories = 4\n", machinesOfTrial)
	said, told := w.roles("--machine")
	if told.Machine.Joined != nil || !strings.Contains(said, "joined no server") {
		t.Errorf("of a machine without a server it says\n%s", said)
	}
	server := newCloud(t)
	w.ok("login", server.URL)
	w.ok("join", "--as", "lead", "--no-service")
	if said, told = w.roles("--machine"); told.Machine.Note != "" || told.Machine.Joined == nil || told.Machine.Joined.As != "lead" {
		t.Errorf("of a machine that the server knows it says\n%s", said)
	}
	w.onMachines(`{"id":1,"machine":"desk","this":true},{"id":2,"machine":"barn","does":"work"},{"id":3,"machine":"attic","does":"own"},{"id":4,"machine":"loft","does":"watch"},{"id":5,"machine":"shed","does":"work","chose":"lead","principal":"bo"},{"id":6,"machine":"pit","does":"nothing","chose":"watch","principal":"bo"}`)
	const never, none = "it never leads, whatever its roles are", "it takes no work, whatever its roles are"
	for name, c := range map[string]struct {
		joined string
		leaves []string
	}{
		"desk":  {"--as lead, and does lead\n", nil},
		"barn":  {"--as work, and does work\n", []string{never}},
		"attic": {"--as own, and does own\n", []string{never, "only steps of stories that its person contributes to", "no secret of the factory"}},
		"loft":  {"--as watch, and does watch\n", []string{never, none}},
		"shed":  {"--as lead, and does work (lead was chosen, and bo has no right manage)\n", []string{never}},
		"pit":   {"--as watch, and does nothing (watch was chosen, and bo has no right see)\n", []string{never, none}},
	} {
		said, told := w.roles("--machine", name)
		w.contains(said, append(c.leaves, c.joined)...)
		if len(told.Machine.Joined.Leaves) != len(c.leaves) {
			t.Errorf("%s leaves %q for what it joined for, and not %q", name, told.Machine.Joined.Leaves, c.leaves)
		}
	}
	said, _ = w.roles("--machine", "barn")
	w.contains(said, "roles: lead, from machines.toml\n")
}

func TestANameThatIsNoRoleOrNoMachineIsRefusedWithThoseThatThereAre(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "workflows/factory.toml", "[depends]", rolesOfTrial)
	w.onMachines(`{"id":1,"machine":"desk","this":true},{"id":2,"machine":"barn"}`)
	w.refused("there is no role smyth: there are lead, worker, idle, smith", "role", "smyth")
	w.refused("this factory has no machine born: it has barn, desk", "role", "--machine", "born")
	for _, args := range [][]string{{"lead", "worker"}, {"--machine", "desk", "barn"}, {"--of", "desk"}, {"--machine", ""}} {
		w.refused("satelle COMMAND", append([]string{"role"}, args...)...)
	}
}

func TestInACheckoutOfARepositoryTheRolesOfItsFactoryAreTold(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "workflows/factory.toml", "[depends]", rolesOfTrial)
	beside := filepath.Dir(w.factory)
	linked, second, stranger := filepath.Join(beside, "linked"), filepath.Join(beside, "second"), filepath.Join(beside, "stranger")
	w.git(w.child, "remote", "add", "origin", "https://git.example/team/child.git")
	w.git(w.child, "worktree", "add", "--quiet", linked)
	w.git(beside, "clone", "--quiet", w.child, second)
	w.git(second, "remote", "set-url", "origin", "https://git.example/team/child/")
	w.write(filepath.Join(stranger, "notes"), "none\n")
	w.commit(stranger, "Another")
	w.ok("service", "add")
	asks := [][]string{nil, {"smith"}, {"lead"}, {"--machine"}}
	for _, args := range asks {
		want, _ := w.roles(args...)
		w.contains(want, "factory trial, in "+w.factory)
		for _, dir := range []string{w.child, filepath.Join(w.child, "parts"), linked, second} {
			if said, _ := w.inside(dir).roles(args...); said != want {
				t.Errorf("in %s role %q says\n%s\nand in the factory\n%s", dir, args, said, want)
			}
		}
	}
	said, _ := w.inside(stranger).roles()
	w.contains(said, "no factory was found")

	other := w.small("other", oneCommand, "satelle.toml", "name = \"other\"\n[machine]\n[repositories.it]\npath = \"../gone\"\nbranch = \"main\"\nurl = \"https://git.example/team/child\"\n")
	other.ok("apply")
	other.ok("service", "add")
	empty := w.small("empty", oneCommand)
	empty.ok("service", "add")
	for _, args := range asks {
		out, fault, err := w.in(second, w.env, w.program, append([]string{"role"}, args...)...)
		if err != nil || !strings.Contains(fault, "the factory "+empty.factory+" is passed over: nothing is applied yet") {
			t.Fatalf("role %q: %v\n%s", args, err, fault)
		}
		w.contains(out, "trial, in "+w.factory, "other, in "+other.factory, "set SATELLE_FACTORY")
	}
	chosen := w.inside(second)
	chosen.env = append(slices.Clone(w.env), "SATELLE_FACTORY="+w.factory)
	said, _ = chosen.roles("smith")
	w.contains(said, "factory trial, in "+w.factory)
}

func TestWithoutAFactoryTheProgramSaysWhatLeadAndWorkerAre(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	w := &world{t: t, program: program, factory: home, env: []string{"HOME=" + home, "PATH=" + os.Getenv("PATH")}}
	said, _ := w.roles()
	w.contains(said, "no factory was found", "hands the work out", "every machine that is not the lead")
	for _, role := range []string{"lead", "worker", "orchestrator"} {
		said, _ := w.roles(role)
		w.contains(said, "no factory was found", "does:", "does not:", "why:")
	}
	w.refused("there is no role smith: there are lead, worker; no factory was found", "role", "smith")
	w.refused("is not in a factory", "role", "--machine")
	if left, err := os.ReadDir(home); err != nil || len(left) != 0 {
		t.Errorf("asking for roles wrote %v, %v", left, err)
	}
	if err := exec.Command("git", "-C", home, "init", "--quiet").Run(); err != nil {
		t.Fatal(err)
	}
	said, _ = w.roles("lead")
	w.contains(said, "no factory was found")
}

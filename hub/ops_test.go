package hub

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/factory"
)

func registerForTest(t *testing.T, op Op) {
	t.Helper()
	RegisterOp(op)
	t.Cleanup(func() {
		ops.Lock()
		delete(ops.byName, op.Name)
		ops.Unlock()
	})
}

type echoArgs struct {
	Text string `json:"text"`
}

func TestAC2ARegisteredOpIsAppliedAndAcceptedWithoutABuiltInLine(t *testing.T) {
	f, err := factory.InitOwned(t.TempDir(), "test", factory.Owner{Name: "bob"})
	if err != nil {
		t.Fatal(err)
	}
	before := Accepted()
	registerForTest(t, Op{Name: "test.echo", Apply: func(c Command, f factory.Factory, actor string) (Result, error) {
		var a echoArgs
		if err := c.DecodeArgs(&a); err != nil {
			return Result{}, err
		}
		return ResultData(map[string]string{"text": a.Text, "actor": actor})
	}})
	if after := Accepted(); !slices.Equal(after, append(slices.Clone(before), "test.echo")) {
		t.Fatalf("accepted %v, want %v then test.echo", after, before)
	}
	args, err := json.Marshal(echoArgs{Text: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	wire, err := json.Marshal(Command{Op: "test.echo", Args: args})
	if err != nil {
		t.Fatal(err)
	}
	var c Command
	if err := json.Unmarshal(wire, &c); err != nil {
		t.Fatal(err)
	}
	r, err := c.Apply(*f, "bob")
	if err != nil {
		t.Fatal(err)
	}
	if string(r.Data) != `{"actor":"bob","text":"hello"}` {
		t.Fatalf("data %s", r.Data)
	}
	if _, err := (Command{Op: "test.echo"}).Apply(*f, "bob"); !errors.Is(err, ErrMalformed) {
		t.Fatalf("an op without its args: %v", err)
	}
}

func TestAC2TheWireOfTheBuiltInCommandsIsUnchanged(t *testing.T) {
	c, err := json.Marshal(Command{Op: "story.new", Item: "sto_1"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := json.Marshal(Result{Token: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(c), `"args"`) || strings.Contains(string(r), `"data"`) {
		t.Fatalf("a command or result without an op of its own carries args or data: %s %s", c, r)
	}
}

func TestAC2AnOpCannotTakeTheNameOfABuiltInOrBeRegisteredTwice(t *testing.T) {
	apply := func(Command, factory.Factory, string) (Result, error) { return Result{}, nil }
	for _, name := range []string{"story.new", factory.OpDriverClaim} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s registered over the built-in", name)
				}
			}()
			RegisterOp(Op{Name: name, Apply: apply})
		}()
	}
	registerForTest(t, Op{Name: "test.once", Apply: apply})
	defer func() {
		if recover() == nil {
			t.Error("test.once registered twice")
		}
	}()
	RegisterOp(Op{Name: "test.once", Apply: apply})
}

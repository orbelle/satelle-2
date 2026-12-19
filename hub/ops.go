package hub

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"sync"

	"github.com/orbelle/satelle/v2/factory"
)

type Op struct {
	Name  string
	Apply func(c Command, f factory.Factory, actor string) (Result, error)
}

var ops = struct {
	sync.RWMutex
	byName map[string]Op
}{byName: map[string]Op{}}

func RegisterOp(op Op) bool {
	if op.Name == "" || op.Apply == nil {
		panic("hub: an op is registered with a name and an Apply")
	}
	if slices.Contains(Commands, op.Name) || slices.Contains(DriverCommands, op.Name) {
		panic(fmt.Sprintf("hub: op %s is already a built-in command", op.Name))
	}
	ops.Lock()
	defer ops.Unlock()
	if _, dup := ops.byName[op.Name]; dup {
		panic(fmt.Sprintf("hub: op %s is registered twice", op.Name))
	}
	ops.byName[op.Name] = op
	return true
}

func registeredOp(name string) (Op, bool) {
	ops.RLock()
	defer ops.RUnlock()
	op, ok := ops.byName[name]
	return op, ok
}

func registeredOps() []string {
	ops.RLock()
	defer ops.RUnlock()
	names := make([]string, 0, len(ops.byName))
	for name := range ops.byName {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func (c Command) DecodeArgs(v any) error {
	if len(c.Args) == 0 {
		return fmt.Errorf("%w: %s carries no args", ErrMalformed, c.Op)
	}
	if err := json.Unmarshal(c.Args, v); err != nil {
		return fmt.Errorf("%w: %s args: %v", ErrMalformed, c.Op, err)
	}
	return nil
}

func ResultData(v any) (Result, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return Result{}, err
	}
	return Result{Data: data}, nil
}

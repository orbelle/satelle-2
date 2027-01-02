package factory_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/orbelle/satelle/v2/host/factory"
	"github.com/orbelle/satelle/v2/host/hosttest"
)

func TestCheckRefusesAnotherFactoryWithoutAddressOrKey(t *testing.T) {
	w := hosttest.NewSmall(t)
	w.Names(hosttest.NewNorth(t))
	if _, err := factory.Check(w.Root); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(w.Root, factory.Folder, factory.ConfigFile)
	whole, err := os.ReadFile(path)
	hosttest.Must(t, err)
	at := string(whole)[strings.Index(string(whole), "address = "):]
	address, _, _ := strings.Cut(at, "\n")
	for _, x := range []struct{ from, to, want string }{
		{address, "", "satelle.toml: factories.north has no address, which is that of its server"},
		{address, `address = "north"`, `satelle.toml: factories.north.address is "north": it is not the address of a server`},
		{`secret = "NORTH"`, "", "satelle.toml: factories.north has no secret, which is the one that holds the key it gave this factory"},
		{`secret = "NORTH"`, `secret = "SOUTH"`, `satelle.toml: factories.north names secret "SOUTH", and satelle.toml does not hold it`},
	} {
		hosttest.Write(t, path, strings.Replace(string(whole), x.from, x.to, 1))
		_, err := factory.Check(w.Root)
		hosttest.Holds(t, err, x.want)
	}
}

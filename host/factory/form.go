package factory

import (
	"crypto/sha256"
	"fmt"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/whole"
)

const StateMade = "48a165df9984fb151a5c6e834e21cee40a0ae4165d5d1a0ca3369b8fd3dcb94a"

func StateForm() string {
	return FormOf(stateTables, append(engine.Shelved(), keptAside{}), StateMade)
}

func FormOf(tables string, types []any, made string) string {
	form := sha256.New()
	fmt.Fprintf(form, "%q", tables)
	for _, t := range types {
		fmt.Fprintf(form, "%q", whole.Form(t))
	}
	fmt.Fprintf(form, "%q", made)
	return fmt.Sprintf("%x", form.Sum(nil))
}

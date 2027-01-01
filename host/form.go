package host

import (
	"crypto/sha256"
	"fmt"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/whole"
)

const stateMade = "4fbfcf440228d3e9ea0aae5f1be5e3d66081ce7c0050200018c8a68f2bb5f5d6"

func StateForm() string {
	return formOf(stateTables, append(engine.Shelved(), keptAside{}), stateMade)
}

func formOf(tables string, types []any, made string) string {
	form := sha256.New()
	fmt.Fprintf(form, "%q", tables)
	for _, t := range types {
		fmt.Fprintf(form, "%q", whole.Form(t))
	}
	fmt.Fprintf(form, "%q", made)
	return fmt.Sprintf("%x", form.Sum(nil))
}

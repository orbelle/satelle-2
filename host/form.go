package host

import (
	"crypto/sha256"
	"fmt"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/whole"
)

const stateMade = "d4feeda3888600e0b336b2127a42cd4ce0c9b7ea55596ca8e20fb5176cd1567a"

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

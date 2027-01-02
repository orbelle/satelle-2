package host

import (
	"crypto/sha256"
	"fmt"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/whole"
)

const stateMade = "72033fef84f6cb1af71cae1125b802b5bae8060c795e7d9742a074c629f681a6"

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

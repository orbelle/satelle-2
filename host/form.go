package host

import (
	"crypto/sha256"
	"fmt"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/whole"
)

const stateMade = "1427c50f87e1c43350cde600f9ebfa4ba5273c230d6c09cb38bda61946c78d1f"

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

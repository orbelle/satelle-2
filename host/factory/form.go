package factory

import (
	"crypto/sha256"
	"fmt"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/whole"
)

const StateMade = "0956f5b56e9de47fd49f8e7259e2b807bed6c694ac79de4838e006e9fed2ccc9"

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

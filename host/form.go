package host

import (
	"crypto/sha256"
	"fmt"

	"github.com/orbelle/satelle/v2/engine"
	"github.com/orbelle/satelle/v2/internal/whole"
)

const stateMade = "3c6f9acccea9d74641a9edddc782df3d4baa16ef09b43eaf308179f5d63f973f"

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

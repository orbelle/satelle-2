package kernel

import (
	"embed"
	"strings"
)

//go:embed principles/*.md
var kernelPrinciples embed.FS

type Principle struct {
	Name string
	Text string
}

var KernelPrincipleNames = []string{"bdd", "jidoka", "kaizen", "kaikaku"}

func KernelPrinciples() []Principle {
	out := make([]Principle, 0, len(KernelPrincipleNames))
	for _, name := range KernelPrincipleNames {
		data, err := kernelPrinciples.ReadFile("principles/" + name + ".md")
		if err != nil {
			panic(err)
		}
		out = append(out, Principle{Name: name, Text: strings.TrimSpace(string(data))})
	}
	return out
}

func KernelPrinciplesPrompt() string {
	var b strings.Builder
	for _, kp := range KernelPrinciples() {
		b.WriteString("\n## Kernel principle: " + kp.Name + "\n\n" + kp.Text + "\n")
	}
	return b.String()
}

func (p Process) DiagnoseKernelPrinciples(read func(name string) ([]byte, error)) Diagnostics {
	var out Diagnostics
	for _, name := range KernelPrincipleNames {
		file := "principles/" + name + ".md"
		if _, err := read(file); err != nil {
			continue
		}
		out = append(out, warning(file, "principle "+name,
			"kernel-principle-kept: the kernel principle "+name+" is kept and the factory's "+file+" is added after it",
			"every session carries the kernel's "+name+" first, then this file wherever a skill names it",
			"keep the file as an addition to the kernel principle, rename it, or accept this advisory (satelle advisory accept)"))
	}
	return out
}

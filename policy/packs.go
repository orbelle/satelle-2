package policy

import "embed"

// Packs holds opt-in examples under packs/<name>. Each example includes a
// sample repository and agents for LoadFS; pack.toml lists the files to copy.
// Nothing in Load or Validate selects a pack implicitly.
//
//go:embed packs
var Packs embed.FS

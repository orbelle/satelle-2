package host

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

const piBrief = `// Written by: satelle pi install brief. It gives each session of pi in this repository what satelle brief prints, once.
const ours = "satelle-brief";

export default function (pi) {
	const brief = async (_event, ctx) => {
		if (ctx.sessionManager.buildContextEntries().some((e) => e.type === "custom_message" && e.customType === ours)) return;
		const { stdout, stderr, killed } = await pi.exec("satelle", ["brief"], { timeout: 30000 });
		if (stdout) {
			pi.sendMessage({ customType: ours, content: stdout, display: false }, { triggerTurn: false });
		} else if (stderr || killed) {
			ctx.ui.notify("This session has no brief of Satelle: " + (stderr.trim() || "satelle brief took longer than 30 seconds"), "warning");
		}
	};
	pi.on("session_start", brief);
	pi.on("session_compact", brief);
}
`

func piLoads(path string) error {
	dir := filepath.Dir(path)
	var manifest struct{ Pi struct{ Extensions []string } }
	list := filepath.Join(dir, "package.json")
	if data, err := os.ReadFile(list); err == nil && json.Unmarshal(data, &manifest) == nil {
		var named []string
		for _, name := range manifest.Pi.Extensions {
			if !filepath.IsAbs(name) {
				name = filepath.Join(dir, name)
			}
			if name = filepath.Clean(name); name == path || exists(name) {
				named = append(named, name)
			}
		}
		if slices.Contains(named, path) {
			return nil
		}
		if len(named) != 0 {
			return fmt.Errorf("pi loads only the extensions that %s names, and so not %s: name it there too", list, path)
		}
	}
	for _, name := range []string{"index.ts", "index.js"} {
		if index := filepath.Join(dir, name); exists(index) {
			return fmt.Errorf("pi loads only %s of that folder, and so not %s: move the index into a folder of its own there", index, path)
		}
	}
	return nil
}

var ownFiles = map[string]*hooks{"pi": {file: ".pi/extensions/satelle-brief.js", text: piBrief, loads: piLoads}}

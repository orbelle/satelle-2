package share_test

import "github.com/orbelle/satelle/v2/host/hosttest"

func shareable() (flows, scripts map[string]string) {
	files := hosttest.Choosing()
	return map[string]string{"small.toml": files["workflows/small.toml"], "../skills/do.md": "Do it.\n", "../agents.toml": hosttest.Coder},
		map[string]string{"small": "echo $SATELLE_ITEM $SATELLE_BASE $SATELLE_BASE_COMMIT $(git rev-parse \"$SATELLE_BASE\") $SATELLE_REPOSITORY >> $stage/given\n"}
}

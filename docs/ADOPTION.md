# Staged Adoption

Satelle 2 adoption is a local, staged operation for the disposable schema 1
predecessor modelled in `acceptance/adoption_test.go`. It is not a Satelle 1.x data
migration and it must not be pointed at live production data.

## API

`factory.PreviewAdoption(sourceDir, stageDir string) (*factory.AdoptionPlan, error)`
reads the source `state.json`, builds the schema 2 state that would be staged
and reports blocking incompatibilities in `AdoptionPlan.Issues`. Preview does
not create a lock, marker or staging directory.

`factory.StageAdoption(sourceDir, stageDir string) (*factory.Factory, *factory.AdoptionPlan, error)`
accepts only a schema 1 source. It rechecks the source, writes `.staged` in the
source under the source factory lock, then creates a separate schema 2 factory
with the migrated state. Policy, authority, pending work, holds and evidence are
preserved. The staged state records an `adoption.stage` event with the source
digest used for the stage.

`factory.RollbackAdoption(sourceDir, stageDir string) error` removes an unused
staged factory and clears the source `.staged` marker. It refuses rollback if
the staged factory has any event after adoption, if the source changed after
staging or if the staged directory contains files other than `state.json` and
`lock`.

## Operator Rules

Use `bin/satelle -dir SOURCE -stage NEW preview` and inspect every issue.
Use the same flags with `stage` or `rollback`. The new directory must not
exist yet; use a separate path under an existing real parent directory.
Stage only after the old installation is offline. The schema 1 writer must
honor the same `lock` file and refuse writes while `.staged` exists.

The staged directory is a new schema 2 factory. Once real work starts there,
rollback is no longer automatic; the operator must choose which factory state is
authoritative. The adoption code will not silently delete staged work or trust a
source path embedded in staged metadata.

## Caveats

Adoption is intentionally narrow: schema 1 to schema 2 only, on one host, using
the local `state.json` and `lock` store. It preserves declared state but does not
rewrite local policy, infer missing authority or migrate external forge data.

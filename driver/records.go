package driver

import (
	"fmt"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/kernel"
)

func (d *Driver) unreadRecords(s *factory.State, it *factory.Item, st kernel.Station) string {
	return RecordsCause(s, d.Factory.Blob, it, st)
}

func RecordsCause(s *factory.State, blob func(string) ([]byte, error), it *factory.Item, st kernel.Station) string {
	if len(st.Reads) == 0 {
		return ""
	}
	found, missing := s.LatestRecords(it.ID, st.Reads)
	if len(missing) > 0 {
		return factory.MissingRecordsCause(it.Station, missing)
	}
	if _, err := factory.ReadRecords(blob, found); err != nil {
		return fmt.Sprintf("station %s cannot read its records: %v", it.Station, err)
	}
	return ""
}

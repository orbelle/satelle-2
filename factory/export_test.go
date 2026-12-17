package factory

import "encoding/json"

func jsonMarshal(s *State) ([]byte, error) { return json.Marshal(s) }

var ToSealOne = toSealOne

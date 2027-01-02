package offertest

import (
	"encoding/json"
	"fmt"

	"github.com/orbelle/satelle/v2/cloud/offers"
)

type Received = offers.Received

func Of(text string) (r Received) {
	if text == "" {
		return r
	}
	if err := json.Unmarshal([]byte(text), &r); err != nil {
		panic(fmt.Sprintf("%s is no offer: %v", text, err))
	}
	return r
}

func Text(r Received) string {
	text, err := json.Marshal(r)
	if err != nil {
		panic(err)
	}
	return string(text)
}

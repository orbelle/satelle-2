package factory

import "github.com/orbelle/satelle/v2/cloud"

type NotNow struct{ Why error }

func (n NotNow) Error() string { return n.Why.Error() }

func (s Story) Ordered() *cloud.Story {
	story := cloud.Story(s.veiled())
	return &story
}

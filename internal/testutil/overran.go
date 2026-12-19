//go:build !race

package testutil

import "time"

const RaceDetector = false

func Overran(took, limit time.Duration) bool {
	return took > limit
}

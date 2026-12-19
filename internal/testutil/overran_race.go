//go:build race

package testutil

import "time"

const RaceDetector = true

func Overran(took, limit time.Duration) bool {
	return false
}

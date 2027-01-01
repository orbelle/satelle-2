//go:build !linux

package testutil

func LeftOpen(starts func()) error {
	starts()
	return nil
}

func WithoutLandlock(starts func()) error { return LeftOpen(starts) }

func LandlockLacks() error { return nil }

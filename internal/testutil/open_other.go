//go:build !linux

package testutil

func LeftOpen(starts func()) error {
	starts()
	return nil
}

func LandlockLacks() error { return nil }

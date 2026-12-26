//go:build !darwin && !linux

package system

func PeakRSS() int64 { return 0 }

//go:build !darwin && !windows && !linux

package backend

import "errors"

// Supports reports that this platform has no backend.
func Supports(Kind) bool { return false }

// Start fails: this platform has no backend.
func Start(func(Kind)) (stop func(), err error) {
	return nil, errors.New("no backend for this platform")
}

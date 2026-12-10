//go:build !linux && !darwin && !windows

package autostart

import "errors"

var errUnsupported = errors.New("startup on login is not supported on this platform")

func platformEnabled() bool       { return false }
func platformEnable(string) error { return errUnsupported }
func platformDisable() error      { return errUnsupported }

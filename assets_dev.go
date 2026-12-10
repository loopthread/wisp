//go:build !production

package main

import "os"

// Development and test builds do not require generated frontend assets at compile time.
var assets = os.DirFS("frontend/dist")

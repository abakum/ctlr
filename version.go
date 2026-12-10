//go:build linux || darwin || windows

package main

import _ "embed"

//go:embed VERSION
var VERSION string

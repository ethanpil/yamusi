//go:build !linux

package library

import "runtime"

// maxWatches keeps the program working on macOS and BSD, where watching a directory opens every
// file in it. Running out of open files would break everything else.
var maxWatches = map[bool]int{true: 1 << 30, false: 500}[runtime.GOOS == "windows"]

// isRemote reports false, because there is no common way to find out. A share that is watched for
// nothing does no harm.
func isRemote(string) (bool, error) { return false, nil }

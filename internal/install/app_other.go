//go:build !windows

package install

// appRegistered is nil where spiffa runs on no Windows, whose registry it
// would read; in WSL, OpenInApp asks Windows' reg.exe.
var appRegistered func() bool

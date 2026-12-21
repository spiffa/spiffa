//go:build !windows

package install

func newUserEnv() userEnv { return noUserEnv{} }

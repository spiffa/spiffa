package install

import "golang.org/x/sys/windows/registry"

// appRegistered tells whether the Spiffa app is installed for this Windows
// user: its installer registered the spiffa scheme.
var appRegistered = func() bool {
	key, err := registry.OpenKey(registry.CURRENT_USER, appKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	_ = key.Close()
	return true
}

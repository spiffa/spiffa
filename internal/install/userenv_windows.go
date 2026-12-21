package install

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func newUserEnv() userEnv { return registryEnv{key: "Environment"} }

// registryEnv is userEnv in the registry: the key HKCU\Environment, or
// another of HKCU's in a test.
type registryEnv struct{ key string }

func (e registryEnv) get(name string) (value string, expand, there bool, err error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, e.key, registry.QUERY_VALUE)
	if err != nil {
		return "", false, false, err
	}
	defer key.Close()
	value, kind, err := key.GetStringValue(name)
	if errors.Is(err, registry.ErrNotExist) {
		// a new one is made as Windows makes its own Path
		return "", true, false, nil
	}
	return value, kind == registry.EXPAND_SZ, true, err
}

func (e registryEnv) set(name, value string, expand bool) error {
	key, err := registry.OpenKey(registry.CURRENT_USER, e.key, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	if expand {
		return key.SetExpandStringValue(name, value)
	}
	return key.SetStringValue(name, value)
}

func (e registryEnv) remove(name string) error {
	key, err := registry.OpenKey(registry.CURRENT_USER, e.key, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	return key.DeleteValue(name)
}

var sendMessageTimeout = windows.NewLazySystemDLL("user32.dll").NewProc("SendMessageTimeoutW")

func (registryEnv) broadcast() {
	const (
		hwndBroadcast   = 0xffff
		wmSettingChange = 0x001a
		smtoAbortIfHung = 0x0002
		timeoutMs       = 5000
	)
	what, err := windows.UTF16PtrFromString("Environment")
	if err != nil || sendMessageTimeout.Find() != nil {
		return // a new log on reads the registry anyway
	}
	var result uintptr
	_, _, _ = sendMessageTimeout.Call(hwndBroadcast, wmSettingChange, 0, uintptr(unsafe.Pointer(what)), smtoAbortIfHung, timeoutMs, uintptr(unsafe.Pointer(&result)))
}

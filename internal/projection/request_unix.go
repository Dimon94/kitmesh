//go:build darwin || linux

package projection

import (
	"runtime"

	"github.com/ebitengine/purego"
)

func requestLibrary() (func(string) (uintptr, error), func(), error) {
	name := "libsqlite3.so.0"
	if runtime.GOOS == "darwin" {
		name = "/usr/lib/libsqlite3.dylib"
	}
	handle, err := purego.Dlopen(name, purego.RTLD_LOCAL|purego.RTLD_NOW)
	if err != nil {
		return nil, nil, err
	}
	return func(symbol string) (uintptr, error) { return purego.Dlsym(handle, symbol) },
		func() { purego.Dlclose(handle) }, nil
}

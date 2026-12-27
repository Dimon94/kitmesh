package projection

import "golang.org/x/sys/windows"

func requestLibrary() (func(string) (uintptr, error), func(), error) {
	dll := windows.NewLazySystemDLL("winsqlite3.dll")
	if err := dll.Load(); err != nil {
		return nil, nil, err
	}
	return func(symbol string) (uintptr, error) {
		proc := dll.NewProc(symbol)
		if err := proc.Find(); err != nil {
			return 0, err
		}
		return proc.Addr(), nil
	}, func() { windows.FreeLibrary(windows.Handle(dll.Handle())) }, nil
}

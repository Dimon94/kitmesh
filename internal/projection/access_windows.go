package projection

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

const noFollow = 0

func searchExecutable(info os.FileInfo, path string) bool {
	return info.Mode().IsRegular() && strings.EqualFold(filepath.Ext(path), ".exe")
}

func singleLink(file *os.File, _ os.FileInfo) bool {
	var info windows.ByHandleFileInformation
	return windows.GetFileInformationByHandle(windows.Handle(file.Fd()), &info) == nil && info.NumberOfLinks == 1
}

func checkDirectoryWrite(string) error { return nil }

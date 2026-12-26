package hostprofile

import "golang.org/x/sys/windows"

func canExecuteFile(path string) bool {
	return canOpen(path, windows.FILE_EXECUTE, 0)
}

func canCreateDirectory(dir string) bool {
	// 目录的 FILE_ADD_SUBDIRECTORY 与文件的 FILE_APPEND_DATA 共用权限位。
	return canOpen(dir, windows.FILE_APPEND_DATA|windows.FILE_TRAVERSE, windows.FILE_FLAG_BACKUP_SEMANTICS)
}

func canOpen(name string, access, flags uint32) bool {
	path, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return false
	}
	handle, err := windows.CreateFile(path, access,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, flags, 0)
	if err != nil {
		return false
	}
	return windows.CloseHandle(handle) == nil
}

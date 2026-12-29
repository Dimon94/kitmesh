package transport

import (
	"os"
	"strconv"
	"syscall"
)

func workOwners(work os.FileInfo) ([]int, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	var owners []int
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		info, err := entry.Info()
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if info.Sys().(*syscall.Stat_t).Uid != uint32(os.Getuid()) {
			continue
		}
		cwd, err := os.Stat("/proc/" + entry.Name() + "/cwd")
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if os.SameFile(work, cwd) {
			owners = append(owners, pid)
		}
	}
	return owners, nil
}

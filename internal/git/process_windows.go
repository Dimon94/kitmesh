package git

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"syscall"
)

func cancelTree(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Cancel = func() error {
		kill := exec.Command("taskkill.exe", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))
		kill.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		return kill.Run()
	}
}

func directoryID(dir string) (string, error) {
	file, err := os.Open(dir)
	if err != nil {
		return "", err
	}
	defer file.Close()
	var st syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(syscall.Handle(file.Fd()), &st); err != nil {
		return "", err
	}
	return fmt.Sprintf("%d:%d", st.VolumeSerialNumber, uint64(st.FileIndexHigh)<<32|uint64(st.FileIndexLow)), nil
}

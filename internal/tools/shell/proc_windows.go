//go:build windows

package shell

import (
	"os/exec"
	"strconv"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	createNewProcessGroup = 0x00000200
	createNoWindow        = 0x08000000
)

// newShellCommand builds cmd.exe /d /s /c "<command>". SysProcAttr.CmdLine is
// set verbatim: Go's default quoting would backslash-escape embedded quotes,
// which cmd.exe does not understand. /s strips the outer quote pair we add.
func newShellCommand(command string) *exec.Cmd {
	cmd := exec.Command("cmd.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CmdLine:       "cmd.exe /d /s /c \"" + command + "\"",
		CreationFlags: createNewProcessGroup | createNoWindow,
		HideWindow:    true,
	}
	return cmd
}

// processTree keeps the shell and its descendants inside a Windows Job Object
// with KILL_ON_JOB_CLOSE. TerminateJobObject kills the whole tree even when a
// child (for example ping.exe) would outlive cmd.exe.
type processTree struct {
	cmd *exec.Cmd
	job windows.Handle
}

func startProcessTree(cmd *exec.Cmd) (*processTree, error) {
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	pt := &processTree{cmd: cmd}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return pt, nil
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
	if err != nil {
		_ = windows.CloseHandle(job)
		return pt, nil
	}
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		_ = windows.CloseHandle(job)
		return pt, nil
	}
	err = windows.AssignProcessToJobObject(job, h)
	_ = windows.CloseHandle(h)
	if err != nil {
		_ = windows.CloseHandle(job)
		return pt, nil
	}
	pt.job = job
	return pt, nil
}

func (p *processTree) Kill() {
	if p == nil {
		return
	}
	if p.job != 0 {
		_ = windows.TerminateJobObject(p.job, 1)
	}
	if p.cmd != nil && p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
	}
	if p.job == 0 && p.cmd != nil && p.cmd.Process != nil {
		tk := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(p.cmd.Process.Pid))
		tk.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow, HideWindow: true}
		_ = tk.Run()
	}
}

func (p *processTree) Close() {
	if p != nil && p.job != 0 {
		_ = windows.CloseHandle(p.job)
		p.job = 0
	}
}

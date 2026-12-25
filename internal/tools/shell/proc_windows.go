//go:build windows

package shell

import (
	"encoding/base64"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	createNewProcessGroup = 0x00000200
	createNoWindow        = 0x08000000

	// windowsPowerShell is the built-in Windows PowerShell 5.1 executable.
	windowsPowerShell = "powershell.exe"
	// windowsCommandLineLimit is the CreateProcessW command-line limit in
	// UTF-16 code units, including the terminating NUL. The actual limit is
	// 32767.
	windowsCommandLineLimit = 32767
)

// encodePowerShellScript encodes script as base64 of UTF-16LE, the format
// required by powershell.exe -EncodedCommand. UTF-16LE also carries newlines,
// quotes and non-ASCII characters without any command-line escaping.
func encodePowerShellScript(script string) string {
	u := utf16.Encode([]rune(script))
	b := make([]byte, len(u)*2)
	for i, c := range u {
		b[i*2] = byte(c)
		b[i*2+1] = byte(c >> 8)
	}
	return base64.StdEncoding.EncodeToString(b)
}

// buildPowerShellWrapper returns the Windows PowerShell 5.1 script that sets
// the console/output encoding, runs the user command from a base64 UTF-8
// payload (so quotes, newlines and Unicode need no escaping), and preserves
// the PowerShell exit code: `exit N` terminates the process with N; otherwise
// a non-null $LASTEXITCODE (the last native command exit code) is returned.
// The wrapper replaces Console.Out/Console.Error with StreamWriters of the
// chosen .NET encoding so cmdlet output is written in that encoding even when
// Windows cannot set it as a console code page (UTF-16BE, UTF-32, EUC-JP).
func buildPowerShellWrapper(command string, enc *outputEncoding) string {
	if enc == nil {
		enc = defaultOutputEncoding()
	}
	// Append a sentinel inside the same script block so it can capture $?
	// for the last user pipeline; $? read after dot-sourcing the block would
	// only describe the dot-source operation itself. The assignment emits no
	// output, and `exit N` in the user command still terminates immediately.
	commandB64 := base64.StdEncoding.EncodeToString([]byte(command + "\n$__moteOk = $?"))
	return strings.Join([]string{
		"$ProgressPreference = 'SilentlyContinue'",
		"$ErrorActionPreference = 'Continue'",
		"$__moteEnc = " + enc.PSEncoding,
		"try { [Console]::OutputEncoding = $__moteEnc } catch { }",
		"try { $OutputEncoding = $__moteEnc } catch { }",
		"try {",
		"  $__moteOut = New-Object System.IO.StreamWriter([Console]::OpenStandardOutput(), $__moteEnc)",
		"  $__moteOut.AutoFlush = $true",
		"  [Console]::SetOut($__moteOut)",
		"  $__moteErr = New-Object System.IO.StreamWriter([Console]::OpenStandardError(), $__moteEnc)",
		"  $__moteErr.AutoFlush = $true",
		"  [Console]::SetError($__moteErr)",
		"} catch { }",
		"$global:LASTEXITCODE = $null",
		"$__moteOk = $null",
		"try {",
		"  . ([ScriptBlock]::Create([System.Text.Encoding]::UTF8.GetString([System.Convert]::FromBase64String('" + commandB64 + "'))))",
		"} catch {",
		"  try { [Console]::Error.WriteLine('PowerShell error: ' + $_.Exception.Message) } catch { }",
		"  exit 1",
		"}",
		"$__moteCode = 0",
		"if ($null -ne $LASTEXITCODE) { $__moteCode = $LASTEXITCODE } elseif ($__moteOk -eq $false) { $__moteCode = 1 }",
		"exit $__moteCode",
	}, "\n")
}

func powerShellArgs(command string, enc *outputEncoding) ([]string, int) {
	script := buildPowerShellWrapper(command, enc)
	args := []string{
		"-NoLogo", "-NoProfile", "-NonInteractive",
		"-ExecutionPolicy", "Bypass",
		"-EncodedCommand", encodePowerShellScript(script),
	}
	exe, err := exec.LookPath(windowsPowerShell)
	if err != nil || exe == "" {
		exe = windowsPowerShell
	}
	// Every argument is ASCII without spaces or quotes, so Go adds no quoting.
	n := len(exe)
	for _, a := range args {
		n += 1 + len(a)
	}
	return args, n + 1 // terminating NUL
}

// validateShellCommand rejects commands whose -EncodedCommand command line
// would exceed the CreateProcessW limit, with a clear error before any process
// starts (or an elevated approval is requested). The base64 wrapper adds about
// 3.5x the UTF-8 command length, so very long commands should live in a script
// file inside the workspace.
func validateShellCommand(command string, enc *outputEncoding) error {
	_, n := powerShellArgs(command, enc)
	if n > windowsCommandLineLimit {
		return fmt.Errorf("command is too long for the Windows PowerShell -EncodedCommand transport: the encoded command line is about %d characters (CreateProcessW limit %d); shorten the command or put it in a script file in the workspace", n, windowsCommandLineLimit)
	}
	return nil
}

// newShellCommand builds the Windows PowerShell 5.1 invocation:
//
// powershell.exe -NoLogo -NoProfile -NonInteractive -ExecutionPolicy Bypass -EncodedCommand <base64 UTF-16LE wrapper>
//
// The wrapper contains the user command as base64 UTF-8, so embedded quotes,
// newlines and Unicode never touch the Windows command-line parser. Go's
// default Windows argv quoting is sufficient because every argument is ASCII
// with no spaces or quotes.
func newShellCommand(command string, enc *outputEncoding) *exec.Cmd {
	args, _ := powerShellArgs(command, enc)
	cmd := exec.Command(windowsPowerShell, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: createNewProcessGroup | createNoWindow,
		HideWindow:    true,
	}
	return cmd
}

// processTree keeps the PowerShell process and its descendants inside a Windows
// Job Object with KILL_ON_JOB_CLOSE. TerminateJobObject kills the whole tree
// even when a child (for example a native program or nested powershell.exe)
// would outlive the shell.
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

//go:build linux

package workspace

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Linux implementation: Landlock unprivileged filesystem restriction.
//
// The Host process is never restricted. Ordinary file/search tools and shell
// commands run through a helper re-exec of the same binary, which applies a
// Landlock ruleset to itself before touching user data. The rules give:
//   - full read/write access only under the canonical workspace root;
//   - read/execute-only access to standard system runtime locations so shells
//     and dynamically linked programs can start;
//   - read/write only for the null/zero/random character devices.
//
// Everything else (other user files under /home, /root, /tmp, other mounts,
// /proc/other-pid write, ...) is denied by the kernel.

type osBoundaryState struct {
	root string
	abi  int
}

const (
	landlockRulePathBeneath = 1
	// Landlock access rights (ABI 1..3). Bits above what the running ABI
	// supports are masked off before creating the ruleset.
	landlockAccessFSAllABI1 = unix.LANDLOCK_ACCESS_FS_EXECUTE |
		unix.LANDLOCK_ACCESS_FS_WRITE_FILE |
		unix.LANDLOCK_ACCESS_FS_READ_FILE |
		unix.LANDLOCK_ACCESS_FS_READ_DIR |
		unix.LANDLOCK_ACCESS_FS_REMOVE_DIR |
		unix.LANDLOCK_ACCESS_FS_REMOVE_FILE |
		unix.LANDLOCK_ACCESS_FS_MAKE_CHAR |
		unix.LANDLOCK_ACCESS_FS_MAKE_DIR |
		unix.LANDLOCK_ACCESS_FS_MAKE_REG |
		unix.LANDLOCK_ACCESS_FS_MAKE_SOCK |
		unix.LANDLOCK_ACCESS_FS_MAKE_FIFO |
		unix.LANDLOCK_ACCESS_FS_MAKE_BLOCK |
		unix.LANDLOCK_ACCESS_FS_MAKE_SYM
)

type landlockRulesetAttr struct {
	HandledAccessFS uint64
}

type landlockPathBeneathAttr struct {
	AllowedAccess uint64
	ParentFd      int32
	_             uint32
}

// landlockHandledMask returns the filesystem access rights handled for an ABI.
func landlockHandledMask(abi int) uint64 {
	mask := uint64(landlockAccessFSAllABI1)
	if abi >= 2 {
		mask |= unix.LANDLOCK_ACCESS_FS_REFER
	}
	if abi >= 3 {
		mask |= unix.LANDLOCK_ACCESS_FS_TRUNCATE
	}
	return mask
}

func landlockABI() (int, error) {
	r1, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, unix.LANDLOCK_CREATE_RULESET_VERSION)
	if errno != 0 {
		return 0, errno
	}
	return int(r1), nil
}

func landlockAddPathRule(rulesetFD int, path string, access uint64) error {
	fd, err := unix.Open(path, unix.O_PATH|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	attr := landlockPathBeneathAttr{AllowedAccess: access, ParentFd: int32(fd)}
	_, _, errno := unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, uintptr(rulesetFD), landlockRulePathBeneath, uintptr(unsafe.Pointer(&attr)), 0, 0, 0)
	if errno != 0 {
		return errno
	}
	return nil
}

// applyLandlock installs and enforces the ruleset on the current thread and
// all future children. It must only be called in a short-lived helper process
// (or before syscall.Exec of the real shell): Landlock cannot be relaxed.
func applyLandlock(root string) error {
	abi, err := landlockABI()
	if err != nil {
		return fmt.Errorf("Landlock is unavailable: %w (Linux kernel >= 5.13 with CONFIG_SECURITY_LANDLOCK is required)", err)
	}
	handled := landlockHandledMask(abi)
	attr := landlockRulesetAttr{HandledAccessFS: handled}
	rulesetFD, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, uintptr(unsafe.Pointer(&attr)), unsafe.Sizeof(attr), 0)
	if errno != 0 {
		return fmt.Errorf("landlock_create_ruleset: %w", errno)
	}
	rfd := int(rulesetFD)
	defer unix.Close(rfd)

	ro := (unix.LANDLOCK_ACCESS_FS_EXECUTE | unix.LANDLOCK_ACCESS_FS_READ_FILE | unix.LANDLOCK_ACCESS_FS_READ_DIR) & handled
	rx := (unix.LANDLOCK_ACCESS_FS_READ_FILE | unix.LANDLOCK_ACCESS_FS_WRITE_FILE) & handled
	if err := landlockAddPathRule(rfd, root, handled); err != nil {
		return fmt.Errorf("landlock rule for workspace %q: %w", root, err)
	}
	for _, dir := range []string{"/usr", "/usr/local", "/bin", "/sbin", "/lib", "/lib64", "/lib32", "/etc", "/proc", "/sys", "/dev"} {
		if err := landlockAddPathRule(rfd, dir, ro); err != nil {
			if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ENOTDIR) {
				continue
			}
			// Some minimal systems lack /sys or /proc; ENOENT is ignored above.
			// EACCES/EINVAL means Landlock could not be established safely.
			return fmt.Errorf("landlock rule for %q: %w", dir, err)
		}
	}
	for _, dev := range []string{"/dev/null", "/dev/zero", "/dev/full", "/dev/random", "/dev/urandom", "/dev/tty"} {
		if err := landlockAddPathRule(rfd, dev, rx); err != nil {
			if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ENOTDIR) {
				continue
			}
			return fmt.Errorf("landlock rule for %q: %w", dev, err)
		}
	}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("PR_SET_NO_NEW_PRIVS: %w", err)
	}
	if _, _, errno := unix.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, uintptr(rfd), 0, 0); errno != 0 {
		return fmt.Errorf("landlock_restrict_self: %w", errno)
	}
	return nil
}

func newPlatformOSBoundary(root string) (*osBoundaryState, error) {
	abi, err := landlockABI()
	if err != nil {
		return nil, newOSBoundaryError("Linux Landlock", "%v; Linux kernel >= 5.13 with CONFIG_SECURITY_LANDLOCK is required", err)
	}
	if abi < 1 {
		return nil, newOSBoundaryError("Linux Landlock", "kernel returned ABI %d", abi)
	}
	return &osBoundaryState{root: root, abi: abi}, nil
}

func (s *osBoundaryState) mechanism() string { return "Linux Landlock" }

func (s *osBoundaryState) close() {}

func (s *osBoundaryState) prepareHelperCommand(cmd *exec.Cmd) error {
	// Linux helpers apply Landlock themselves in applySelfOSBoundary before
	// reading any request or executing a shell. No launch-time token is needed.
	return nil
}

// shellExecSpec is shared with the Windows build for the helper protocol.
type shellExecSpec struct {
	Path string   `json:"path"`
	Args []string `json:"args"`
	Dir  string   `json:"dir"`
	Env  []string `json:"env"`
}

func (s *osBoundaryState) wrapShellCommand(original *exec.Cmd) (*exec.Cmd, error) {
	spec := shellExecSpec{
		Path: original.Path,
		Args: append([]string(nil), original.Args...),
		Dir:  original.Dir,
		Env:  append([]string(nil), original.Env...),
	}
	if spec.Env == nil {
		spec.Env = os.Environ()
	}
	data, err := json.Marshal(spec)
	if err != nil {
		return nil, fmt.Errorf("encode shell helper spec: %w", err)
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("resolve helper executable: %w", err)
	}
	helper := exec.Command(exe)
	helper.Env = append(os.Environ(),
		osHelperEnv+"=shell",
		osHelperRootEnv+"="+s.root,
		osShellSpecEnv+"="+base64.StdEncoding.EncodeToString(data),
	)
	helper.Dir = original.Dir
	helper.Stdin = original.Stdin
	helper.Stdout = original.Stdout
	helper.Stderr = original.Stderr
	helper.WaitDelay = original.WaitDelay
	if original.SysProcAttr != nil {
		cp := *original.SysProcAttr
		helper.SysProcAttr = &cp
	} else {
		helper.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	}
	helper.SysProcAttr.Setpgid = true
	return helper, nil
}

// applySelfOSBoundary runs inside the Linux helper process before any tool
// code or original shell inherits execution.
func applySelfOSBoundary(root string) error {
	if strings.TrimSpace(root) == "" {
		return errors.New("missing workspace root for Landlock helper")
	}
	return applyLandlock(root)
}

func runShellHelperAndExit() {
	raw := os.Getenv(osShellSpecEnv)
	data, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		fmt.Fprintln(os.Stderr, "os sandbox shell helper: invalid spec:", err)
		os.Exit(126)
	}
	var spec shellExecSpec
	if err := json.Unmarshal(data, &spec); err != nil {
		fmt.Fprintln(os.Stderr, "os sandbox shell helper: decode spec:", err)
		os.Exit(126)
	}
	root := os.Getenv(osHelperRootEnv)
	if err := applySelfOSBoundary(root); err != nil {
		fmt.Fprintln(os.Stderr, "os sandbox shell helper:", err)
		os.Exit(126)
	}
	if err := os.Chdir(spec.Dir); err != nil {
		fmt.Fprintln(os.Stderr, "os sandbox shell helper: chdir:", err)
		os.Exit(126)
	}
	if err := syscall.Exec(spec.Path, spec.Args, spec.Env); err != nil {
		fmt.Fprintln(os.Stderr, "os sandbox shell helper: exec:", err)
		os.Exit(126)
	}
}

var _ = filepath.Clean

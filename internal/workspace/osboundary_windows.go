//go:build windows

package workspace

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Windows implementation (stage 37): DSH-style WRITE_RESTRICTED token with a
// per-workspace write capability SID, Low integrity, and a Low no-write-up
// label on the workspace tree. The existing Job Object still kills the shell
// process tree. This mechanism enforces writes/deletes only; reads remain
// governed by the path-level checks (WRITE_RESTRICTED only gates write
// accesses), and the docs say so explicitly.

type osBoundaryState struct {
	root      string
	sid       *windows.SID
	sidString string
	token     windows.Token
}

var (
	advapi32DLL          = windows.NewLazySystemDLL("advapi32.dll")
	kernel32DLL          = windows.NewLazySystemDLL("kernel32.dll")
	procGetNamedSec      = advapi32DLL.NewProc("GetNamedSecurityInfoW")
	procSetEntriesACL    = advapi32DLL.NewProc("SetEntriesInAclW")
	procInitSD           = advapi32DLL.NewProc("InitializeSecurityDescriptor")
	procSetDacl          = advapi32DLL.NewProc("SetSecurityDescriptorDacl")
	procSetSacl          = advapi32DLL.NewProc("SetSecurityDescriptorSacl")
	procMakeSelfRel      = advapi32DLL.NewProc("MakeSelfRelativeSD")
	procSetFileSec       = advapi32DLL.NewProc("SetFileSecurityW")
	procCreateRestricted = advapi32DLL.NewProc("CreateRestrictedToken")
	procInitializeAcl    = advapi32DLL.NewProc("InitializeAcl")
	procAddMandatoryAce  = advapi32DLL.NewProc("AddMandatoryAce")
	procLookupPrivilege  = advapi32DLL.NewProc("LookupPrivilegeValueW")
	procAdjustPrivileges = advapi32DLL.NewProc("AdjustTokenPrivileges")
	procLocalAlloc       = kernel32DLL.NewProc("LocalAlloc")
	procLocalFree        = kernel32DLL.NewProc("LocalFree")
)

const (
	seFileObject        = 1
	daclSecurityInfo    = 0x00000004
	labelSecurityInfo   = 0x00000010
	grantAccessMode     = 1
	trusteeIsSID        = 0
	trusteeTypeUnknown  = 0
	objectInheritACE    = 0x1
	containerInheritACE = 0x2
	fileAllAccess       = uint32(0x001F01FF)

	// CreateRestrictedToken flags and token information classes.
	disableMaxPrivilege           = 0x00000001
	writeRestrictedFlag           = 0x00000008
	tokenGroupsClass              = 2
	tokenDefaultDaclClass         = 6
	tokenRestrictedSidsClass      = 11
	tokenIntegrityLevelClass      = 25
	seGroupIntegrity              = 0x00000010
	seGroupLogonID                = 0xC0000000
	systemMandatoryLabelNoWriteUp = 0x00000001
	aclRevision                   = 2
	localAllocLPTR                = 0x0040
	sePrivilegeEnabled            = 0x00000002
)

// trusteeW / explicitAccessW mirror the Win32 ACL structures used by
// SetEntriesInAclW. TrusteeForm=TRUSTEE_IS_SID means ptstrName is a PSID.
type trusteeW struct {
	pMultipleTrustee         uintptr
	multipleTrusteeOperation uint32
	trusteeForm              uint32
	trusteeType              uint32
	_                        uint32
	ptstrName                uintptr
}

type explicitAccessW struct {
	accessPermissions uint32
	accessMode        uint32
	inheritance       uint32
	_                 uint32
	trustee           trusteeW
}

func newTrusteeAccess(sid *windows.SID, mask, mode, inheritance uint32) explicitAccessW {
	return explicitAccessW{
		accessPermissions: mask,
		accessMode:        mode,
		inheritance:       inheritance,
		trustee: trusteeW{
			trusteeForm: trusteeIsSID,
			trusteeType: trusteeTypeUnknown,
			ptstrName:   uintptr(unsafe.Pointer(sid)),
		},
	}
}

// workspaceWriteSID derives the per-workspace write capability SID
// deterministically from the canonical workspace path (SHA-256 split into
// four sub-authorities). It is not an account or AppContainer SID; it is only
// a capability identity placed in the restricting-SID list and in the
// workspace's DACL.
func workspaceWriteSID(root string) (*windows.SID, error) {
	sum := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(root))))
	a := binary.LittleEndian.Uint32(sum[0:4])
	b := binary.LittleEndian.Uint32(sum[4:8])
	c := binary.LittleEndian.Uint32(sum[8:12])
	d := binary.LittleEndian.Uint32(sum[12:16])
	return windows.StringToSid(fmt.Sprintf("S-1-5-21-%d-%d-%d-%d", a, b, c, d))
}

// ptrFromUintptr turns an address returned by a Win32 call (or decoded from a
// native structure) back into a pointer without triggering go vet's direct
// uintptr-to-unsafe.Pointer warning. The memory must stay valid; callers keep
// the owning allocation alive for the duration of the use.
func ptrFromUintptr(p uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&p))
}

// materializeInheritedACEs clears the INHERITED_ACE flag on every ACE in the
// private DACL copy returned by GetNamedSecurityInfoW. A raw SetFileSecurityW
// write does not trigger SetNamedSecurityInfoW's inheritance re-propagation;
// writing old inherited grants back as explicit ACEs keeps every existing
// grant intact. Safe to call only on a DACL copy owned by the caller.
func materializeInheritedACEs(acl uintptr) error {
	if acl == 0 {
		return nil
	}
	const inheritedACE = 0x10
	base := ptrFromUintptr(acl)
	count := *(*uint16)(unsafe.Add(base, 4))
	off := uintptr(8)
	for i := 0; i < int(count); i++ {
		ace := unsafe.Add(base, off)
		flags := *(*byte)(unsafe.Add(ace, 1))
		if flags&inheritedACE != 0 {
			*(*byte)(unsafe.Add(ace, 1)) = flags &^ inheritedACE
		}
		size := *(*uint16)(unsafe.Add(ace, 2))
		if size < 4 {
			return fmt.Errorf("invalid ACE size %d at index %d", size, i)
		}
		off += uintptr(size)
	}
	return nil
}

// setACLForSID adds one access-allowed ACE for sid to path's DACL using direct
// Win32 APIs: GetNamedSecurityInfoW + SetEntriesInAclW, then a self-relative
// descriptor written with SetFileSecurityW. SetFileSecurityW does not trigger
// SetNamedSecurityInfoW's eager inheritance re-propagation (which hung on a
// 7000-entry ancestor in stage 33) and never spawns icacls. Existing inherited
// ACEs are materialized as explicit first so raw writes keep all old grants.
func setACLForSID(path string, sid *windows.SID, mask, inheritance uint32) error {
	pathp, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	var oldDACL uintptr
	var sd uintptr
	rc, _, _ := procGetNamedSec.Call(
		uintptr(unsafe.Pointer(pathp)), seFileObject, daclSecurityInfo,
		0, 0, uintptr(unsafe.Pointer(&oldDACL)), 0, uintptr(unsafe.Pointer(&sd)),
	)
	if rc != 0 {
		return fmt.Errorf("GetNamedSecurityInfoW: %w", syscall.Errno(rc))
	}
	if sd != 0 {
		defer procLocalFree.Call(sd)
	}
	if err := materializeInheritedACEs(oldDACL); err != nil {
		return err
	}
	ea := newTrusteeAccess(sid, mask, grantAccessMode, inheritance)
	var newDACL uintptr
	rc, _, _ = procSetEntriesACL.Call(
		1, uintptr(unsafe.Pointer(&ea)), oldDACL, uintptr(unsafe.Pointer(&newDACL)),
	)
	if rc != 0 {
		return fmt.Errorf("SetEntriesInAclW: %w", syscall.Errno(rc))
	}
	if newDACL != 0 {
		defer procLocalFree.Call(newDACL)
	}

	var absSD [8]uint64
	r1, _, callErr := procInitSD.Call(uintptr(unsafe.Pointer(&absSD[0])), 1)
	if r1 == 0 {
		return fmt.Errorf("InitializeSecurityDescriptor: %v", callErr)
	}
	r1, _, callErr = procSetDacl.Call(uintptr(unsafe.Pointer(&absSD[0])), 1, newDACL, 0)
	if r1 == 0 {
		return fmt.Errorf("SetSecurityDescriptorDacl: %v", callErr)
	}
	var selfRelLen uint32
	_, _, _ = procMakeSelfRel.Call(uintptr(unsafe.Pointer(&absSD[0])), 0, uintptr(unsafe.Pointer(&selfRelLen)))
	if selfRelLen == 0 {
		return fmt.Errorf("MakeSelfRelativeSD size query failed: %v", callErr)
	}
	selfRel := make([]byte, selfRelLen)
	r1, _, callErr = procMakeSelfRel.Call(
		uintptr(unsafe.Pointer(&absSD[0])),
		uintptr(unsafe.Pointer(&selfRel[0])),
		uintptr(unsafe.Pointer(&selfRelLen)),
	)
	if r1 == 0 {
		return fmt.Errorf("MakeSelfRelativeSD: %v", callErr)
	}
	r1, _, callErr = procSetFileSec.Call(
		uintptr(unsafe.Pointer(pathp)), daclSecurityInfo, uintptr(unsafe.Pointer(&selfRel[0])),
	)
	if r1 == 0 {
		return fmt.Errorf("SetFileSecurityW: %v", callErr)
	}
	return nil
}

// lowLabelSID returns the Low mandatory integrity SID S-1-16-4096.
func lowLabelSID() (*windows.SID, error) { return windows.StringToSid("S-1-16-4096") }

// setLowLabel writes a single Low no-write-up mandatory label ACE to path's
// SACL. Directories get an inheritable (OI|CI) label so new children are Low;
// files get a non-inheritable label. Uses SetFileSecurityW(LABEL_SECURITY_INFORMATION)
// so the label write does not touch the DACL or trigger its propagation.
func setLowLabel(path string, lowSID *windows.SID, dir bool) error {
	pathp, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	aclSize := uint32(8 + 4 + 4 + lowSID.Len())
	acl, _, _ := procLocalAlloc.Call(localAllocLPTR, uintptr(aclSize))
	if acl == 0 {
		return errors.New("LocalAlloc for Low label ACL failed")
	}
	defer procLocalFree.Call(acl)
	r1, _, callErr := procInitializeAcl.Call(acl, uintptr(aclSize), aclRevision)
	if r1 == 0 {
		return fmt.Errorf("InitializeAcl: %v", callErr)
	}
	var aceFlags uintptr
	if dir {
		aceFlags = objectInheritACE | containerInheritACE
	}
	r1, _, callErr = procAddMandatoryAce.Call(
		acl, aclRevision, aceFlags, systemMandatoryLabelNoWriteUp, uintptr(unsafe.Pointer(lowSID)),
	)
	if r1 == 0 {
		return fmt.Errorf("AddMandatoryAce: %v", callErr)
	}

	var absSD [8]uint64
	r1, _, callErr = procInitSD.Call(uintptr(unsafe.Pointer(&absSD[0])), 1)
	if r1 == 0 {
		return fmt.Errorf("InitializeSecurityDescriptor: %v", callErr)
	}
	r1, _, callErr = procSetSacl.Call(uintptr(unsafe.Pointer(&absSD[0])), 1, acl, 0)
	if r1 == 0 {
		return fmt.Errorf("SetSecurityDescriptorSacl: %v", callErr)
	}
	var selfRelLen uint32
	_, _, _ = procMakeSelfRel.Call(uintptr(unsafe.Pointer(&absSD[0])), 0, uintptr(unsafe.Pointer(&selfRelLen)))
	if selfRelLen == 0 {
		return errors.New("MakeSelfRelativeSD size query failed for Low label")
	}
	selfRel := make([]byte, selfRelLen)
	r1, _, callErr = procMakeSelfRel.Call(
		uintptr(unsafe.Pointer(&absSD[0])),
		uintptr(unsafe.Pointer(&selfRel[0])),
		uintptr(unsafe.Pointer(&selfRelLen)),
	)
	if r1 == 0 {
		return fmt.Errorf("MakeSelfRelativeSD: %v", callErr)
	}
	r1, _, callErr = procSetFileSec.Call(
		uintptr(unsafe.Pointer(pathp)), labelSecurityInfo, uintptr(unsafe.Pointer(&selfRel[0])),
	)
	if r1 == 0 {
		return fmt.Errorf("SetFileSecurityW(label): %v", callErr)
	}
	return nil
}

// grantWorkspaceTree gives the workspace write capability SID full access to
// the workspace root and every existing regular descendant, and applies the
// Low no-write-up label to all of them. Directories get inheritable ACEs so
// children created later inherit both the capability grant and the label.
// Symlink/reparse entries are skipped so we never modify outside targets.
func grantWorkspaceTree(root string, sid, lowSID *windows.SID) error {
	walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == root {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		isDir := d.IsDir()
		var inherit uint32
		if isDir {
			inherit = objectInheritACE | containerInheritACE
		}
		if err := setACLForSID(path, sid, fileAllAccess, inherit); err != nil {
			return fmt.Errorf("workspace %s: %w", path, err)
		}
		if err := setLowLabel(path, lowSID, isDir); err != nil {
			return fmt.Errorf("workspace Low label %s: %w", path, err)
		}
		return nil
	})
	if walkErr != nil {
		return walkErr
	}
	if err := setACLForSID(root, sid, fileAllAccess, objectInheritACE|containerInheritACE); err != nil {
		return fmt.Errorf("workspace root %s: %w", root, err)
	}
	if err := setLowLabel(root, lowSID, true); err != nil {
		return fmt.Errorf("workspace root Low label %s: %w", root, err)
	}
	return nil
}

// findLogonSID copies the logon-session SID (S-1-5-5-x-y) from the token's
// TokenGroups. Restricting-token child processes need it (with Everyone) for
// early DLL init, CNG, and per-logon objects. The returned SID is allocated
// by Copy and should be released with FreeSid when done if desired.
func findLogonSID(token windows.Token) (*windows.SID, error) {
	var needed uint32
	err := windows.GetTokenInformation(token, tokenGroupsClass, nil, 0, &needed)
	if needed == 0 {
		return nil, fmt.Errorf("GetTokenInformation(TokenGroups) size query: %v", err)
	}
	buf := make([]byte, needed)
	if err := windows.GetTokenInformation(token, tokenGroupsClass, &buf[0], needed, &needed); err != nil {
		return nil, fmt.Errorf("GetTokenInformation(TokenGroups): %w", err)
	}
	count := *(*uint32)(unsafe.Pointer(&buf[0]))
	base := unsafe.Pointer(&buf[0])
	for i := uint32(0); i < count; i++ {
		entry := unsafe.Add(base, uintptr(8+i*16))
		sidPtr := *(*uintptr)(entry)
		attrs := *(*uint32)(unsafe.Add(entry, 8))
		if sidPtr != 0 && attrs&seGroupLogonID != 0 {
			sid, err := (*windows.SID)(ptrFromUintptr(sidPtr)).Copy()
			if err != nil {
				return nil, fmt.Errorf("copy logon SID: %w", err)
			}
			return sid, nil
		}
	}
	return nil, fmt.Errorf("no logon SID (SE_GROUP_LOGON_ID) among %d token groups", count)
}

// enableChangeNotifyPrivilege re-enables SeChangeNotifyPrivilege on the
// restricted token. DISABLE_MAX_PRIVILEGE is documented as retaining that
// privilege, but in practice the restricted token comes back with it disabled
// (the well-known workpen issue: Git usr/bin tools die under a restricted token
// because bypass-traverse is gone). Without it, helper code that resolves an
// ABSOLUTE workspace path fails with Access denied on ancestors even though
// relative paths in the shell work. LookupPrivilegeValue gives the LUID;
// AdjustTokenPrivileges enables the existing privilege entry.
func enableChangeNotifyPrivilege(token windows.Token) error {
	name := windows.StringToUTF16Ptr("SeChangeNotifyPrivilege")
	var luid struct {
		low  uint32
		high int32
	}
	r1, _, callErr := procLookupPrivilege.Call(
		0, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&luid)),
	)
	if r1 == 0 {
		return fmt.Errorf("LookupPrivilegeValueW(SeChangeNotifyPrivilege): %v", callErr)
	}
	tp := struct {
		count uint32
		low   uint32
		high  int32
		attrs uint32
	}{count: 1, low: luid.low, high: luid.high, attrs: sePrivilegeEnabled}
	r1, _, callErr = procAdjustPrivileges.Call(
		uintptr(token), 0, uintptr(unsafe.Pointer(&tp)), 0, 0, 0,
	)
	if r1 == 0 {
		return fmt.Errorf("AdjustTokenPrivileges(SeChangeNotifyPrivilege): %v", callErr)
	}
	// AdjustTokenPrivileges returns TRUE with ERROR_NOT_ALL_ASSIGNED when the
	// privilege entry is absent from the token; fail closed instead of running
	// a token whose absolute-path traversal is broken.
	if errno, ok := callErr.(syscall.Errno); ok && errno != 0 {
		return fmt.Errorf("AdjustTokenPrivileges(SeChangeNotifyPrivilege) not fully assigned: %v", errno)
	}
	return nil
}

// setTokenDefaultDACL appends a full-access ACE for the workspace capability
// SID to the token's default DACL. New kernel objects created by confined
// descendants (e.g. anonymous pipes for stdio of grandchildren) need a
// restricting SID in their default owner/DACL to pass the restricted write
// check; otherwise piped child processes fail with access denied.
func setTokenDefaultDACL(token windows.Token, sid *windows.SID) error {
	var needed uint32
	err := windows.GetTokenInformation(token, tokenDefaultDaclClass, nil, 0, &needed)
	if needed == 0 {
		return fmt.Errorf("GetTokenInformation(TokenDefaultDacl) size query: %v", err)
	}
	buf := make([]byte, needed)
	if err := windows.GetTokenInformation(token, tokenDefaultDaclClass, &buf[0], needed, &needed); err != nil {
		return fmt.Errorf("GetTokenInformation(TokenDefaultDacl): %w", err)
	}
	oldDACL := *(*uintptr)(unsafe.Pointer(&buf[0]))
	if oldDACL == 0 {
		return errors.New("restricted token has no default DACL to extend")
	}
	ea := newTrusteeAccess(sid, fileAllAccess, grantAccessMode, 0)
	var newDACL uintptr
	rc, _, _ := procSetEntriesACL.Call(1, uintptr(unsafe.Pointer(&ea)), oldDACL, uintptr(unsafe.Pointer(&newDACL)))
	if rc != 0 {
		return fmt.Errorf("SetEntriesInAclW(default DACL): %w", syscall.Errno(rc))
	}
	if newDACL != 0 {
		defer procLocalFree.Call(newDACL)
	}
	ptr := newDACL
	if err := windows.SetTokenInformation(token, tokenDefaultDaclClass, (*byte)(unsafe.Pointer(&ptr)), 8); err != nil {
		return fmt.Errorf("SetTokenInformation(TokenDefaultDacl): %w", err)
	}
	return nil
}

// restrictTokenToLowIntegrity sets TokenIntegrityLevel to Low S-1-16-4096 so
// the mandatory no-write-up labels enforced on workspace objects are also
// honoured, blocking writes to medium/high-integrity objects outside.
func restrictTokenToLowIntegrity(token windows.Token, lowSID *windows.SID) error {
	buf := make([]byte, 16+lowSID.Len())
	*(*uintptr)(unsafe.Pointer(&buf[0])) = uintptr(unsafe.Pointer(lowSID))
	*(*uint32)(unsafe.Pointer(&buf[8])) = seGroupIntegrity
	if err := windows.SetTokenInformation(token, tokenIntegrityLevelClass, &buf[0], uint32(len(buf))); err != nil {
		return fmt.Errorf("SetTokenInformation(TokenIntegrityLevel Low): %w", err)
	}
	return nil
}

func newPlatformOSBoundary(root string) (*osBoundaryState, error) {
	sid, err := workspaceWriteSID(root)
	if err != nil {
		return nil, newOSBoundaryError("Windows write-restricted token", "derive workspace write SID: %v", err)
	}
	lowSID, err := lowLabelSID()
	if err != nil {
		return nil, newOSBoundaryError("Windows write-restricted token", "derive Low integrity SID: %v", err)
	}
	var source windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ALL_ACCESS, &source); err != nil {
		return nil, newOSBoundaryError("Windows write-restricted token", "OpenProcessToken(current process): %v", err)
	}
	defer windows.CloseHandle(windows.Handle(source))
	logonSID, err := findLogonSID(source)
	if err != nil {
		return nil, newOSBoundaryError("Windows write-restricted token", "find logon SID: %v", err)
	}
	world, err := windows.StringToSid("S-1-1-0")
	if err != nil {
		return nil, newOSBoundaryError("Windows write-restricted token", "Everyone SID: %v", err)
	}
	// Restricting list (DSH/POC): logon SID + Everyone keep-alive group, plus
	// this workspace's write capability SID. With WRITE_RESTRICTED only write
	// and delete access checks intersect with this list; reads are unchanged.
	restrict := []windows.SIDAndAttributes{
		{Sid: logonSID},
		{Sid: world},
		{Sid: sid},
	}
	var newToken windows.Token
	r1, _, callErr := procCreateRestricted.Call(
		uintptr(source),
		uintptr(disableMaxPrivilege|writeRestrictedFlag),
		0, 0, // no SIDs disabled
		0, 0, // no privileges deleted
		uintptr(len(restrict)), uintptr(unsafe.Pointer(&restrict[0])),
		uintptr(unsafe.Pointer(&newToken)),
	)
	if r1 == 0 || newToken == 0 {
		return nil, newOSBoundaryError("Windows write-restricted token", "CreateRestrictedToken(WRITE_RESTRICTED, %d restricting SIDs) failed: BOOL=%d token=%#x GetLastError=%v", len(restrict), r1, uintptr(newToken), callErr)
	}
	fail := func(what string, err error) (*osBoundaryState, error) {
		_ = windows.CloseHandle(windows.Handle(newToken))
		return nil, newOSBoundaryError("Windows write-restricted token", "%s: %v", what, err)
	}
	if err := enableChangeNotifyPrivilege(newToken); err != nil {
		return fail("restore SeChangeNotifyPrivilege for absolute-path traversal", err)
	}
	if err := grantWorkspaceTree(root, sid, lowSID); err != nil {
		return fail("grant workspace write ACL/Low label", err)
	}
	if err := setTokenDefaultDACL(newToken, sid); err != nil {
		return fail("extend restricted token default DACL", err)
	}
	if err := restrictTokenToLowIntegrity(newToken, lowSID); err != nil {
		return fail("lower restricted token integrity", err)
	}
	return &osBoundaryState{root: root, sid: sid, sidString: sid.String(), token: newToken}, nil
}

func (s *osBoundaryState) mechanism() string { return "Windows WRITE_RESTRICTED token" }

func (s *osBoundaryState) close() {
	if s == nil || s.token == 0 {
		return
	}
	_ = windows.CloseHandle(windows.Handle(s.token))
	s.token = 0
}

func (s *osBoundaryState) prepareHelperCommand(cmd *exec.Cmd) error {
	if s == nil || s.token == 0 {
		return errors.New("Windows restricted token is not initialized")
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Token = syscall.Token(s.token)
	// DSH's Windows ACL sandbox documents that CREATE_NO_WINDOW /
	// CREATE_NEW_CONSOLE children die with STATUS_DLL_INIT_FAILED under the
	// restricted Low-integrity token. Console isolation is unavailable, so
	// strip CREATE_NO_WINDOW and HideWindow before launching helper/shell; the
	// child shares the host console (createNewProcessGroup is left intact).
	cmd.SysProcAttr.HideWindow = false
	cmd.SysProcAttr.CreationFlags &^= 0x08000000
	return nil
}

func (s *osBoundaryState) wrapShellCommand(original *exec.Cmd) (*exec.Cmd, error) {
	if err := s.prepareHelperCommand(original); err != nil {
		return nil, err
	}
	return original, nil
}

// applySelfOSBoundary is the in-helper verification on Windows: the helper
// was launched with the restricted primary token by prepareHelperCommand. It
// checks TokenRestrictedSids contains this workspace's capability SID so an
// accidentally unsandboxed helper refuses to serve a request.
func applySelfOSBoundary(root string) error {
	sid, err := workspaceWriteSID(root)
	if err != nil {
		return fmt.Errorf("derive workspace write SID: %w", err)
	}
	var needed uint32
	err = windows.GetTokenInformation(windows.GetCurrentProcessToken(), tokenRestrictedSidsClass, nil, 0, &needed)
	if needed == 0 {
		return fmt.Errorf("helper token has no TokenRestrictedSids: %v", err)
	}
	buf := make([]byte, needed)
	if err := windows.GetTokenInformation(windows.GetCurrentProcessToken(), tokenRestrictedSidsClass, &buf[0], needed, &needed); err != nil {
		return fmt.Errorf("GetTokenInformation(TokenRestrictedSids): %w", err)
	}
	count := *(*uint32)(unsafe.Pointer(&buf[0]))
	base := unsafe.Pointer(&buf[0])
	for i := uint32(0); i < count; i++ {
		entry := unsafe.Add(base, uintptr(8+i*16))
		sidPtr := *(*uintptr)(entry)
		if sidPtr != 0 && (*windows.SID)(ptrFromUintptr(sidPtr)).Equals(sid) {
			return nil
		}
	}
	return errors.New("helper is not running under the workspace write-restricted token (workspace capability SID absent from TokenRestrictedSids)")
}

// runShellHelperAndExit exists only for the shared init hook in osboundary.go.
// Windows does not use the re-exec shell-helper protocol: wrapShellCommand
// launches the original shell process with the restricted token directly.
func runShellHelperAndExit() {
	fmt.Fprintln(os.Stderr, "mote: internal error: shell helper re-exec marker set on Windows")
	os.Exit(2)
}

package workspace

// Mode is the Host's workspace sandbox state.
type Mode string

const (
	// ModePending means no workspace root has been agreed yet: the first
	// workspace-scoped tool call must ask the user for consent.
	ModePending Mode = "pending"
	// ModeWorkspace means a sandbox root exists and ordinary tools run inside
	// it while targets outside are denied. On Windows writes/deletes are
	// OS-enforced by a WRITE_RESTRICTED token (reads remain path-checked); on
	// Linux Landlock enforces read/write via osboundary*.go. Explicit *_elevated tools ask the user for
	// approval and then run unsandboxed.
	ModeWorkspace Mode = "workspace"
	// ModeNone means the user declined the sandbox: ordinary and elevated
	// workspace-scoped tools have unrestricted filesystem access and ask for
	// no approval.
	ModeNone Mode = "none"
)

// ValidMode reports whether s is one of the known sandbox modes.
func ValidMode(s string) bool {
	switch Mode(s) {
	case ModePending, ModeWorkspace, ModeNone:
		return true
	}
	return false
}

// Access is the filesystem policy observed by a workspace-scoped tool at the
// moment of a call. Root is the base directory for relative paths: the
// canonical sandbox root in workspace mode, the candidate path while pending,
// and the working directory in no-sandbox mode.
type Access struct {
	Mode Mode
	Root string
}

// Accessor yields the current access policy. The Host implements it over its
// mutable sandbox state so a pending -> workspace/none transition made during
// a consent approval takes effect for the very tool call that triggered it.
type Accessor interface {
	Current() Access
}

type fixedAccessor struct{ access Access }

func (f fixedAccessor) Current() Access { return f.access }

// Fixed returns a static accessor for the given workspace root. It is used
// by the static toolkit constructors (New(root)) and by tests.
func Fixed(root string) Accessor {
	return fixedAccessor{access: Access{Mode: ModeWorkspace, Root: root}}
}

// Static returns a static accessor for an explicit access policy.
func Static(access Access) Accessor { return fixedAccessor{access: access} }

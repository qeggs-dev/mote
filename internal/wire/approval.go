package wire

// ApprovalRequest is one pending user approval for an active turn.
// Description carries the model-supplied required description of the tool call.
type ApprovalRequest struct {
	ID          string `json:"id"`
	Tool        string `json:"tool"`
	Description string `json:"description"`
	Action      string `json:"action"`
	Target      string `json:"target"`
	Reason      string `json:"reason,omitempty"`
	Workspace   string `json:"workspace"`
}

// ApprovalResponse is the GET /api/v1/sessions/{id}/approval body. Pending is
// null when the session's active turn is not waiting for a decision.
type ApprovalResponse struct {
	Pending *ApprovalRequest `json:"pending"`
}

// ApprovalDecisionRequest is the POST /api/v1/sessions/{id}/approval body.
// Approve is a pointer so a missing field is rejected instead of meaning false.
type ApprovalDecisionRequest struct {
	ID      string `json:"id"`
	Approve *bool  `json:"approve"`
}

// ApprovalDecisionResponse confirms which request was decided.
type ApprovalDecisionResponse struct {
	OK      bool   `json:"ok"`
	ID      string `json:"id"`
	Approve bool   `json:"approve"`
}

package wire

// WebUIURLRequest is the PUT/DELETE /api/v1/webui body. URL is the complete
// browser-facing WebUI link, including its ?key=<browser-key> query.
type WebUIURLRequest struct {
	URL string `json:"url"`
}

// WebUIResponse is the GET/PUT/DELETE /api/v1/webui body. Available reports
// whether the current Host instance has a registered WebUI link; URL is empty
// when Available is false.
type WebUIResponse struct {
	Available bool   `json:"available"`
	URL       string `json:"url"`
}

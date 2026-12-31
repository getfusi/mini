package daemon

// ConfigPagePath opens a one-server session on the config page for a terminal and answers with
// its single-use link. The request can include FolderHeader.
const ConfigPagePath = "/config-page"

type ConfigPageRequest struct {
	Server string `json:"server"`
}

type ConfigPageResponse struct {
	URL     string `json:"url,omitempty"`
	Error   string `json:"error,omitempty"`
	Message string `json:"message,omitempty"`
}

package configui

// StatusReport is the running mini's view for `mini status`. SettingsError is set when config.yaml
// didn't load and mini runs with the default settings.
type StatusReport struct {
	SettingsError string       `json:"settings_error,omitempty"`
	Servers       []ServerView `json:"servers"`
}

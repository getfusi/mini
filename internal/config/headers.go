package config

import (
	"strings"
	"unicode"
)

// ValidHeaderName is RFC 9110's token, the only header name net/http will send.
func ValidHeaderName(name string) bool {
	return name != "" && !strings.ContainsFunc(name, func(r rune) bool { return !isTokenChar(r) })
}

func isTokenChar(r rune) bool {
	return r <= unicode.MaxASCII &&
		(unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("!#$%&'*+-.^_`|~", r))
}

// MergedHeaders returns the HTTP headers for sc, including injected auth.
func (sc ServerConfig) MergedHeaders() map[string]string {
	headers := make(map[string]string)
	for k, v := range sc.Headers {
		headers[k] = strings.TrimSpace(v)
	}
	if sc.Auth != nil {
		injectAuth(headers, sc.Auth)
	}
	return headers
}

func injectAuth(headers map[string]string, auth *AuthConfig) {
	token := strings.TrimSpace(auth.Token)
	if token == "" {
		return
	}
	name := auth.HeaderName()
	for key := range headers {
		if strings.EqualFold(key, name) {
			delete(headers, key)
		}
	}
	if auth.Type != AuthTypeAPIKey {
		token = "Bearer " + token
	}
	headers[name] = token
}

func (sc ServerConfig) HasStaticAuthHeader() bool {
	if sc.Auth == nil {
		return false
	}
	for name, value := range sc.MergedHeaders() {
		if strings.EqualFold(name, sc.Auth.HeaderName()) && value != "" {
			return true
		}
	}
	return false
}

func (sc ServerConfig) UsesOAuthLogin() bool {
	return sc.IsHTTPTransport() && sc.Auth != nil && sc.Auth.Type == AuthTypeOAuth2 && !sc.HasStaticAuthHeader()
}

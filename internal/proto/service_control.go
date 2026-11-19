package proto

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// ValidWindowsServiceControl validates the SCM service key name, not its
// display name. It is never passed to a shell.
func ValidWindowsServiceControl(p WindowsServiceControlPayload) bool {
	if p.Name == "" || len(p.Name) > 256 || !utf8.ValidString(p.Name) || strings.TrimSpace(p.Name) != p.Name || strings.ContainsAny(p.Name, `/\`) {
		return false
	}
	for _, r := range p.Name {
		if unicode.IsControl(r) {
			return false
		}
	}
	return p.Action == "start" || p.Action == "stop" || p.Action == "restart"
}

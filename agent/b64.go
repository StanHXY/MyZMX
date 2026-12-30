package agent

import (
	"encoding/base64"
	"unicode/utf8"
)

func b64(s string) string {
	for len(s) > 200 || !utf8.ValidString(s) {
		if s == "" {
			return ""
		}
		s = s[:min(len(s)-1, 200)]
	}
	return base64.RawURLEncoding.EncodeToString([]byte(s))
}

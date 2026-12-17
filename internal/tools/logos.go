package tools

import (
	_ "embed"
	"encoding/base64"
	"html/template"
)

// The sign-in page's header: the network's logo, with SealGate's mark in its
// bottom-right corner. A network without a logo here shows SealGate's mark
// alone.

//go:embed sealgate-badge.png
var sealGateBadgePNG []byte

// sealGateBadge is SealGate's mark as a data URL, so the page needs no other
// request.
var sealGateBadge = template.URL("data:image/png;base64," + base64.StdEncoding.EncodeToString(sealGateBadgePNG))

// networkLogos holds each network's logo, by network ID, as inline SVG.
var networkLogos = map[string]template.HTML{
	// Facebook's "f": white behind the blue disc, so the letter stays white in
	// both color schemes.
	"messenger": `<svg viewBox="0 0 24 24" role="img" aria-label="Facebook"><circle cx="12" cy="12" r="11.5" fill="#fff"/>` +
		`<path fill="#0866FF" d="M9.101 23.691v-7.98H6.627v-3.667h2.474v-1.58c0-4.085 1.848-5.978 5.858-5.978.401 0 .955.042 1.468.103a8.68 8.68 0 0 1 1.141.195v3.325a8.623 8.623 0 0 0-.653-.036 26.805 26.805 0 0 0-.733-.009c-.707 0-1.259.096-1.675.309a1.686 1.686 0 0 0-.679.622c-.258.42-.374.995-.374 1.752v1.297h3.919l-.386 2.103-.287 1.564h-3.246v8.245C19.396 23.238 24 18.179 24 12.044c0-6.627-5.373-12-12-12s-12 5.373-12 12c0 5.628 3.874 10.35 9.101 11.647Z"/></svg>`,
}

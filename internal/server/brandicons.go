package server

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"net/http"
)

// brandIconFS embeds the favicon/app icon kit of each approved preset. The
// browser cannot follow a per-browser preset choice for tab and home-screen
// icons, so they stay on the instance default preset (SEALBOX_BRAND_PRESET)
// while the header mark follows the theme.
//
//go:embed brandicons
var brandIconFS embed.FS

// brandIconRoute maps a canonical icon URL to its file inside the preset kit.
type brandIconRoute struct {
	file        string
	contentType string
}

var brandIconRoutes = map[string]brandIconRoute{
	"/favicon.ico":          {"favicon.ico", "image/x-icon"},
	"/favicon.svg":          {"favicon.svg", "image/svg+xml"},
	"/favicon.png":          {"favicon.png", "image/png"},
	"/apple-touch-icon.png": {"apple-touch-icon.png", "image/png"},
	"/icon-192.png":         {"icon-192.png", "image/png"},
	"/icon-512.png":         {"icon-512.png", "image/png"},
	"/maskable-512.png":     {"maskable-512.png", "image/png"},
	"/site.webmanifest":     {"site.webmanifest", "application/manifest+json"},
}

// serveBrandIcon answers a canonical icon path from the preset kit. The
// preset is validated by config already; an unknown one falls back to
// terminal so a zero-value Deps still serves a complete icon set.
func serveBrandIcon(w http.ResponseWriter, r *http.Request, preset string, route brandIconRoute) {
	if preset != "lacre" && preset != "ciruela" {
		preset = "terminal"
	}
	content, err := brandIconFS.ReadFile("brandicons/" + preset + "/" + route.file)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	hash := sha256.Sum256(content)
	w.Header().Set("Content-Type", route.contentType)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Header().Set("ETag", `"`+hex.EncodeToString(hash[:8])+`"`)
	setSVGHeaders(w, route.contentType)
	_, _ = w.Write(content)
}

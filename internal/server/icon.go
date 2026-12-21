package server

import (
	"embed"
	"path"
)

// iconFiles are the app icons, drawn from app/assets/icon.svg by
// `npm run icons` in app/.
//
//go:embed pwa/icons/*.png
var iconFiles embed.FS

// icons are the app icons the manifest lists. A maskable icon fills its square,
// and keeps the mark inside the circle a launcher may crop it to.
var icons = []struct {
	path string
	size int
}{
	{"/icons/icon-192.png", 192},
	{"/icons/icon-512.png", 512},
	{"/icons/maskable-192.png", 192},
	{"/icons/maskable-512.png", 512},
}

// iconPNG is the embedded PNG served at urlPath, one of icons.
func iconPNG(urlPath string) []byte {
	b, err := iconFiles.ReadFile("pwa/icons/" + path.Base(urlPath))
	if err != nil {
		panic(err) // every listed icon is embedded; TestIconFiles checks it
	}
	return b
}

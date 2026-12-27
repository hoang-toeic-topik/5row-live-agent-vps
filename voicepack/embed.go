// Package voicepack embeds the pre-generated ElevenLabs voice pack
// (pack/manifest.json + pack/{nam,nu}/*.mp3, made by tools/gen_voicepack.py)
// so the agent speaks it with no extra files. A pack in
// <audioDir>/voicepack/ overrides the embedded one.
package voicepack

import (
	"embed"
	"io/fs"
)

//go:embed pack
var files embed.FS

// FS is the pack root (manifest.json, nam/, nu/).
func FS() fs.FS {
	sub, err := fs.Sub(files, "pack")
	if err != nil {
		panic(err)
	}
	return sub
}

// Package persona holds what the whole repository ships with every
// build: its release notes.
package persona

import _ "embed"

// ReleaseNotes is RELEASES.md as it was when this program was built,
// so the app shows the notes of the version that's running.
//
//go:embed RELEASES.md
var ReleaseNotes string

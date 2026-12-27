//go:build !windows

package secret

// TODO: use the Secret Service (libsecret) / macOS Keychain. Until then the
// secret is a plain 0600 file in the user config dir; this platform is for
// development only (production runs on Windows with DPAPI).
const (
	fileSuffix  = ".secret"
	backendName = "file (0600, not encrypted)"
)

func protect(b []byte) ([]byte, error)   { return b, nil }
func unprotect(b []byte) ([]byte, error) { return b, nil }

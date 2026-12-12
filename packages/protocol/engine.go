package protocol

// CanonicalEngine accepts the identifier used by earlier desktop releases.
func CanonicalEngine(name string) string {
	if name == "builtin_pi" {
		return "pi"
	}
	return name
}

// Package hooks gives the other packages of this module access to internals of package
// schwifty that are not part of its public API. Package schwifty sets the hooks when it
// is initialized, so a caller must import it, directly or not, before using them.
package hooks

// HasNationalChecksum reports whether a national checksum algorithm is known for the
// country and checksum method, e.g. ("DE", "13") or ("FR", "default").
var HasNationalChecksum func(countryCode, method string) bool

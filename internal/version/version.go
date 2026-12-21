package version

import (
	"os"
	"regexp"
	"strings"
)

var versionPattern = regexp.MustCompile(`^\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$`)

// Version is the application version, injected at build time or loaded from VERSION.
var Version = "dev"

// Load resolves the runtime version from APP_VERSION or the VERSION file.
func Load(versionFile string) (string, error) {
	v := strings.TrimSpace(os.Getenv("APP_VERSION"))
	if v == "" {
		if data, err := os.ReadFile(versionFile); err == nil {
			v = strings.TrimSpace(string(data))
		}
	}
	if v == "" {
		v = "0.0.0"
	}
	if !versionPattern.MatchString(v) {
		return "", &InvalidVersionError{Value: v}
	}
	Version = v
	return v, nil
}

type InvalidVersionError struct{ Value string }

func (e *InvalidVersionError) Error() string { return "invalid application version: " + e.Value }

package service

import (
	"net/url"
	"regexp"
)

func regexpMustCompile(pattern string) *regexp.Regexp { return regexp.MustCompile(pattern) }

func isHTTPURL(value string) bool {
	u, err := url.Parse(value)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.Hostname() != ""
}

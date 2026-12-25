package routing

import (
	"fmt"
	"regexp"
	"strings"

	"local-doh/internal/config"
)

type route struct {
	name string
	re   *regexp.Regexp
}

type Router struct {
	routes []route
}

func NewRouter(defaultGroup string, routes []config.RouteConfig) (*Router, error) {
	var rs []route
	for _, rc := range routes {
		for _, p := range rc.Patterns {
			re, err := regexp.Compile("(?i)" + p)
			if err != nil {
				return nil, fmt.Errorf("route %q pattern %q: %w", rc.Name, p, err)
			}
			rs = append(rs, route{name: rc.Name, re: re})
		}
	}
	return &Router{routes: rs}, nil
}

// Match returns the group of the first matching route.
// name is normalized internally (trailing dot stripped, lowercased),
// so callers may pass a raw qname.
func (r *Router) Match(name string) (group string, ok bool) {
	name = NormalizeDomain(name)
	for _, rt := range r.routes {
		if rt.re.MatchString(name) {
			return rt.name, true
		}
	}
	return "", false
}

func NormalizeDomain(qname string) string {
	return strings.ToLower(strings.TrimSuffix(qname, "."))
}

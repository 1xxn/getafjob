package sources

import (
	"bufio"
	"bytes"
	"strings"
)

// robots.txt (RFC 9309) for company websites (#680): pages are read only where the site allows it. The groups
// naming robotsAgent win over "*"; the longest matching rule decides, Allow on a tie. "*" and a final "$" work as
// in the RFC.

const (
	robotsAgent    = "getafjob"
	maxRobotsRules = 1000
	maxRobotsLine  = 2000
)

// robotsRules are the rules for robotsAgent; none allows everything.
type robotsRules []robotsRule

type robotsRule struct {
	allow bool
	path  string
}

// parseRobots reads the rules of the groups for robotsAgent, or of the "*" groups if none names it.
func parseRobots(b []byte) robotsRules {
	var own, star robotsRules
	ownFound := false
	var agents []string
	inRules := false // a rule ended the agent lines of the current group
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 0, 512), maxRobotsLine)
	for sc.Scan() {
		line, _, _ := strings.Cut(sc.Text(), "#")
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key, val = strings.ToLower(strings.TrimSpace(key)), strings.TrimSpace(val)
		switch key {
		case "user-agent":
			if inRules {
				agents, inRules = nil, false
			}
			a := strings.ToLower(val)
			if a == robotsAgent || strings.HasPrefix(a, robotsAgent+"/") {
				a, ownFound = robotsAgent, true // a group for us without rules allows everything
			}
			agents = append(agents, a)
		case "allow", "disallow":
			inRules = true
			if val == "" || len(own)+len(star) >= maxRobotsRules {
				continue // an empty Disallow allows everything
			}
			r := robotsRule{allow: key == "allow", path: val}
			for _, a := range agents {
				switch a {
				case robotsAgent:
					own = append(own, r)
				case "*":
					star = append(star, r)
				}
			}
		}
	}
	if sc.Err() != nil {
		return robotsRules{{path: "/"}} // not read to the end: nothing allowed
	}
	if ownFound {
		return own
	}
	return star
}

// allowed reports whether path (with its query) may be read.
func (rs robotsRules) allowed(path string) bool {
	if path == "" {
		path = "/"
	}
	best, allow := -1, true
	for _, r := range rs {
		if !robotsMatch(r.path, path) {
			continue
		}
		if n := len(r.path); n > best || (n == best && r.allow) {
			best, allow = n, r.allow
		}
	}
	return allow
}

// robotsMatch reports whether path starts with pattern, where "*" stands for any text and a final "$" for the end.
func robotsMatch(pattern, path string) bool {
	end := strings.HasSuffix(pattern, "$")
	pattern = strings.TrimSuffix(pattern, "$")
	parts := strings.Split(pattern, "*")
	if !strings.HasPrefix(path, parts[0]) {
		return false
	}
	rest := path[len(parts[0]):]
	for i, p := range parts[1:] {
		last := i == len(parts)-2
		if last && end {
			return strings.HasSuffix(rest, p)
		}
		j := strings.Index(rest, p)
		if j < 0 {
			return false
		}
		rest = rest[j+len(p):]
	}
	return !end || rest == ""
}

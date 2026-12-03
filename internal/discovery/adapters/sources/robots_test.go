package sources

import "testing"

func TestRobots(t *testing.T) {
	for _, c := range []struct {
		name, robots string
		allowed      map[string]bool
	}{
		{"empty", "", map[string]bool{"/": true, "/karriere": true}},
		{"longest rule wins", "User-agent: *\nDisallow: /private\nAllow: /private/public\n",
			map[string]bool{"/private/x": false, "/private/public/x": true, "/p": true, "/": true}},
		{"wildcards", "User-agent: *\nDisallow: /*.pdf$\nDisallow: /*?session=\n",
			map[string]bool{"/a/b.pdf": false, "/a/b.pdf?x=1": true, "/jobs?session=1": false, "/jobs": true}},
		{"end anchor", "User-agent: *\nDisallow: /x$\n", map[string]bool{"/x": false, "/x/y": true}},
		{"our group wins", "User-agent: *\nDisallow: /\n\nUser-agent: GetAFJob/1.0\nDisallow: /intern # ours\n",
			map[string]bool{"/": true, "/intern/a": false}},
		{"our group without rules", "User-agent: *\nDisallow: /\n\nUser-agent: getafjob\n", map[string]bool{"/": true}},
		{"shared group", "User-agent: other\nUser-agent: *\nDisallow: /x\n\nUser-agent: other\nDisallow: /y\n",
			map[string]bool{"/x": false, "/y": true}},
		{"tie allows", "User-agent: *\nDisallow: /a\nAllow: /a\n", map[string]bool{"/a": true}},
		{"empty disallow", "User-agent: *\nDisallow:\n", map[string]bool{"/": true}},
	} {
		rules := parseRobots([]byte(c.robots))
		for p, want := range c.allowed {
			if got := rules.allowed(p); got != want {
				t.Errorf("%s: allowed(%q) = %v, want %v", c.name, p, got, want)
			}
		}
	}
}

func TestRobotsLineTooLong(t *testing.T) {
	long := make([]byte, maxRobotsLine+10)
	for i := range long {
		long[i] = 'a'
	}
	if parseRobots(append([]byte("User-agent: *\nDisallow: /x\n"), long...)).allowed("/") {
		t.Error("a robots.txt not read to the end allows reading")
	}
}

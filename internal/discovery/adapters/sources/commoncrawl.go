package sources

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/1xxn/getafjob/internal/platform/netguard"
)

// Common Crawl (ADR 0038, #677): the tenants of job systems come from the URL index of the newest monthly crawl,
// read from data.commoncrawl.org with range requests. cluster.idx names the first key of every block of the index in
// key order, so a binary search finds the blocks of a system and only those are loaded (a few hundred KB each).

const (
	ccSource    = "commoncrawl"
	ccInfo      = "https://index.commoncrawl.org/collinfo.json"
	ccData      = "https://data.commoncrawl.org/cc-index/collections/"
	ccProbe     = 16 << 10  // bytes read per binary search step
	ccWindow    = 256 << 10 // bytes of cluster.idx read per step of the scan
	ccMaxScan   = 64        // windows scanned per prefix
	ccMaxBlocks = 64        // index blocks read per prefix
	ccMaxBlock  = 4 << 20   // bytes of one compressed block
	ccMaxPlain  = 64 << 20  // bytes of one block once unpacked
)

var (
	ccCrawl = regexp.MustCompile(`^CC-MAIN-\d{4}-\d{2}$`)
	ccFile  = regexp.MustCompile(`^cdx-\d{5}\.gz$`)
)

// TenantSystem is a job system in the URL index. Prefix starts its keys (SURT: host labels reversed and joined by
// commas, then ")/" and the path), so "de,personio,jobs," covers *.jobs.personio.de. Supported systems have an
// adapter.
type TenantSystem struct {
	Name      string
	Prefix    string
	Supported bool
}

// TenantSystems are the systems enumerated: those with an adapter add boards to the registry, the others are only
// counted, to order the adapter work (#678).
var TenantSystems = []TenantSystem{
	{"personio", "de,personio,jobs,", true}, {"personio", "com,personio,jobs,", true},
	{"recruitee", "com,recruitee,", true}, {"softgarden", "io,softgarden,", true},
	{"greenhouse", "io,greenhouse,boards)/", true}, {"greenhouse", "io,greenhouse,job-boards)/", true},
	{"greenhouse", "io,greenhouse,eu,job-boards)/", true}, {"greenhouse", "io,greenhouse,eu,boards)/", true},
	{"lever", "co,lever,jobs)/", true}, {"lever", "co,lever,eu,jobs)/", true},
	{"ashby", "com,ashbyhq,jobs)/", true}, {"workable", "com,workable,apply)/", true},
	{"smartrecruiters", "com,smartrecruiters,jobs)/", true}, {"smartrecruiters", "com,smartrecruiters,careers)/", true},
	{"join", "com,join)/companies/", true},
	{"workday", "com,myworkdayjobs,", true}, {"workday", "com,myworkdaysite,", true},
	{"teamtailor", "com,teamtailor,", true}, {"bamboohr", "com,bamboohr,", false}, {"icims", "com,icims,", false},
	{"taleo", "net,taleo,", false}, {"avature", "net,avature,", false}, {"jobvite", "com,jobvite,jobs)/", false},
	{"rippling", "com,rippling,ats)/", false}, {"gem", "com,gem,jobs)/", false},
	{"rexx", "com,rexx-systems,", true}, {"umantis", "com,umantis,", true}, {"breezy", "hr,breezy,", false},
	{"jazzhr", "com,applytojob,", false}, {"zohorecruit", "com,zohorecruit,", false}, {"pinpoint", "com,pinpointhq,", false},
	{"homerun", "co,homerun,", false}, {"factorial", "com,factorialhr,", false}, {"dvinci", "com,dvinci-hr,", true},
	{"concludis", "de,concludis,", true}, {"coveto", "de,coveto,", true}, {"heyrecruit", "de,heyrecruit,", true},
	{"jobbase", "io,jobbase,", false}, {"onlyfy", "jobs,onlyfy,", true},
}

// Tenants is what one crawl's index lists.
type Tenants struct {
	Crawl  string         // "CC-MAIN-2026-47"
	Boards []Board        // of the supported systems
	Counts map[string]int // tenants per system
}

// CommonCrawl reads the Common Crawl URL index.
type CommonCrawl struct {
	c          *Client
	info, data string
}

// NewCommonCrawl reads the public index.
func NewCommonCrawl(c *Client) *CommonCrawl { return &CommonCrawl{c: c, info: ccInfo, data: ccData} }

// WithBase points the reader at other hosts (tests).
func (cc *CommonCrawl) WithBase(info, data string) *CommonCrawl {
	cc.info, cc.data = info, data
	return cc
}

// Latest names the newest crawl.
func (cc *CommonCrawl) Latest(ctx context.Context) (string, error) {
	var crawls []struct {
		ID string `json:"id"`
	}
	if err := cc.c.GetJSON(ctx, ccSource, cc.info, nil, nil, &crawls); err != nil {
		return "", err
	}
	if len(crawls) == 0 || !ccCrawl.MatchString(crawls[0].ID) {
		return "", fmt.Errorf("%s: no crawl in the list", ccSource)
	}
	return crawls[0].ID, nil
}

// Tenants lists the tenants of systems in the index of crawl.
func (cc *CommonCrawl) Tenants(ctx context.Context, crawl string, systems []TenantSystem) (Tenants, error) {
	if !ccCrawl.MatchString(crawl) {
		return Tenants{}, fmt.Errorf("%s: bad crawl %q", ccSource, crawl)
	}
	out := Tenants{Crawl: crawl, Counts: map[string]int{}}
	idx := cc.data + crawl + "/indexes/"
	seen := map[string]bool{}
	for _, sys := range systems {
		blocks, err := cc.blocks(ctx, idx+"cluster.idx", sys.Prefix)
		if err != nil {
			return Tenants{}, err
		}
		for _, b := range blocks {
			plain, err := cc.block(ctx, idx, b)
			if err != nil {
				return Tenants{}, err
			}
			cc.tenants(plain, sys, seen, &out)
		}
	}
	return out, nil
}

// tenants adds the tenants of sys among the lines of one index block ("key timestamp {json}").
func (cc *CommonCrawl) tenants(plain []byte, sys TenantSystem, seen map[string]bool, out *Tenants) {
	sc := bufio.NewScanner(bytes.NewReader(plain))
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		key, rest, _ := strings.Cut(sc.Text(), " ")
		if !strings.HasPrefix(key, sys.Prefix) {
			continue
		}
		_, js, _ := strings.Cut(rest, " ")
		var rec struct {
			URL    string `json:"url"`
			Status string `json:"status"`
		}
		if json.Unmarshal([]byte(js), &rec) != nil || (!strings.HasPrefix(rec.Status, "2") && !strings.HasPrefix(rec.Status, "3")) {
			continue // gone pages name no tenant worth a check
		}
		tenant := sys.Name + ":" + strings.ToLower(tenantOf(key, sys.Prefix))
		if sys.Supported {
			b, ok := BoardFromURL(rec.URL)
			if !ok || b.ATS != sys.Name {
				continue
			}
			tenant = b.ATS + ":" + strings.ToLower(b.Slug)
			if !seen[tenant] {
				out.Boards = append(out.Boards, b)
			}
		}
		if !seen[tenant] {
			seen[tenant] = true
			out.Counts[sys.Name]++
		}
	}
}

// tenantOf is the part of key after prefix up to the end of the host or the first path segment.
func tenantOf(key, prefix string) string {
	rest := key[len(prefix):]
	if i := strings.IndexAny(rest, ")/?"); i >= 0 {
		rest = rest[:i]
	}
	return rest
}

// ccBlock is one line of cluster.idx: the first key of a block and where the block lies.
type ccBlock struct {
	key            string
	file           string
	offset, length int64
}

func parseCluster(line string) (ccBlock, bool) {
	key, rest, ok := strings.Cut(line, " ")
	f := strings.Split(rest, "\t")
	if !ok || len(f) < 4 || !ccFile.MatchString(f[1]) {
		return ccBlock{}, false
	}
	off, err1 := strconv.ParseInt(f[2], 10, 64)
	n, err2 := strconv.ParseInt(f[3], 10, 64)
	if err1 != nil || err2 != nil || off < 0 || n <= 0 || n > ccMaxBlock {
		return ccBlock{}, false
	}
	return ccBlock{key: key, file: f[1], offset: off, length: n}, true
}

// blocks finds the blocks that may hold keys starting with prefix: the last block starting before prefix and every
// block starting with it.
func (cc *CommonCrawl) blocks(ctx context.Context, idx, prefix string) ([]ccBlock, error) {
	_, size, err := cc.c.GetRange(ctx, ccSource, idx, 0, 0)
	if err != nil {
		return nil, err
	}
	// lo stays the start of a line whose key is before prefix (or 0); hi only narrows the search.
	lo, hi := int64(0), size
	for hi-lo > ccWindow/2 {
		mid := lo + (hi-lo)/2
		b, _, err := cc.c.GetRange(ctx, ccSource, idx, mid, min(mid+ccProbe, size)-1)
		if err != nil {
			return nil, err
		}
		i := bytes.IndexByte(b, '\n')
		j := -1
		if i >= 0 {
			j = bytes.IndexByte(b[i+1:], '\n')
		}
		if j < 0 {
			hi = mid
			continue
		}
		blk, ok := parseCluster(string(b[i+1 : i+1+j]))
		switch {
		case !ok:
			return nil, fmt.Errorf("%s: bad index line at %d", ccSource, mid)
		case blk.key < prefix:
			lo = mid + int64(i) + 1
		default:
			hi = mid
		}
	}
	return cc.scan(ctx, idx, prefix, lo, size)
}

// scan reads cluster.idx from the line start off until the keys pass prefix.
func (cc *CommonCrawl) scan(ctx context.Context, idx, prefix string, off, size int64) ([]ccBlock, error) {
	var out []ccBlock
	var prev *ccBlock
	for range ccMaxScan {
		if off >= size {
			break
		}
		end := min(off+ccWindow, size)
		b, _, err := cc.c.GetRange(ctx, ccSource, idx, off, end-1)
		if err != nil {
			return nil, err
		}
		if end < size {
			last := bytes.LastIndexByte(b, '\n')
			if last < 0 {
				return nil, fmt.Errorf("%s: index line too long at %d", ccSource, off)
			}
			b = b[:last+1]
		}
		off += int64(len(b))
		for line := range strings.Lines(string(b)) {
			blk, ok := parseCluster(strings.TrimRight(line, "\n"))
			switch {
			case !ok:
				return nil, fmt.Errorf("%s: bad index line near %d", ccSource, off)
			case blk.key < prefix:
				prev = &blk
				continue
			}
			if prev != nil {
				out, prev = append(out, *prev), nil
			}
			if !strings.HasPrefix(blk.key, prefix) || len(out) >= ccMaxBlocks {
				return out, nil
			}
			out = append(out, blk)
		}
	}
	if prev != nil {
		out = append(out, *prev)
	}
	return out, nil
}

// block loads and unpacks one block of the index.
func (cc *CommonCrawl) block(ctx context.Context, idx string, b ccBlock) ([]byte, error) {
	raw, _, err := cc.c.GetRange(ctx, ccSource, idx+b.file, b.offset, b.offset+b.length-1)
	if err != nil {
		return nil, err
	}
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("%s: block %s@%d: %w", ccSource, b.file, b.offset, err)
	}
	defer func() { _ = zr.Close() }()
	plain, err := netguard.ReadLimited(zr, ccMaxPlain)
	if err != nil {
		return nil, fmt.Errorf("%s: block %s@%d: %w", ccSource, b.file, b.offset, err)
	}
	return plain, nil
}

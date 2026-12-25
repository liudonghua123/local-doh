//go:build ignore

// One-off generator: converts docs/domains.txt into a condensed regex
// pattern list. Run from the repo root:
//
//	go run scripts/gen_patterns.go > /tmp/patterns.txt
package main

import (
	"bufio"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
)

// foldDomains: any entry equal to a key or ending in "."+key is covered by
// the single folded regex; the individual entry is dropped.
var foldDomains = map[string]string{
	"wikipedia.org":      `(^|\.)wikipedia\.org$`,
	"wikimedia.org":      `(^|\.)wikimedia\.org$`,
	"wiktionary.org":     `(^|\.)wiktionary\.org$`,
	"wikibooks.org":      `(^|\.)wikibooks\.org$`,
	"wikiquote.org":      `(^|\.)wikiquote\.org$`,
	"wikisource.org":     `(^|\.)wikisource\.org$`,
	"wikiversity.org":    `(^|\.)wikiversity\.org$`,
	"wikivoyage.org":     `(^|\.)wikivoyage\.org$`,
	"wikidata.org":       `(^|\.)wikidata\.org$`,
	"wikifunctions.org":  `(^|\.)wikifunctions\.org$`,
	"mediawiki.org":      `(^|\.)mediawiki\.org$`,
	"wmflabs.org":        `(^|\.)wmflabs\.org$`,
	"wmfusercontent.org": `(^|\.)wmfusercontent\.org$`,
}

func main() {
	f, err := os.Open("docs/domains.txt")
	if err != nil {
		panic(err)
	}
	defer f.Close()

	seen := map[string]bool{}
	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		line = strings.TrimPrefix(line, "DNS Name: ")
		if line == "" || !strings.Contains(line, ".") {
			continue
		}
		line = strings.ToLower(strings.TrimSuffix(line, "."))

		// fold domains: any entry whose suffix is a fold key is covered
		folded := false
		for suffix := range foldDomains {
			if line == suffix || strings.HasSuffix(line, "."+suffix) {
				folded = true
				break
			}
		}
		if folded {
			continue
		}

		// accounts.google.com.<cc> family
		if strings.HasPrefix(line, "accounts.google.com.") {
			if !seen["acctcc"] {
				seen["acctcc"] = true
				out = append(out, `^accounts\.google\.com\.[a-z]{2,}(\.[a-z]{2})?$`)
			}
			continue
		}

		var pat string
		if strings.HasPrefix(line, "*.") {
			base := strings.TrimPrefix(line, "*.")
			pat = `(^|\.)` + regexp.QuoteMeta(base) + `$`
		} else {
			pat = `^` + regexp.QuoteMeta(line) + `$`
		}
		if !seen[pat] {
			seen[pat] = true
			out = append(out, pat)
		}
	}
	if err := sc.Err(); err != nil {
		panic(err)
	}

	// emit the folded wiki-family patterns too (they are not otherwise added)
	for _, pat := range foldDomains {
		if !seen[pat] {
			seen[pat] = true
			out = append(out, pat)
		}
	}

	sort.Strings(out)
	for _, p := range out {
		fmt.Printf("\t%q,\n", p)
	}
}

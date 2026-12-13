package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/net/html"
)

var recommendationStart = regexp.MustCompile(`(?i)^(?:recommen?d(?: me)?|suggest(?: me)?|give me|what (?:are|is) (?:some of )?(?:the )?|which (?:are|is) (?:some of )?(?:the )?)\b\s*`)
var recommendationLead = regexp.MustCompile(`(?i)^(?:(?:the|some|a few) )?(?:top|best|good)\b(?: +([0-9]+|one|two|three|four|five))? *`)
var recommendationNumber = regexp.MustCompile(`(?i)^(?:top )?([0-9]+|one|two|three|four|five) (.+)$`)
var recommendationQualifier = regexp.MustCompile(`(?i)\s+(?:for|under|below|less than|to buy|to try|to read|to visit|to play|to watch)\b`)
var listNumber = regexp.MustCompile(`^\s*[0-9]{1,2}[.)-]\s*`)
var listCounter = regexp.MustCompile(`(?i)^\d+\s+(?:of|/|out of)\s+\d+`)
var budgetLimit = regexp.MustCompile(`(?i)\b(?:under|below|less than|up to)\s+(.+)$`)
var everydayUse = regexp.MustCompile(`(?i)\s+for (?:daily|everyday|regular) (?:use|wear)$`)
var compactUse = regexp.MustCompile(`(?i)^(.+?) for ((?:low|high|small|large|outdoor|indoor) [a-z-]+)$`)

type recommendationQuery struct {
	topic string
	core  string
	count int
}

func parseRecommendation(input string) (recommendationQuery, bool) {
	input = strings.Trim(strings.TrimSpace(input), "?!.,")
	lead := recommendationStart.FindString(input)
	direct := strings.HasPrefix(strings.ToLower(lead), "recomme") || strings.HasPrefix(strings.ToLower(lead), "suggest")
	input = strings.TrimSpace(strings.TrimPrefix(input, lead))
	count := 3
	if m := recommendationLead.FindStringSubmatch(input); m != nil {
		direct = true
		input = strings.TrimSpace(input[len(m[0]):])
		if m[1] != "" {
			count, _ = clockNumber(strings.ToLower(m[1]))
		}
	} else if m := recommendationNumber.FindStringSubmatch(input); m != nil && direct {
		count, _ = clockNumber(strings.ToLower(m[1]))
		input = m[2]
	}
	if !direct || input == "" || len(input) > 150 {
		return recommendationQuery{}, false
	}
	core := strings.TrimSpace(recommendationQualifier.Split(input, 2)[0])
	if core == "" {
		return recommendationQuery{}, false
	}
	return recommendationQuery{input, core, max(1, min(count, 8))}, true
}

type editorialHit struct{ title, address string }

func editorialURL(value string) *url.URL {
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" ||
		!strings.Contains(u.Hostname(), ".") || strings.ContainsAny(u.Hostname(), ":%") || net.ParseIP(u.Hostname()) != nil {
		return nil
	}
	u.Fragment = ""
	return u
}

func parseEditorialSearch(raw []byte, brave bool) []editorialHit {
	root, err := html.Parse(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var results []editorialHit
	walk(root, func(n *html.Node) bool {
		if len(results) >= 8 {
			return false
		}
		if brave && attr(n, "data-type") != "web" || !brave && !hasClass(n, "result__a") {
			return true
		}
		link := n
		title := nodeText(n)
		if brave {
			link = firstNode(n, func(el *html.Node) bool { return isTag(el, "a") && attr(el, "href") != "" })
			if header := firstNode(n, func(el *html.Node) bool { return hasClass(el, "search-snippet-title") }); header != nil {
				title = nodeText(header)
			}
		}
		if link == nil || title == "" {
			return false
		}
		address := attr(link, "href")
		if strings.HasPrefix(address, "//duckduckgo.com/l/") || strings.HasPrefix(address, "https://duckduckgo.com/l/") {
			if redirect, e := url.Parse(address); e == nil {
				address = redirect.Query().Get("uddg")
			}
		}
		u := editorialURL(address)
		if u == nil || seen[u.Hostname()] || strings.Contains(u.Hostname(), "reddit.com") || strings.Contains(u.Hostname(), "youtube.com") {
			return false
		}
		seen[u.Hostname()] = true
		results = append(results, editorialHit{title, u.String()})
		return false
	})
	return results
}

func editorialSearch(ctx context.Context, query string, brave bool) []editorialHit {
	endpoint := "https://html.duckduckgo.com/html/?q="
	if brave {
		endpoint = "https://search.brave.com/search?q="
	}
	raw, err := webGet(ctx, endpoint+url.QueryEscape(query), 720<<10)
	if err != nil {
		return nil
	}
	return parseEditorialSearch(raw, brave)
}

func openIndexSearch(ctx context.Context, topic string) []editorialHit {
	query := "best " + topic
	if everydayUse.MatchString(topic) {
		query = "best everyday " + everydayUse.ReplaceAllString(topic, "")
	} else if m := compactUse.FindStringSubmatch(topic); m != nil {
		query = "best " + m[2] + " " + m[1]
	}
	return searchOpenIndex(ctx, query)
}

func searchOpenIndex(ctx context.Context, query string) []editorialHit {
	data, err := webGet(ctx, "https://api.mwmbl.org/api/v2/search/?q="+url.QueryEscape(query), 96<<10)
	var response struct {
		Results []struct {
			URL   string `json:"url"`
			Title string `json:"title"`
		} `json:"results"`
	}
	if err != nil || json.Unmarshal(data, &response) != nil {
		return nil
	}
	var hits []editorialHit
	for _, item := range response.Results {
		if u := editorialURL(item.URL); u != nil && item.Title != "" {
			hits = append(hits, editorialHit{item.Title, u.String()})
		}
		if len(hits) >= 8 {
			break
		}
	}
	return hits
}

var publisherDNS = &http.Client{Timeout: 1700 * time.Millisecond}

func publisherAddresses(ctx context.Context, host string) ([]netip.Addr, error) {
	if os.Getenv("TV_APP") != "1" {
		return net.DefaultResolver.LookupNetIP(ctx, "ip4", host)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://1.1.1.1/dns-query?name="+url.QueryEscape(host)+"&type=A", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/dns-json")
	res, err := publisherDNS.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var records struct {
		Answer []struct {
			Type int
			Data string
		}
	}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 16<<10)).Decode(&records) != nil {
		return nil, errors.New("publisher DNS unavailable")
	}
	var ips []netip.Addr
	for _, record := range records.Answer {
		if ip, err := netip.ParseAddr(record.Data); record.Type == 1 && err == nil && ip.Is4() {
			ips = append(ips, ip)
		}
	}
	return ips, nil
}

var carrierNAT = netip.MustParsePrefix("100.64.0.0/10")

var editorialHTTP = &http.Client{
	Timeout: 4500 * time.Millisecond,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if editorialURL(req.URL.String()) == nil || len(via) > 2 {
			return http.ErrUseLastResponse
		}
		return nil
	},
	Transport: &http.Transport{
		ForceAttemptHTTP2: true, MaxIdleConns: 6, IdleConnTimeout: 30 * time.Second,
		DialContext: func(ctx context.Context, _, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil || port != "443" || !strings.Contains(host, ".") {
				return nil, errors.New("invalid publisher address")
			}
			ips, err := publisherAddresses(ctx, host)
			if err != nil {
				return nil, err
			}
			dial := net.Dialer{Timeout: 1800 * time.Millisecond}
			for _, ip := range ips {
				if ip.IsGlobalUnicast() && !ip.IsPrivate() && !carrierNAT.Contains(ip) {
					if conn, err := dial.DialContext(ctx, "tcp4", net.JoinHostPort(ip.String(), port)); err == nil {
						return conn, nil
					}
				}
			}
			return nil, errors.New("publisher unavailable")
		},
	},
}

func editorialTermMatch(title string, q recommendationQuery) bool {
	words := evidenceTermSet(title)
	matched := 0
	terms := evidenceTerms(q.core)
	for _, term := range terms {
		if words[term] || words[stemQuestionWord(term)] || words[term+"s"] {
			matched++
		}
	}
	// Require the item category, including singular/plural forms.
	if len(terms) == 0 || matched < max(1, (len(terms)+1)/2) {
		return false
	}
	if budget := budgetLimit.FindStringSubmatch(q.topic); budget != nil {
		for _, word := range factWords(budget[1]) {
			if _, err := strconv.Atoi(word); err == nil && !words[word] {
				return false
			}
		}
	}
	return true
}

var genericHeading = regexp.MustCompile(`(?i)^(?:how (?:we|to)\b|what (?:to|is|are)\b|why (?:trust|we)\b|our (?:picks|method|process)\b|the best\b|best (?:overall|budget|value|for)\b|related\b|features\b|specifications\b|pros\b|cons\b|reviews?\b|frequently asked\b|shop\b|buy\b|see\b|more\b|about\b|table of contents\b|tips\b|editor|advertise|newsletter|conclusion|final thoughts)`)

func pickName(raw string) string {
	value := strings.TrimSpace(listNumber.ReplaceAllString(raw, ""))
	if left, right, ok := strings.Cut(value, ": "); ok && (strings.HasPrefix(strings.ToLower(left), "best ") || strings.EqualFold(left, "our pick")) {
		value = right
	}
	if len([]rune(value)) < 3 || len([]rune(value)) > 86 || len(strings.Fields(value)) > 12 ||
		strings.ContainsAny(value, "?!") || genericHeading.MatchString(value) || listCounter.MatchString(value) {
		return ""
	}
	return strings.Trim(value, ". ")
}

func structuredList(data any, lists *[][]string) {
	switch node := data.(type) {
	case []any:
		for _, child := range node {
			structuredList(child, lists)
		}
	case map[string]any:
		if node["@type"] == "ItemList" {
			var names []string
			if elements, ok := node["itemListElement"].([]any); ok {
				for _, element := range elements {
					entry, _ := element.(map[string]any)
					if item, ok := entry["item"].(map[string]any); ok {
						entry = item
					}
					kind, _ := entry["@type"].(string)
					switch kind {
					case "Product", "Book", "Movie", "Game", "Restaurant", "Recipe", "TouristAttraction", "Course":
					default:
						continue
					}
					if name, ok := entry["name"].(string); ok {
						names = append(names, name)
					}
				}
			}
			if len(names) > 0 {
				*lists = append(*lists, names)
			}
		}
		if graph, ok := node["@graph"]; ok {
			structuredList(graph, lists)
		}
	}
}

func collectPicks(root *html.Node, hit editorialHit, q recommendationQuery) []string {
	var lists [][]string
	walk(root, func(n *html.Node) bool {
		if isTag(n, "script") && attr(n, "type") == "application/ld+json" && n.FirstChild != nil {
			var value any
			if json.Unmarshal([]byte(n.FirstChild.Data), &value) == nil {
				structuredList(value, &lists)
			}
			return false
		}
		return true
	})
	body := firstNode(root, func(n *html.Node) bool { return isTag(n, "article") })
	if body == nil {
		body = firstNode(root, func(n *html.Node) bool { return isTag(n, "main") })
	}
	if body != nil {
		headings := map[string][]string{}
		var marked, numbered []string
		walk(body, func(n *html.Node) bool {
			if isTag(n, "aside") || isTag(n, "nav") || isTag(n, "footer") || isTag(n, "script") {
				return false
			}
			if isTag(n, "h2") || isTag(n, "h3") || isTag(n, "h4") {
				label := nodeText(n)
				slot := attr(n, "data-slot") + " " + attr(n, "itemprop")
				if strings.Contains(slot, "product-title") || strings.TrimSpace(slot) == "name" || hasClass(n, "product__title") {
					marked = append(marked, label)
				}
				slug := strings.Join(factWords(label), "-")
				id := strings.ToLower(attr(n, "id"))
				if slug != "" && (id == slug || strings.HasPrefix(id, slug+"-")) {
					headings[n.Data] = append(headings[n.Data], label)
				}
				if listNumber.MatchString(label) {
					numbered = append(numbered, label)
				}
				return false
			}
			return true
		})
		lists = append([][]string{marked, numbered, headings["h2"], headings["h3"], headings["h4"]}, lists...)
	}
	for _, list := range lists {
		picks := []string{}
		seen := map[string]bool{}
		for _, name := range list {
			name = pickName(name)
			key := strings.Join(factWords(name), " ")
			if key == "" || seen[key] || equalTitle(name, hit.title) {
				continue
			}
			seen[key] = true
			picks = append(picks, name)
			if len(picks) == q.count {
				return picks
			}
		}
	}
	return nil
}

func readEditorial(ctx context.Context, hit editorialHit, q recommendationQuery) []string {
	root := readPublisherPage(ctx, hit)
	if root == nil {
		return nil
	}
	return collectPicks(root, hit, q)
}

func readPublisherPage(ctx context.Context, hit editorialHit) *html.Node {
	select {
	case editorialSlots <- struct{}{}:
		defer func() { <-editorialSlots }()
	case <-ctx.Done():
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, hit.address, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Accept", "text/html")
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; Jarvis editorial reader)")
	res, err := editorialHTTP.Do(req)
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(res.Header.Get("Content-Type"), "text/html") {
		return nil
	}
	root, err := html.Parse(io.LimitReader(res.Body, 1700<<10))
	if err != nil {
		return nil
	}
	return root
}

var editorialSlots = make(chan struct{}, 3)

func recommend(ctx context.Context, q recommendationQuery) string {
	ctx, cancel := context.WithTimeout(ctx, 8500*time.Millisecond)
	defer cancel()
	type reading struct {
		hit   editorialHit
		items []string
	}
	sources := make(chan []editorialHit, 3)
	go func() { sources <- editorialSearch(ctx, "best "+q.topic+" recommendations", false) }()
	go func() { sources <- editorialSearch(ctx, "best "+q.topic+" recommendations", true) }()
	go func() {
		timer := time.NewTimer(750 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-timer.C:
			sources <- openIndexSearch(ctx, q.topic)
		case <-ctx.Done():
			sources <- nil
		}
	}()
	results := make(chan reading, 9)
	active, scans := 0, 0
	tried := map[string]bool{}
	for scans < 3 || active > 0 {
		select {
		case hits := <-sources:
			scans++
			added := 0
			for _, hit := range hits {
				if !editorialTermMatch(hit.title, q) || tried[hit.address] || added == 3 {
					continue
				}
				tried[hit.address] = true
				added++
				active++
				go func() { results <- reading{hit, readEditorial(ctx, hit, q)} }()
			}
		case result := <-results:
			active--
			if len(result.items) != 0 {
				var parts []string
				for i, item := range result.items {
					parts = append(parts, strconv.Itoa(i+1)+". "+item+".")
				}
				host, _ := url.Parse(result.hit.address)
				return fmt.Sprintf("Here are %d picks from %s. %s (Source, %s)", len(parts),
					publisherName(host.Hostname()), strings.Join(parts, " "), result.hit.address)
			}
		case <-ctx.Done():
			return "I couldn't verify a good list for that. Try giving a use case or budget."
		}
	}
	return "I couldn't verify a good list for that. Try giving a use case or budget."
}

func publisherName(host string) string {
	s := strings.TrimPrefix(host, "www.")
	s = strings.TrimSuffix(s, ".com")
	if len(s) > 0 {
		runes := []rune(s)
		runes[0] = unicode.ToUpper(runes[0])
		return string(runes)
	}
	return "a published guide"
}

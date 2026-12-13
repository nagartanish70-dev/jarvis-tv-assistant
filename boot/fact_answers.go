package main

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
)

type factQuery struct {
	Topic string
	Kind  string
	Role  string
}

var (
	birth     = regexp.MustCompile(`(?i)^(when|where) (?:(?:was|is) )?(.+?) (?:was )?born$`)
	death     = regexp.MustCompile(`(?i)^when (?:did )?(.+?) (?:die|died)$`)
	founding  = regexp.MustCompile(`(?i)^when (?:was )?(.+?) (?:was )?(?:founded|established|formed)$`)
	refMarker = regexp.MustCompile(`\[[0-9a-z, ]+\]`)
)

const factField = `prime minister|vice president|president|chancellor|governor|mayor|chief minister|monarch|king|queen|chief justice|chief executive officer|ceo|capital city|capital|currency|population|largest city|chemical formula|formula|director|author|release date|founder|inventor`
const officeRole = `prime minister|vice president|president|chief minister|chancellor|governor|mayor|monarch|king|queen|chief justice`
const firstRank = `(?:first|1st|inaugural)`

var (
	leadingField    = regexp.MustCompile(`(?i)^(?:current )?(` + factField + `)(?: (?:of|in|for))? (.+)$`)
	trailingField   = regexp.MustCompile(`(?i)^(.+?) +(?:current )?(` + factField + `)$`)
	possessiveEnd   = regexp.MustCompile(`(?i)['’]s$`)
	factPreamble    = regexp.MustCompile(`(?i)^(?:(?:(?:can|could|would|will) you|do you know|i (?:want|would like) to know|(?:tell|show) me(?: about)?|give me|look up|please|(?:uh|um|erm))\b[ ,:]+)+`)
	factLead        = regexp.MustCompile(`(?i)^(?:(?:who|what|where)(?:(?:['’]s|s)\b| +(?:is|are|was|were)\b)?|(?:give me )?the) +`)
	explainLead     = regexp.MustCompile(`(?i)^(?:how (?:does|do) (.+?) work|(.+?) (?:definition|meaning)|(?:meaning|definition) of (.+))$`)
	birthFragment   = regexp.MustCompile(`(?i)^(.+?) (date of birth|birth date|birthday|born when|place of birth|birthplace|born where)$`)
	factRelation    = regexp.MustCompile(`(?i)^(?:who )?(wrote|authored|directed|founded|invented) (.+)$`)
	releaseDate     = regexp.MustCompile(`(?i)^when (?:was )?(.+?) (?:was )?released$`)
	reasonLead      = regexp.MustCompile(`(?i)^why (?:(?:is|are|was|were|does|do|did) )?(.+)$`)
	whereLead       = regexp.MustCompile(`(?i)^where (?:is|are|was|were|['’]s|s) (.+)$`)
	firstOfficeLead = regexp.MustCompile(`(?i)^` + firstRank + ` (` + officeRole + `) (?:of|in|for) (.+)$`)
	firstOfficeTail = regexp.MustCompile(`(?i)^(.+?) ` + firstRank + ` (` + officeRole + `)$`)
	servedFirst     = regexp.MustCompile(`(?i)^(?:who )?(?:served|took office) as (?:the )?(.+)$`)
)

var currentSuffix = regexp.MustCompile(`(?i)\s+(?:right now|currently|today|at the moment)$`)
var spokenFiller = regexp.MustCompile(`(?i)(?:[ ,]+\b(?:uh|um|erm)\b)+[ ,]+`)
var aside = regexp.MustCompile(`\s+\([^()]{1,70}\)`)
var dashAside = regexp.MustCompile(`—[^—.!?]{1,45}—`)
var alternateName = regexp.MustCompile(`(?i), also (?:known|called) as [^,.;]+,`)
var examplesAside = regexp.MustCompile(`(?i), such as [^.!?;]{1,95}?,\s+(convert|produce|use|form|create|contain|release|absorb)\b`)
var indefiniteTopic = regexp.MustCompile(`(?i)^(?:a|an)\s+(.+)$`)
var locationAliases = map[string]string{
	"usa": "the United States", "us": "the United States", "u.s.": "the United States",
	"u.s.a.": "the United States", "america": "the United States",
	"uk": "the United Kingdom", "u.k.": "the United Kingdom",
}

func geographyName(name string) string {
	if n := locationAliases[strings.ToLower(strings.TrimSpace(name))]; n != "" {
		return n
	}
	return name
}

func parseFact(s string) factQuery {
	s = strings.TrimSpace(strings.TrimRight(s, " ?!."))
	s = strings.TrimSpace(factPreamble.ReplaceAllString(s, ""))
	s = spokenFiller.ReplaceAllString(s, " ")
	trimThe := func(s string) string {
		if strings.HasPrefix(strings.ToLower(s), "the ") {
			return strings.TrimSpace(s[4:])
		}
		return strings.TrimSpace(s)
	}
	if m := birth.FindStringSubmatch(s); m != nil {
		return factQuery{Topic: trimThe(m[2]), Kind: map[string]string{"when": "born", "where": "birthplace"}[strings.ToLower(m[1])]}
	}
	if m := birthFragment.FindStringSubmatch(s); m != nil {
		kind := "born"
		if field := strings.ToLower(m[2]); field == "place of birth" || field == "birthplace" || field == "born where" {
			kind = "birthplace"
		}
		return factQuery{Topic: trimThe(possessiveEnd.ReplaceAllString(m[1], "")), Kind: kind}
	}
	if m := death.FindStringSubmatch(s); m != nil {
		return factQuery{Topic: trimThe(m[1]), Kind: "died"}
	}
	if m := founding.FindStringSubmatch(s); m != nil {
		return factQuery{Topic: trimThe(m[1]), Kind: "founded"}
	}
	if m := releaseDate.FindStringSubmatch(s); m != nil {
		return factQuery{Topic: trimThe(m[1]), Kind: "release date"}
	}
	if m := factRelation.FindStringSubmatch(s); m != nil {
		relation := map[string]string{"wrote": "author", "authored": "author", "directed": "director", "founded": "founder", "invented": "inventor"}
		return factQuery{Topic: trimThe(m[2]), Kind: relation[strings.ToLower(m[1])]}
	}
	if m := reasonLead.FindStringSubmatch(s); m != nil {
		return factQuery{Topic: trimThe(m[1]), Kind: "reason"}
	}
	core := currentSuffix.ReplaceAllString(s, "")
	for i := 0; i < 2; i++ {
		core = factLead.ReplaceAllString(core, "")
	}
	core = trimThe(core)
	if m := servedFirst.FindStringSubmatch(core); m != nil {
		core = m[1]
	}
	var role, place string
	if m := firstOfficeLead.FindStringSubmatch(core); m != nil {
		role, place = m[1], m[2]
	} else if m := firstOfficeTail.FindStringSubmatch(core); m != nil {
		role, place = m[2], m[1]
	}
	if role != "" {
		role = strings.ToLower(role)
		return factQuery{Topic: officeArticle(role, trimThe(place)), Kind: "first office", Role: role}
	}
	for _, candidate := range []struct {
		pattern        *regexp.Regexp
		field, subject int
	}{{trailingField, 2, 1}, {leadingField, 1, 2}} {
		m := candidate.pattern.FindStringSubmatch(core)
		if m == nil {
			continue
		}
		subject := trimThe(possessiveEnd.ReplaceAllString(m[candidate.subject], ""))
		field := strings.ToLower(m[candidate.field])
		switch field {
		case "ceo", "chief executive officer":
			return factQuery{Topic: subject, Kind: "ceo", Role: "CEO"}
		case "capital city", "capital", "currency", "population", "largest city":
			return factQuery{Topic: geographyName(subject), Kind: strings.ReplaceAll(field, "capital city", "capital")}
		case "formula":
			return factQuery{Topic: subject, Kind: "chemical formula"}
		case "chemical formula", "director", "author", "release date", "founder", "inventor":
			return factQuery{Topic: subject, Kind: field}
		default:
			return factQuery{Topic: officeArticle(field, subject), Kind: "incumbent", Role: field}
		}
	}
	if m := whereLead.FindStringSubmatch(s); m != nil {
		return factQuery{Topic: trimThe(m[1]), Kind: "location"}
	}
	topic := trimThe(questionPrefix.ReplaceAllString(s, ""))
	if m := explainLead.FindStringSubmatch(s); m != nil {
		for _, match := range m[1:] {
			if match != "" {
				topic = match
			}
		}
	} else if questionBeginning.MatchString(topic) {
		// A question with a missing copula can still be a topic lookup.
		topic = trimThe(factLead.ReplaceAllString(topic, ""))
	}
	return factQuery{Topic: topic, Kind: "summary"}
}

func officeArticle(role, place string) string {
	place = geographyName(strings.TrimSpace(strings.TrimSuffix(possessiveEnd.ReplaceAllString(place, ""), ",")))
	if strings.EqualFold(place, "United States") || strings.EqualFold(place, "United Kingdom") {
		place = "the " + place
	}
	return role + " of " + place
}

type pageHit struct{ Path, Title, Redirect string }

func (h pageHit) matches(topic string) bool {
	return equalTitle(h.Title, topic) || (h.Redirect != "" && equalTitle(h.Redirect, topic))
}

func wikiSearch(ctx context.Context, topic string) ([]pageHit, error) {
	address := "https://en.wikipedia.org/wiki/Special:Search?" + url.Values{"search": {topic}, "fulltext": {"1"}}.Encode()
	source, err := webGet(ctx, address, 420<<10)
	if err != nil {
		return nil, err
	}
	root, err := html.Parse(bytes.NewReader(source))
	if err != nil {
		return nil, err
	}
	hits := make([]pageHit, 0, 3)
	walk(root, func(n *html.Node) bool {
		if !hasClass(n, "mw-search-result-heading") {
			return true
		}
		link := firstNode(n, func(n *html.Node) bool { return isTag(n, "a") })
		if link == nil {
			return false
		}
		add := attr(link, "href")
		u, e := url.Parse(add)
		if e != nil || (u.Host != "" && u.Host != "en.wikipedia.org") || !strings.HasPrefix(u.Path, "/wiki/") ||
			strings.Contains(strings.TrimPrefix(u.Path, "/wiki/"), ":") {
			return false
		}
		title := attr(link, "title")
		if title == "" {
			title = nodeText(link)
		}
		hit := pageHit{Path: u.EscapedPath(), Title: title}
		if redirect := firstNode(n, func(n *html.Node) bool { return isTag(n, "a") && hasClass(n, "mw-redirect") }); redirect != nil {
			hit.Redirect = nodeText(redirect)
		}
		hits = append(hits, hit)
		return false
	})
	for i, hit := range hits {
		if equalTitle(hit.Title, topic) {
			return []pageHit{hits[i]}, nil
		}
	}
	for _, hit := range hits {
		if hit.matches(topic) {
			return []pageHit{hit}, nil
		}
	}
	if len(hits) > 3 {
		hits = hits[:3]
	}
	return hits, nil
}

func equalTitle(a, b string) bool {
	a = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(a)), "the ")
	b = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(b)), "the ")
	return a == b
}

var linkageWords = map[string]bool{
	"a": true, "an": true, "the": true, "of": true, "to": true, "in": true, "on": true, "it": true, "and": true,
	"are": true, "is": true, "does": true, "do": true, "did": true, "was": true, "were": true,
	"appear": true, "appears": true, "look": true, "looks": true, "seem": true, "seems": true,
}

func factWords(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

func sameTopic(a, b string) bool {
	left, right := factWords(a), factWords(b)
	return len(left) > 0 && strings.Join(left, " ") == strings.Join(right, " ")
}

func relevantReason(root *html.Node, topic string) string {
	wanted := map[string]bool{}
	for _, word := range factWords(topic) {
		if !linkageWords[word] {
			wanted[stemQuestionWord(word)] = true
		}
	}
	if len(wanted) == 0 {
		return ""
	}
	best := ""
	bestScore := 0
	checked := 0
	walk(root, func(n *html.Node) bool {
		if checked >= 30 {
			return false
		}
		if !isTag(n, "p") {
			return !isTag(n, "table") && !isTag(n, "nav")
		}
		checked++
		for _, candidate := range strings.Split(nodeText(n), ". ") {
			// Require both the subject terms and a causal statement in the source.
			causal := strings.ToLower(candidate)
			if !strings.Contains(causal, " because ") && !strings.Contains(causal, " due to ") &&
				!strings.Contains(causal, " resulting from ") && !strings.Contains(causal, " caused by ") &&
				!strings.HasPrefix(causal, "since ") && !strings.Contains(causal, " results from ") &&
				!strings.Contains(causal, " is a result of ") && !strings.Contains(causal, " formed when ") &&
				!strings.Contains(causal, " forms when ") && !strings.Contains(causal, " form when ") {
				continue
			}
			words := map[string]bool{}
			for _, word := range factWords(candidate) {
				words[stemQuestionWord(word)] = true
			}
			matches := true
			for term := range wanted {
				if !words[term] {
					matches = false
					break
				}
			}
			if matches && len(candidate) <= 330 {
				score := 20 + max(0, 12-checked)
				if strings.Contains(causal, " can be caused ") || strings.Contains(causal, " also caused ") {
					score -= 8
				}
				if len(candidate) < 200 {
					score += 2
				}
				if score > bestScore {
					bestScore = score
					best = strings.TrimRight(candidate, ". ") + "."
				}
			}
		}
		return false
	})
	return best
}

func loadFactPage(ctx context.Context, hit pageHit) *html.Node {
	source, err := webGet(ctx, "https://en.wikipedia.org"+hit.Path, 650<<10)
	if err != nil {
		return nil
	}
	root, err := html.Parse(bytes.NewReader(source))
	if err != nil {
		return nil
	}
	return root
}

func answerOnPage(ctx context.Context, hit pageHit, query factQuery) string {
	root := loadFactPage(ctx, hit)
	if root == nil {
		return ""
	}
	if reply := readFact(root, query, hit.Title); reply != "" {
		return reply + " (Wikipedia, " + hit.Title + ")"
	}
	return ""
}

type cachedFact struct {
	text  string
	until time.Time
}

var factCache = struct {
	sync.Mutex
	values map[string]cachedFact
}{values: make(map[string]cachedFact)}

func answer(ctx context.Context, text string) string {
	text = strings.TrimSpace(askPrefix.ReplaceAllString(text, ""))
	if value, ok := calculate(text); ok {
		return formatCalculation(value)
	}
	recommendation, isRecommendation := parseRecommendation(factPreamble.ReplaceAllString(text, ""))
	plain := plainLanguage.MatchString(strings.TrimRight(text, " ?!."))
	text = normalizeFactQuestion(text)
	query := parseFact(text)
	if !isRecommendation && (query.Kind == "incumbent" || query.Kind == "ceo" || query.Kind == "population") {
		return fetchFact(ctx, text, query, plain)
	}
	key := strings.ToLower(text)
	if requested, ok := parseEvidence(text); ok && requested.kind == "date" {
		action, _ := eventAction(requested.unit)
		key = "date:" + strings.ToLower(strings.TrimSpace(requested.subject)) + ":" + action
	}
	if plain {
		key = "plain:" + key
	}
	factCache.Lock()
	hit := factCache.values[key]
	factCache.Unlock()
	if time.Now().Before(hit.until) {
		return hit.text
	}
	var reply string
	if isRecommendation {
		reply = recommend(ctx, recommendation)
	} else {
		reply = fetchFact(ctx, text, query, plain)
	}
	if strings.Contains(reply, " (Wikipedia, ") || strings.Contains(reply, " (Simple English Wikipedia, ") || strings.Contains(reply, " (Source, ") {
		factCache.Lock()
		if len(factCache.values) >= 96 {
			clear(factCache.values)
		}
		factCache.values[key] = cachedFact{reply, time.Now().Add(5 * time.Minute)}
		factCache.Unlock()
	}
	return reply
}

func fetchFact(ctx context.Context, text string, query factQuery, plain bool) string {
	if query.Topic == "" || len(query.Topic) > 220 {
		return "Ask a short question about a person, place, or topic."
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if left, right, ok := compareTopics(text); ok {
		return compareDefinitions(ctx, left, right)
	}
	if plain && query.Kind == "summary" {
		if reply := simpleDefinition(ctx, query.Topic); reply != "" {
			return reply
		}
	}
	if question, ok := parseEvidence(text); ok && (query.Kind == "summary" || query.Kind == "reason") {
		if reply := answerFromEvidence(ctx, question); reply != "" {
			return reply
		}
		if question.kind == "composition" || question.kind == "purpose" {
			if reply := answerOpenQuestion(ctx, text); reply != "" {
				return reply
			}
		}
		if question.kind == "date" {
			return "I couldn't verify the date."
		}
		return "I couldn't verify a direct answer from the sources I found."
	}
	if query.Kind == "reason" || query.Kind == "summary" {
		// Retrieve passages in parallel with the existing exact-title reader.
		result := make(chan string, 2)
		go func() { result <- answerOpenQuestion(ctx, text) }()
		lanes := 1
		if query.Kind == "summary" {
			lanes++
			go func() { result <- fetchExactFact(ctx, text, query) }()
		}
		for i := 0; i < lanes; i++ {
			select {
			case reply := <-result:
				if reply != "" {
					return reply
				}
			case <-ctx.Done():
				return "I couldn't finish checking the sources for that."
			}
		}
		return "I couldn't find a short, clear answer in the sources I checked."
	}
	if reply := fetchExactFact(ctx, text, query); reply != "" {
		return reply
	}
	return "I couldn't verify that specific fact."
}

func fetchExactFact(ctx context.Context, text string, query factQuery) string {
	if query.Kind == "summary" || query.Kind == "capital" || query.Kind == "inventor" || query.Kind == "author" || query.Kind == "founder" || query.Kind == "director" {
		direct := query.Topic
		if match := indefiniteTopic.FindStringSubmatch(direct); query.Kind == "summary" && match != nil && len(factWords(match[1])) <= 2 {
			direct = match[1]
		}
		if len(factWords(direct)) <= 5 && !strings.ContainsAny(direct, ":/?#") {
			first, width := utf8.DecodeRuneInString(direct)
			title := string(unicode.ToUpper(first)) + direct[width:]
			path := "/wiki/" + url.PathEscape(strings.ReplaceAll(title, " ", "_"))
			if reply := answerOnPage(ctx, pageHit{Path: path, Title: title}, query); reply != "" {
				return reply
			}
		}
	}
	var attempted string
	if query.Kind == "reason" {
		// Start with the subject article so a matching phrase that is itself a title
		// cannot crowd out the underlying topic.
		for _, word := range factWords(query.Topic) {
			if linkageWords[word] {
				continue
			}
			candidates, _ := wikiSearch(ctx, word)
			for _, hit := range candidates {
				if hit.matches(word) {
					attempted = hit.Path
					if reply := answerOnPage(ctx, hit, query); reply != "" {
						return reply
					}
					break
				}
			}
			break
		}
	}
	hits := lookupOpenWiki(ctx, query.Topic)
	var choices []string
	for _, hit := range hits {
		if query.Kind != "summary" && strings.HasPrefix(strings.ToLower(hit.Title), "list of ") {
			continue
		}
		if query.Kind != "reason" && !hit.matches(query.Topic) && !equivalentTopic(hit.Title, query.Topic) && !equivalentTopic(hit.Redirect, query.Topic) {
			if len(choices) < 2 && strings.Contains(strings.ToLower(hit.Title), strings.ToLower(query.Topic)) {
				choices = append(choices, hit.Title)
			}
			continue
		}
		if hit.Path == attempted {
			continue
		}
		if reply := answerOnPage(ctx, hit, query); reply != "" {
			return reply
		}
	}
	if query.Kind == "chemical formula" {
		topic := strings.TrimSpace(questionPrefix.ReplaceAllString(strings.TrimRight(text, " ?.!\""), ""))
		if strings.HasSuffix(strings.ToLower(topic), " formula") && !strings.HasSuffix(strings.ToLower(topic), " chemical formula") {
			if matches, err := wikiSearch(ctx, topic); err == nil && len(matches) > 0 && matches[0].matches(topic) {
				if reply := answerOnPage(ctx, matches[0], factQuery{Topic: topic, Kind: "summary"}); reply != "" {
					return reply
				}
			}
		}
	}
	if len(choices) > 0 && query.Kind != "summary" && query.Kind != "reason" {
		return "Did you mean " + strings.Join(choices, " or ") + "?"
	}
	if query.Kind == "first office" {
		// Siri sometimes drops the apostrophe in a possessive place name.
		if topic, ok := strings.CutSuffix(query.Topic, "s"); ok {
			if matches, err := wikiSearch(ctx, topic); err == nil && len(matches) != 0 && matches[0].matches(topic) {
				if reply := answerOnPage(ctx, matches[0], query); reply != "" {
					return reply
				}
			}
		}
	}
	return ""
}

func isTag(n *html.Node, tag string) bool { return n.Type == html.ElementNode && n.Data == tag }
func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}
func hasClass(n *html.Node, value string) bool {
	for _, c := range strings.Fields(attr(n, "class")) {
		if c == value {
			return true
		}
	}
	return false
}
func walk(n *html.Node, f func(*html.Node) bool) {
	if !f(n) {
		return
	}
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		walk(child, f)
	}
}
func firstNode(n *html.Node, match func(*html.Node) bool) *html.Node {
	var found *html.Node
	walk(n, func(item *html.Node) bool {
		if found != nil {
			return false
		}
		if match(item) {
			found = item
			return false
		}
		return true
	})
	return found
}
func nodeText(n *html.Node) string {
	var value strings.Builder
	walk(n, func(c *html.Node) bool {
		if isTag(c, "script") || isTag(c, "style") || isTag(c, "sup") || hasClass(c, "reference") || hasClass(c, "geo-inline") || hasClass(c, "noprint") || attr(c, "aria-hidden") == "true" {
			return false
		}
		if isTag(c, "br") || isTag(c, "li") || isTag(c, "div") {
			value.WriteByte(' ')
		}
		if c.Type == html.TextNode {
			value.WriteString(c.Data)
		}
		return true
	})
	return strings.Join(strings.Fields(refMarker.ReplaceAllString(value.String(), "")), " ")
}
func infoField(root *html.Node, heading string) *html.Node {
	return firstNode(root, func(n *html.Node) bool {
		return isTag(n, "tr") && firstNode(n, func(v *html.Node) bool { return isTag(v, "th") && equalTitle(nodeText(v), heading) }) != nil
	})
}
func fieldData(row *html.Node) *html.Node {
	if row == nil {
		return nil
	}
	return firstNode(row, func(n *html.Node) bool { return isTag(n, "td") })
}
func wikiLabel(n *html.Node) string {
	k := firstNode(n, func(x *html.Node) bool {
		if !isTag(x, "a") || attr(x, "title") == "" || nodeText(x) == "" {
			return false
		}
		href := attr(x, "href")
		return strings.HasPrefix(href, "/wiki/") || strings.HasPrefix(href, "https://en.wikipedia.org/wiki/")
	})
	if k == nil {
		return ""
	}
	return nodeText(k)
}
func shortAnswer(s string) string {
	// Definitions often open with a pronunciation or translation before the verb.
	// Remove that balanced aside before looking for the end of the sentence.
	if first := strings.Index(s, " ("); first >= 0 && first < 55 {
		depth := 0
		for i, c := range s[first+1:] {
			if c == '(' {
				depth++
			} else if c == ')' {
				depth--
				if depth == 0 {
					end := first + 1 + i + 1
					tail := s[end:]
					if strings.HasPrefix(tail, " is ") || strings.HasPrefix(tail, " are ") || strings.HasPrefix(tail, " was ") || strings.HasPrefix(tail, " were ") {
						s = s[:first] + tail
					}
					break
				}
			}
		}
	}
	s = aside.ReplaceAllString(s, "")
	s = dashAside.ReplaceAllString(s, " ")
	s = alternateName.ReplaceAllString(s, "")
	s = examplesAside.ReplaceAllString(s, " $1")
	s = strings.Join(strings.Fields(s), " ")
	rr := []rune(s)
	for i, c := range rr {
		if i < 14 || i >= len(rr)-1 {
			continue
		}
		if c == '.' && rr[i+1] == ' ' && i > 1 && rr[i-2] != ' ' {
			s = strings.TrimSpace(string(rr[:i+1]))
			break
		}
	}
	if len([]rune(s)) > 230 {
		for _, separator := range []string{"; ", ", which ", ", and "} {
			if i := strings.Index(s, separator); i >= 90 && len([]rune(s[:i])) <= 230 {
				return strings.TrimSpace(s[:i]) + "."
			}
		}
	}
	return concise(s, 230)
}
func concise(s string, n int) string {
	if len([]rune(s)) <= n {
		return s
	}
	out := string([]rune(s)[:n])
	if k := strings.LastIndex(out, " "); k > 0 {
		out = out[:k]
	}
	return strings.TrimRight(out, " ,;") + "…"
}

var articleCreatorVerbs = map[string]string{
	"inventor": `invented|created`, "author": `written|authored`, "founder": `founded`, "director": `directed`,
}

func articleCreator(root *html.Node, kind, title string) string {
	verbs := articleCreatorVerbs[kind]
	if verbs == "" {
		return ""
	}
	pattern := regexp.MustCompile(`\b(?i:(?:` + verbs + `)(?: in \d{4})? by)\s+(?:[\p{Lu}][\p{Ll}]+ (?:[\p{Ll}]+ ){1,3})?(` + personName + `)\b`)
	named := regexp.MustCompile(`\b(` + personName + `)\s+(?i:(?:` + verbs + `))\b`)
	result := ""
	paragraph := 0
	introduced := false
	titleWords := factWords(title)
	walk(root, func(n *html.Node) bool {
		if result != "" || paragraph >= 15 || isTag(n, "table") || isTag(n, "aside") || isTag(n, "nav") {
			return false
		}
		if !isTag(n, "p") {
			return true
		}
		paragraph++
		for _, sentence := range strings.Split(sentenceBreak.ReplaceAllString(nodeText(n), "$1\n$2"), "\n") {
			mentions := strings.Contains(strings.ToLower(sentence), strings.ToLower(title))
			if mentions && paragraph <= 2 {
				introduced = true
			}
			shortTitle := len(titleWords) > 1 && strings.HasPrefix(strings.ToLower(sentence), "the "+titleWords[len(titleWords)-1]+" ")
			if !mentions && !(introduced && paragraph <= 3 && shortTitle) {
				continue
			}
			if pattern.MatchString(sentence) || named.MatchString(sentence) {
				result = shortAnswer(sentence)
				break
			}
		}
		return false
	})
	return result
}
func readFact(root *html.Node, q factQuery, title string) string {
	if q.Kind == "reason" {
		return relevantReason(root, q.Topic)
	}
	if q.Kind == "summary" {
		body := firstNode(root, func(n *html.Node) bool { return attr(n, "id") == "mw-content-text" })
		if body == nil {
			body = root
		}
		article := firstNode(body, func(n *html.Node) bool { return hasClass(n, "mw-parser-output") })
		if article != nil {
			body = article
		}
		if firstNode(root, func(n *html.Node) bool { return attr(n, "id") == "disambigbox" }) != nil {
			return ""
		}
		p := firstNode(body, func(n *html.Node) bool {
			if !isTag(n, "p") {
				return false
			}
			t := nodeText(n)
			return len(t) >= 25 && !strings.Contains(strings.ToLower(t), " may refer to")
		})
		if p == nil {
			return ""
		}
		return shortAnswer(nodeText(p))
	}
	box := firstNode(root, func(n *html.Node) bool { return hasClass(n, "infobox") })
	if box == nil {
		if q.Kind == "location" {
			return readFact(root, factQuery{Topic: q.Topic, Kind: "summary"}, title)
		}
		return articleCreator(root, q.Kind, title)
	}
	switch q.Kind {
	case "first office":
		for _, label := range []string{"First holder", "Inaugural holder", "First", "Inaugural", "First officeholder"} {
			if data := fieldData(infoField(box, label)); data != nil {
				name := wikiLabel(data)
				if name == "" {
					name = nodeText(data)
				}
				if name != "" && len([]rune(name)) <= 90 && strings.HasPrefix(strings.ToLower(title), q.Role+" ") {
					return fmt.Sprintf("%s was the first %s%s.", name, q.Role, title[len(q.Role):])
				}
			}
		}
	case "location":
		for _, heading := range []string{"Location", "Country", "Located in"} {
			if data := fieldData(infoField(box, heading)); data != nil {
				place := nodeText(data)
				if place != "" && len([]rune(place)) <= 140 {
					return title + " is in " + strings.TrimRight(place, ".") + "."
				}
			}
		}
		return readFact(root, factQuery{Topic: q.Topic, Kind: "summary"}, title)
	case "incumbent":
		row := firstNode(box, func(n *html.Node) bool {
			return isTag(n, "tr") && strings.HasPrefix(strings.ToLower(nodeText(n)), "incumbent ")
		})
		if row == nil {
			return ""
		}
		if name := wikiLabel(row); name != "" {
			if len(title) > len(q.Role) && strings.EqualFold(title[:len(q.Role)], q.Role) {
				title = q.Role + title[len(q.Role):]
			}
			return fmt.Sprintf("%s is the current %s.", name, title)
		}
	case "ceo":
		for _, heading := range []string{"CEO", "Chief executive officer", "Key people"} {
			data := fieldData(infoField(box, heading))
			if data == nil {
				continue
			}
			if heading != "Key people" {
				if name := wikiLabel(data); name != "" {
					return name + " is the CEO of " + title + "."
				}
			}
			item := firstNode(data, func(n *html.Node) bool {
				if !isTag(n, "li") {
					return false
				}
				txt := strings.ToLower(nodeText(n))
				return strings.Contains(txt, "ceo") || strings.Contains(txt, "chief executive officer")
			})
			if item != nil {
				if name := wikiLabel(item); name != "" {
					return name + " is the CEO of " + title + "."
				}
			}
			var candidate string
			walk(data, func(n *html.Node) bool {
				if candidate != "" {
					return false
				}
				if !isTag(n, "a") {
					return true
				}
				sibling := n.NextSibling
				if sibling != nil && sibling.Type == html.TextNode {
					text := strings.ToLower(sibling.Data)
					if strings.Contains(text, "ceo") || strings.Contains(text, "chief executive officer") {
						candidate = nodeText(n)
					}
				}
				return true
			})
			if candidate != "" {
				return candidate + " is the CEO of " + title + "."
			}
		}
	case "capital", "largest city", "currency":
		data := fieldData(infoField(box, q.Kind))
		if data == nil && q.Kind == "largest city" {
			data = fieldData(infoField(box, "Capital and largest city"))
		}
		if data == nil && q.Kind == "capital" {
			data = fieldData(infoField(box, "Capital and largest city"))
		}
		if data != nil {
			value := wikiLabel(data)
			if value == "" {
				value = concise(nodeText(data), 95)
			}
			if value != "" {
				return fmt.Sprintf("The %s of %s is %s.", q.Kind, title, value)
			}
		}
	case "chemical formula", "director", "author", "release date", "founder", "inventor":
		headings := map[string][]string{
			"chemical formula": {"Chemical formula", "Formula"},
			"director":         {"Directed by", "Director"},
			"author":           {"Author", "Written by", "Authors"},
			"release date":     {"Release date", "Release dates", "Publication date", "Published"},
			"founder":          {"Founder", "Founders", "Founded by"},
			"inventor":         {"Inventor", "Inventors", "Invented by"},
		}
		for _, heading := range headings[q.Kind] {
			data := fieldData(infoField(box, heading))
			if data == nil && q.Kind == "chemical formula" {
				label := firstNode(box, func(n *html.Node) bool { return isTag(n, "td") && equalTitle(nodeText(n), heading) })
				if label != nil {
					for next := label.NextSibling; next != nil; next = next.NextSibling {
						if isTag(next, "td") {
							data = next
							break
						}
					}
				}
			}
			if data != nil {
				if value := nodeText(data); value != "" && len([]rune(value)) <= 120 {
					return fmt.Sprintf("The %s of %s is %s.", q.Kind, title, value)
				}
			}
		}
		return articleCreator(root, q.Kind, title)
	case "born", "died":
		data := fieldData(infoField(box, q.Kind))
		if data == nil {
			return ""
		}
		class := "bday"
		if q.Kind == "died" {
			class = "dday"
		}
		iso := firstNode(data, func(n *html.Node) bool { return hasClass(n, class) })
		if iso != nil {
			if date, e := time.Parse("2006-01-02", nodeText(iso)); e == nil {
				verb := "was born"
				if q.Kind == "died" {
					verb = "died"
				}
				return title + " " + verb + " on " + date.Format("January 2, 2006") + "."
			}
		}
		dates := regexp.MustCompile(`(?i)\b(?:[0-9]{1,2} [a-z]+ [0-9]{3,4}|[a-z]+ [0-9]{1,2}, [0-9]{3,4})\b`)
		if date := dates.FindString(nodeText(data)); date != "" {
			verb := "was born"
			if q.Kind == "died" {
				verb = "died"
			}
			return title + " " + verb + " on " + date + "."
		}
	case "birthplace":
		if data := fieldData(infoField(box, "Born")); data != nil {
			if place := hasPlace(data); place != "" {
				return title + " was born in " + place + "."
			}
		}
	case "founded":
		if data := fieldData(infoField(box, "Founded")); data != nil {
			value := concise(nodeText(data), 100)
			if value != "" {
				return title + " was founded on " + strings.TrimRight(value, ".") + "."
			}
		}
	case "population":
		row := firstNode(box, func(n *html.Node) bool {
			if !isTag(n, "tr") {
				return false
			}
			value := strings.ToLower(nodeText(n))
			return regexp.MustCompile(`(?:estimate|census)\s+[0-9][0-9,]{3,}`).MatchString(value)
		})
		if row != nil {
			matches := regexp.MustCompile(`[0-9][0-9,]{3,}`).FindAllString(nodeText(row), -1)
			if len(matches) > 0 {
				return title + " has a reported population of " + matches[len(matches)-1] + "."
			}
		}
	}
	return ""
}

func hasPlace(data *html.Node) string {
	place := firstNode(data, func(n *html.Node) bool { return hasClass(n, "birthplace") })
	if place == nil {
		return ""
	}
	return concise(nodeText(place), 115)
}
